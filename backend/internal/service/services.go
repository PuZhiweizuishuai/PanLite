package service

import (
	"context"
	"log/slog"

	"gorm.io/gorm"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/mail"
	"panlite/internal/model"
	"panlite/internal/pkg/cryptoutil"
	"panlite/internal/pkg/iploc"
	"panlite/internal/repository"
	_ "panlite/internal/storage/local" // 注册本地存储驱动
	_ "panlite/internal/storage/openlist"
	_ "panlite/internal/storage/s3"
	_ "panlite/internal/storage/webdav" // WebDAV 个人挂载驱动
	"panlite/internal/task"
)

// Services 聚合应用所需的全部业务服务与认证基础设施。
type Services struct {
	Config   *config.Config
	Store    *repository.Store
	RBAC     *auth.RBAC
	Hasher   *auth.PasswordHasher
	Tokens   *auth.TokenManager
	Logger   *slog.Logger
	Auth     *AuthService
	Users    *UserService
	Admin    *AdminService
	Settings *SettingService
	// InviteCodes 邀请码管理（独立表 invite_codes）
	InviteCodes *InviteCodeService
	Bootstrap   *BootstrapResult

	Files    *FileService
	Tags     *TagService
	Uploads  *UploadService
	Shares   *ShareService
	Notes    *NoteService
	Privacy  *PrivacyService
	WebDAV   *WebDAVService
	Storages *StorageService
	// Transfers 跨服务器传输任务（挂载导入 / 导出后台化 + 传输列表）
	Transfers *TransferService
	// Offline 离线下载（aria2 / qBittorrent，任务记录复用传输列表）
	Offline *OfflineService
	Tasks   *task.Pool
	History *HistoryService
	Chat    *ChatService
}

// New 组装依赖并执行幂等初始化（Bootstrap）。
func New(cfg *config.Config, db *gorm.DB, logger *slog.Logger) (*Services, error) {
	if logger == nil {
		logger = slog.Default()
	}
	// IP 地理位置离线库（ip2region xdb）：加载失败仅告警降级，不阻塞服务启动
	if loc, err := iploc.Open(cfg.IPDB.Path); err != nil {
		SetIPLocator(nil)
		logger.Warn("IP 地理位置库加载失败，IP 位置字段将为空", "path", cfg.IPDB.Path, "error", err)
	} else {
		SetIPLocator(loc)
		logger.Info("IP 地理位置库已加载", "path", loc.Path())
	}
	store := repository.NewStore(db)

	rbac, err := auth.NewRBAC(db)
	if err != nil {
		return nil, err
	}
	hasher := auth.NewPasswordHasher(cfg.Auth.Argon2)

	secret, generated, err := auth.ResolveJWTSecret(cfg.Auth.JWTSecret)
	if err != nil {
		return nil, err
	}
	if generated {
		logger.Warn("auth.jwt_secret 未配置，已生成临时随机密钥；进程重启后所有登录会话将失效（生产环境请配置 ≥32 字节随机密钥）")
	}
	tokens, err := auth.NewTokenManager(secret, cfg.Auth.AccessTTL, cfg.Auth.RefreshTTL)
	if err != nil {
		return nil, err
	}

	// 系统设置热生效 + 敏感配置可选加密（security.master_key 配置时启用）
	settingsSvc := NewSettingService(cfg, store, logger)
	policyCipher := cryptoutil.NewCipher(cfg.Security.MasterKey)
	// SMTP 发送器按次读取 SettingService.MailConfig：管理后台保存邮箱配置后即时生效
	mailer := mail.NewSMTPSender(settingsSvc.MailConfig)
	settingsSvc.SetMailer(mailer)
	settingsSvc.SetRBAC(rbac)

	users := NewUserService(cfg, store, rbac, settingsSvc, logger)
	authSvc := NewAuthService(cfg, store, rbac, hasher, tokens, users, settingsSvc, logger)
	authSvc.SetMailer(mailer)
	adminSvc := NewAdminService(cfg, store, rbac, hasher, tokens, users, logger)
	inviteCodeSvc := NewInviteCodeService(store, logger)
	webdavSvc := NewWebDAVService(store, hasher, logger)

	ctx := context.Background()
	bootstrapResult, err := runBootstrap(ctx, cfg, store, rbac, hasher, logger)
	if err != nil {
		return nil, err
	}

	// 存储与文件核心（VFS / 上传 / 回收站 / 后台任务）
	fileSvc := NewFileService(cfg, store, settingsSvc, policyCipher, logger)
	signer := auth.NewResourceSigner(secret)
	fileSvc.SetResourceSigner(signer)
	// 隐私空间门禁 + 多存储策略服务
	privacySvc := NewPrivacyService(cfg, store, logger)
	privacySvc.SetResourceSigner(signer)
	fileSvc.SetPrivacyService(privacySvc)
	storageSvc := NewStorageService(store, policyCipher, logger)
	storageSvc.SetResourceSigner(signer)
	tagSvc := NewTagService(store, logger)
	uploadSvc := NewUploadService(cfg, store, fileSvc, logger)
	// 挂载空间与「全部文件」双向传输（远端文件导入 VFS / 本机文件上传到挂载空间）
	storageSvc.SetFileService(fileSvc)
	storageSvc.SetUploadService(uploadSvc)
	// 跨服务器传输任务：导入 / 导出后台异步执行，前端「传输列表」轮询进度
	transferSvc := NewTransferService(store, storageSvc, logger)
	// 离线下载：提交 aria2 / qBittorrent，完成后导入用户文件，进度复用传输列表
	offlineSvc := NewOfflineService(store, settingsSvc, fileSvc, uploadSvc, rbac, logger)
	transferSvc.SetOfflineService(offlineSvc)
	// 分享与便签
	shareSvc := NewShareService(cfg, store, fileSvc, settingsSvc, logger)
	shareSvc.SetResourceSigner(signer)
	shareSvc.SetRBAC(rbac)
	noteSvc := NewNoteService(store, fileSvc, logger, cfg.Upload.TempDir)
	noteSvc.SetResourceSigner(signer)
	// 即时聊天（M8 文本 + 文件消息；WebSocket hub 随服务生命周期管理）
	chatSvc := NewChatService(cfg, store, settingsSvc, fileSvc, signer, rbac, logger)
	historySvc := NewHistoryService(store, logger)
	pool := task.NewPool(store, logger, cfg.Task.Workers)
	fileSvc.SetTaskPool(pool)
	pool.Handle(model.TaskTypeZip, fileSvc.handleZipTask)
	pool.Handle(model.TaskTypePurgeTrash, fileSvc.handlePurgeTrashTask)
	pool.Handle(model.TaskTypeCleanUploads, uploadSvc.handleCleanUploadsTask)
	pool.Handle(model.TaskTypeRecomputeQuota, fileSvc.handleRecomputeQuotaTask)
	pool.Handle(model.TaskTypeThumbnail, fileSvc.handleThumbnailTask)
	pool.Handle(model.TaskTypePurgeHistory, historySvc.HandlePurgeHistoryTask)

	return &Services{
		Config:      cfg,
		Store:       store,
		RBAC:        rbac,
		Hasher:      hasher,
		Tokens:      tokens,
		Logger:      logger,
		Auth:        authSvc,
		Users:       users,
		Admin:       adminSvc,
		Settings:    settingsSvc,
		InviteCodes: inviteCodeSvc,
		WebDAV:      webdavSvc,
		Bootstrap:   bootstrapResult,
		Files:       fileSvc,
		Tags:        tagSvc,
		Uploads:     uploadSvc,
		Shares:      shareSvc,
		Notes:       noteSvc,
		Privacy:     privacySvc,
		Storages:    storageSvc,
		Transfers:   transferSvc,
		Offline:     offlineSvc,
		Tasks:       pool,
		History:     historySvc,
		Chat:        chatSvc,
	}, nil
}
