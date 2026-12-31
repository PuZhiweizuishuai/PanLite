// Package server 负责 Gin 引擎、路由注册与中间件装配（docs/02 §5）。
package server

import (
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"panlite/internal/config"
	"panlite/internal/handler"
	"panlite/internal/service"
)

// Server 持有 HTTP 引擎与依赖。
type Server struct {
	cfg    *config.Config
	db     *gorm.DB
	logger *slog.Logger
	engine *gin.Engine
	svcs   *service.Services
	webFS  fs.FS
}

// New 构建 Gin 引擎并注册中间件、路由与 SPA 托管。
// webFS 为前端构建产物（dist 目录）的文件系统，可为 nil（此时仅提供 API）。
func New(cfg *config.Config, db *gorm.DB, logger *slog.Logger, webFS fs.FS) (*Server, error) {
	if logger == nil {
		logger = slog.Default()
	}
	// 业务服务装配 + 幂等初始化（内置角色 / Casbin 策略 / 默认存储策略 / 默认设置 / 超级管理员）
	svcs, err := service.New(cfg, db, logger)
	if err != nil {
		return nil, fmt.Errorf("初始化服务: %w", err)
	}

	healthHandler := handler.NewHealthHandler(db)
	systemHandler := handler.NewSystemHandler(cfg, svcs.Store, svcs.Settings)
	authHandler := handler.NewAuthHandler(svcs.Auth)
	userHandler := handler.NewUserHandler(svcs.Users, svcs.Auth)
	adminHandler := handler.NewAdminHandler(svcs.Admin, svcs.Settings, svcs.Files)
	fileHandler := handler.NewFileHandler(svcs.Files, logger)
	uploadHandler := handler.NewUploadHandler(svcs.Uploads)
	trashHandler := handler.NewTrashHandler(svcs.Files)
	tagHandler := handler.NewTagHandler(svcs.Tags)
	shareHandler := handler.NewShareHandler(svcs.Shares)
	noteHandler := handler.NewNoteHandler(svcs.Notes)
	chatHandler := handler.NewChatHandler(svcs.Chat)
	privacyHandler := handler.NewPrivacyHandler(svcs.Privacy)
	storageHandler := handler.NewStorageHandler(svcs.Storages)
	transferHandler := handler.NewTransferHandler(svcs.Transfers)
	offlineHandler := handler.NewOfflineHandler(svcs.Offline)
	inviteCodeHandler := handler.NewInviteCodeHandler(svcs.InviteCodes)
	webdavHandler := handler.NewWebDAVHandler(svcs.WebDAV)

	mode := gin.ReleaseMode
	if strings.EqualFold(cfg.Server.Mode, "debug") {
		mode = gin.DebugMode
	}
	gin.SetMode(mode)

	engine := gin.New()
	if err := engine.SetTrustedProxies(cfg.Security.TrustedProxies); err != nil {
		return nil, fmt.Errorf("设置 trusted_proxies: %w", err)
	}

	// 顺序：RequestID → AccessLog → Recovery → CORS → SecurityHeaders（安全响应头）
	engine.Use(
		RequestID(),
		AccessLog(logger),
		Recovery(logger),
		CORS(cfg.Server.CORS.AllowOrigins),
		SecurityHeaders(svcs.Settings),
	)

	// 运维健康检查（docs/04 §3.11）
	engine.GET("/healthz", healthHandler.Check)

	requireAuth := RequireAuth(svcs.Tokens, svcs.Store, svcs.Privacy)
	rl := cfg.Server.RateLimit
	// 通用认证接口按 IP 限流（注册 / 找回密码 / 邮箱验证码 / 隐私解锁共享）
	authRateLimit := IPRateLimit(rl.Enabled, float64(rl.LoginQPS))
	// 登录（含邮箱登录验证码发送）使用独立、可配突发容量的每 IP 令牌桶 + 全局共享令牌桶（防分布式撞库压垮密码哈希）
	loginIPRateLimit := IPRateLimitWithBurst(rl.Enabled, float64(rl.LoginQPS), rl.LoginBurst)
	authGlobalRateLimit := GlobalRateLimit(rl.Enabled, float64(rl.GlobalQPS), 0)

	// API v1
	v1 := engine.Group("/api/v1")
	{
		// 与运维端点等价的 API 别名，便于前端走 /api 代理统一访问
		v1.GET("/healthz", healthHandler.Check)
		// 公开系统信息（登录 / 注册页使用）
		v1.GET("/system/info", systemHandler.Info)
		// 公开头像读取（<img> 请求不携带 Bearer，URL 带版本参数）
		v1.GET("/avatars/:id", userHandler.Avatar)
		// 签名内联预览（图片 / 音视频 / PDF；<img>/<video>/<iframe> 无法携带 Bearer，凭短时效 HMAC 签名访问）
		v1.GET("/preview/:id", fileHandler.RawPreview)
		// 签名缩略图（列表平铺视图使用，短时效 HMAC 签名访问）
		v1.GET("/thumbnail/:id", fileHandler.RawThumbnail)
		// 挂载空间签名内联预览（个人 S3 / OpenList 既有文件，短时效 HMAC 绑定用户 + 策略 + 路径）
		v1.GET("/mount-preview/:id", storageHandler.RawMountPreview)

		// 认证（docs/04 §3.1）
		authGroup := v1.Group("/auth")
		authGroup.POST("/register", authGlobalRateLimit, authRateLimit, authHandler.Register)
		authGroup.POST("/login", authGlobalRateLimit, loginIPRateLimit, authHandler.Login)
		authGroup.POST("/refresh", authHandler.Refresh)
		authGroup.POST("/logout", requireAuth, authHandler.Logout)
		// 邮箱验证码（管理员开启邮箱服务后生效）：忘记密码 / 登录二次验证
		authGroup.POST("/password/forgot", authGlobalRateLimit, authRateLimit, authHandler.SendPasswordResetCode)
		authGroup.POST("/password/reset", authGlobalRateLimit, authRateLimit, authHandler.ResetPassword)
		authGroup.POST("/2fa/email/send", authGlobalRateLimit, loginIPRateLimit, authHandler.SendLoginEmailCode)

		// 个人中心（docs/04 §3.2）
		me := v1.Group("/users/me", requireAuth)
		me.GET("", userHandler.Me)
		me.PUT("", userHandler.UpdateMe)
		me.PUT("/preferences", userHandler.UpdatePreferences)
		me.PUT("/password", userHandler.ChangePassword)
		me.POST("/avatar", userHandler.UploadAvatar)
		me.GET("/quota", userHandler.Quota)
		me.GET("/sessions", userHandler.Sessions)
		me.GET("/login-history", userHandler.LoginHistory)
		me.DELETE("/sessions/:id", userHandler.DeleteSession)
		// 两步验证（TOTP，docs/04 §3.1）
		me.POST("/2fa/setup", userHandler.Setup2FA)
		me.POST("/2fa/enable", userHandler.Enable2FA)
		me.POST("/2fa/disable", userHandler.Disable2FA)
		// 邮箱二次验证（邮箱验证码）
		me.POST("/2fa/email/send", userHandler.SendEmail2FACode)
		me.POST("/2fa/email/enable", userHandler.EnableEmail2FA)
		me.POST("/2fa/email/disable", userHandler.DisableEmail2FA)
		// WebDAV 管理（开关与设备凭据；协议入口 /webdav 单独注册）
		me.GET("/webdav", RequirePermission(svcs.RBAC, "file", "read"), webdavHandler.Overview)
		me.PUT("/webdav", RequirePermission(svcs.RBAC, "file", "write"), webdavHandler.SetEnabled)
		me.POST("/webdav/devices", RequirePermission(svcs.RBAC, "file", "write"), webdavHandler.CreateDevice)
		me.PATCH("/webdav/devices/:id", RequirePermission(svcs.RBAC, "file", "write"), webdavHandler.RenameDevice)
		me.DELETE("/webdav/devices/:id", RequirePermission(svcs.RBAC, "file", "write"), webdavHandler.RevokeDevice)

		// 管理后台：用户 / 角色基础（docs/04 §3.10）
		admin := v1.Group("/admin", requireAuth)
		{
			// 仪表盘 / 系统设置 / 审计日志 / 任务中心
			admin.GET("/dashboard", RequirePermission(svcs.RBAC, "dashboard", "view"), adminHandler.Dashboard)
			admin.GET("/settings", RequirePermission(svcs.RBAC, "setting", "manage"), adminHandler.GetSettings)
			admin.PUT("/settings", RequirePermission(svcs.RBAC, "setting", "manage"), adminHandler.UpdateSettings)
			admin.POST("/settings/thumbnails/refresh", RequirePermission(svcs.RBAC, "setting", "manage"), adminHandler.RefreshThumbnails)
			admin.POST("/settings/mail/test", RequirePermission(svcs.RBAC, "setting", "manage"), adminHandler.SendTestMail)
			admin.POST("/settings/offline/test", RequirePermission(svcs.RBAC, "setting", "manage"), offlineHandler.TestDownloader)
			admin.GET("/audit-logs", RequirePermission(svcs.RBAC, "audit", "view"), adminHandler.ListAuditLogs)
			admin.GET("/audit-logs/export", RequirePermission(svcs.RBAC, "audit", "view"), adminHandler.ExportAuditLogs)
			admin.GET("/login-logs", RequirePermission(svcs.RBAC, "audit", "view"), adminHandler.ListLoginLogs)
			admin.GET("/tasks", RequirePermission(svcs.RBAC, "task", "view"), adminHandler.ListTasks)

			// 邀请码管理（独立表 invite_codes，UUID 生成、一码一用）
			admin.GET("/invite-codes", RequirePermission(svcs.RBAC, "setting", "manage"), inviteCodeHandler.List)
			admin.POST("/invite-codes", RequirePermission(svcs.RBAC, "setting", "manage"), inviteCodeHandler.Generate)
			admin.DELETE("/invite-codes/:id", RequirePermission(svcs.RBAC, "setting", "manage"), inviteCodeHandler.Delete)

			users := admin.Group("/users")
			users.GET("", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.ListUsers)
			users.POST("", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.CreateUser)
			users.GET("/:id", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.GetUser)
			users.PUT("/:id", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.UpdateUser)
			users.DELETE("/:id", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.DeleteUser)
			users.PUT("/:id/status", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.SetUserStatus)
			users.PUT("/:id/roles", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.SetUserRoles)
			users.POST("/:id/reset-password", RequirePermission(svcs.RBAC, "user", "manage"), adminHandler.ResetUserPassword)
			users.PUT("/:id/quota", RequirePermission(svcs.RBAC, "quota", "manage"), adminHandler.SetUserQuota)

			roles := admin.Group("/roles")
			roles.GET("", RequirePermission(svcs.RBAC, "role", "manage"), adminHandler.ListRoles)
			roles.POST("", RequirePermission(svcs.RBAC, "role", "manage"), adminHandler.CreateRole)
			roles.PUT("/:id", RequirePermission(svcs.RBAC, "role", "manage"), adminHandler.UpdateRole)
			roles.DELETE("/:id", RequirePermission(svcs.RBAC, "role", "manage"), adminHandler.DeleteRole)
			roles.PUT("/:id/permissions", RequirePermission(svcs.RBAC, "role", "manage"), adminHandler.SetRolePermissions)
			admin.GET("/permissions", RequirePermission(svcs.RBAC, "role", "manage"), adminHandler.ListPermissions)

			// 管理后台：全局存储策略（多存储）
			adminStorages := admin.Group("/storages")
			adminStorages.GET("", RequirePermission(svcs.RBAC, "storage", "manage"), storageHandler.AdminList)
			adminStorages.POST("", RequirePermission(svcs.RBAC, "storage", "manage"), storageHandler.AdminCreate)
			adminStorages.PUT("/:id", RequirePermission(svcs.RBAC, "storage", "manage"), storageHandler.AdminUpdate)
			adminStorages.DELETE("/:id", RequirePermission(svcs.RBAC, "storage", "manage"), storageHandler.AdminDelete)
			adminStorages.POST("/:id/test", RequirePermission(svcs.RBAC, "storage", "manage"), storageHandler.AdminTest)
			adminStorages.POST("/:id/default", RequirePermission(svcs.RBAC, "storage", "manage"), storageHandler.AdminSetDefault)
		}

		// 用户个人存储配置（仅 S3 / OpenList）
		storages := v1.Group("/storages", requireAuth)
		{
			storages.GET("", RequirePermission(svcs.RBAC, "file", "read"), storageHandler.UserList)
			storages.POST("", RequirePermission(svcs.RBAC, "file", "write"), storageHandler.UserCreate)
			storages.POST("/default", RequirePermission(svcs.RBAC, "file", "write"), storageHandler.UserSetDefault)
			storages.PUT("/:id", RequirePermission(svcs.RBAC, "file", "write"), storageHandler.UserUpdate)
			storages.DELETE("/:id", RequirePermission(svcs.RBAC, "file", "write"), storageHandler.UserDelete)
			storages.POST("/:id/test", RequirePermission(svcs.RBAC, "file", "read"), storageHandler.UserTest)
			// 挂载空间：直接浏览 / 预览 / 下载 / 上传个人存储中的远端文件（不进入全部文件 VFS）
			storages.GET("/:id/files", RequirePermission(svcs.RBAC, "file", "read"), storageHandler.UserMountFiles)
			storages.POST("/:id/files", RequirePermission(svcs.RBAC, "file", "write"), storageHandler.UserMountUpload)
			storages.GET("/:id/preview-url", RequirePermission(svcs.RBAC, "file", "read"), storageHandler.UserMountPreviewURL)
			storages.GET("/:id/content", RequirePermission(svcs.RBAC, "file", "read"), storageHandler.UserMountContent)
			storages.PUT("/:id/content", RequirePermission(svcs.RBAC, "file", "write"), storageHandler.UserMountSaveContent)
			storages.GET("/:id/download", RequirePermission(svcs.RBAC, "file", "read"), storageHandler.UserMountDownload)
			// 跨服务器互传：入队后台传输任务立即返回，进度在「传输列表」查看（docs/04 §3.14）
			storages.POST("/:id/import", RequirePermission(svcs.RBAC, "file", "write"), transferHandler.EnqueueImport)
			storages.POST("/:id/export", RequirePermission(svcs.RBAC, "file", "write"), transferHandler.EnqueueExport)
		}

		// 离线下载（docs/04 §3.15）：创建任务需独立 offline:use 权限；进度与操作复用 /transfers
		offlineGroup := v1.Group("/offline", requireAuth)
		{
			offlineGroup.GET("/availability", offlineHandler.Availability)
			offlineGroup.POST("/tasks", RequirePermission(svcs.RBAC, "offline", "use"), offlineHandler.Create)
		}

		// 传输列表（docs/04 §3.14）：挂载导入 / 导出 / 离线下载任务的进度查询与取消 / 重试 / 移除 / 清理
		transfers := v1.Group("/transfers", requireAuth)
		{
			transfers.GET("", RequirePermission(svcs.RBAC, "file", "read"), transferHandler.List)
			transfers.DELETE("", RequirePermission(svcs.RBAC, "file", "write"), transferHandler.ClearFinished)
			transfers.GET("/:id", RequirePermission(svcs.RBAC, "file", "read"), transferHandler.Get)
			transfers.POST("/:id/cancel", RequirePermission(svcs.RBAC, "file", "write"), transferHandler.Cancel)
			transfers.POST("/:id/retry", RequirePermission(svcs.RBAC, "file", "write"), transferHandler.Retry)
			transfers.DELETE("/:id", RequirePermission(svcs.RBAC, "file", "write"), transferHandler.Remove)
		}

		// 隐私空间门禁
		privacy := v1.Group("/privacy", requireAuth)
		{
			privacy.GET("/folders", RequirePermission(svcs.RBAC, "file", "read"), privacyHandler.List)
			privacy.POST("/folders", RequirePermission(svcs.RBAC, "file", "write"), privacyHandler.Set)
			privacy.POST("/unlock", authRateLimit, RequirePermission(svcs.RBAC, "file", "read"), privacyHandler.Unlock)
			privacy.POST("/lock", RequirePermission(svcs.RBAC, "file", "read"), privacyHandler.Lock)
			privacy.PUT("/folders/:file_id/password", RequirePermission(svcs.RBAC, "file", "write"), privacyHandler.ChangePassword)
			privacy.DELETE("/folders/:file_id", RequirePermission(svcs.RBAC, "file", "write"), privacyHandler.Remove)
			privacy.GET("/status", RequirePermission(svcs.RBAC, "file", "read"), privacyHandler.Status)
			// 管理员重置隐私密码（需用户管理权限；审计记录操作人与目标）
			privacy.POST("/folders/:file_id/reset", RequirePermission(svcs.RBAC, "user", "manage"), privacyHandler.Reset)
		}

		// 文件与文件夹（docs/04 §3.3）
		files := v1.Group("/files", requireAuth)
		{
			files.GET("", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.List)
			files.GET("/tree", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Tree)
			files.GET("/recent", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Recent)
			files.GET("/starred", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Starred)
			files.GET("/search", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Search)
			files.GET("/thumbnails", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Thumbnails)
			files.POST("/folder", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.CreateFolder)
			files.POST("/move", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.Move)
			files.POST("/copy", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.Copy)
			files.DELETE("", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.Delete)
			files.POST("/zip", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Zip)
			files.GET("/zip/:task_id", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.DownloadZipTask)
			files.GET("/:id", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Get)
			files.PATCH("/:id", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.Update)
			files.GET("/:id/download", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Download)
			files.GET("/:id/download-url", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.DownloadURL)
			files.GET("/:id/preview-url", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.PreviewURL)
			files.GET("/:id/content", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.Content)
			files.PUT("/:id/content", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.UpdateContent)
			files.GET("/:id/archive", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.ArchiveList)
			files.GET("/:id/archive/content", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.ArchiveContent)
			files.GET("/:id/archive/entry", RequirePermission(svcs.RBAC, "file", "read"), fileHandler.ArchiveEntry)
			files.POST("/:id/extract", RequirePermission(svcs.RBAC, "file", "write"), fileHandler.ArchiveExtract)
			files.POST("/:id/tags", RequirePermission(svcs.RBAC, "file", "write"), tagHandler.SetFileTags)
		}

		// 标签（docs/04 §3.5）
		tags := v1.Group("/tags", requireAuth)
		{
			tags.GET("", RequirePermission(svcs.RBAC, "file", "read"), tagHandler.List)
			tags.POST("", RequirePermission(svcs.RBAC, "file", "write"), tagHandler.Create)
			tags.PATCH("/:id", RequirePermission(svcs.RBAC, "file", "write"), tagHandler.Update)
			tags.DELETE("/:id", RequirePermission(svcs.RBAC, "file", "write"), tagHandler.Delete)
		}

		// 回收站（docs/04 §3.6）
		trash := v1.Group("/trash", requireAuth)
		{
			trash.GET("", RequirePermission(svcs.RBAC, "file", "read"), trashHandler.List)
			trash.POST("/restore", RequirePermission(svcs.RBAC, "file", "write"), trashHandler.Restore)
			trash.DELETE("", RequirePermission(svcs.RBAC, "file", "write"), trashHandler.Purge)
		}

		// 秒传 / 分片上传（docs/04 §3.5）
		uploads := v1.Group("/uploads", requireAuth)
		{
			uploads.POST("/instant", RequirePermission(svcs.RBAC, "file", "write"), uploadHandler.Instant)
			uploads.POST("/init", RequirePermission(svcs.RBAC, "file", "write"), uploadHandler.Init)
			uploads.GET("/:sid", RequirePermission(svcs.RBAC, "file", "write"), uploadHandler.GetSession)
			uploads.PUT("/:sid/parts/:index", RequirePermission(svcs.RBAC, "file", "write"), uploadHandler.PutPart)
			uploads.POST("/:sid/complete", RequirePermission(svcs.RBAC, "file", "write"), uploadHandler.Complete)
			uploads.DELETE("/:sid", RequirePermission(svcs.RBAC, "file", "write"), uploadHandler.Cancel)
		}

		// 分享管理（docs/04 §3.7）
		shares := v1.Group("/shares", requireAuth)
		{
			shares.POST("", RequirePermission(svcs.RBAC, "share", "create"), shareHandler.Create)
			shares.GET("", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.List)
			shares.GET("/received", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.Received)
			shares.GET("/targets", RequirePermission(svcs.RBAC, "share", "create"), shareHandler.Targets)
			shares.PUT("/:id", RequirePermission(svcs.RBAC, "share", "create"), shareHandler.Update)
			shares.DELETE("/:id", RequirePermission(svcs.RBAC, "share", "create"), shareHandler.Delete)
			shares.GET("/:id/logs", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.Logs)
			// 内部分享访问（目标 ACL 在 service 层校验）
			shares.GET("/:id/files", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.InternalFiles)
			shares.GET("/:id/download/:file_id", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.InternalDownload)
			shares.GET("/:id/preview/:file_id", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.InternalPreview)
			shares.GET("/:id/content/:file_id", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.InternalContent)
			shares.POST("/:id/zip", RequirePermission(svcs.RBAC, "share", "read"), shareHandler.InternalZip)
		}

		// 公开分享落地页（免登录 + IP 限流，docs/07 §5）
		sharePublicRateLimit := IPRateLimit(cfg.Server.RateLimit.Enabled, 20)
		publicShares := v1.Group("/public/shares", sharePublicRateLimit)
		{
			publicShares.GET("/:token", shareHandler.PublicMeta)
			publicShares.POST("/:token/unlock", shareHandler.PublicUnlock)
			publicShares.GET("/:token/files", shareHandler.PublicFiles)
			publicShares.GET("/:token/download/:file_id", shareHandler.PublicDownload)
			publicShares.GET("/:token/preview/:file_id", shareHandler.PublicPreview)
			publicShares.GET("/:token/content/:file_id", shareHandler.PublicContent)
			publicShares.POST("/:token/zip", shareHandler.PublicZip)
		}

		// 直链分享（对象存储风格，免登录 + 独立 IP 限流；需管理员在后台开启 share.direct_enabled，仅单文件）
		directRateLimit := IPRateLimitWithBurst(cfg.Server.RateLimit.Enabled, 50, 100)
		publicDirect := v1.Group("/public/direct", directRateLimit)
		{
			publicDirect.GET("/:token", shareHandler.PublicDirect)
			publicDirect.HEAD("/:token", shareHandler.PublicDirect)
		}

		// 便签（docs/04 §3.8）
		notes := v1.Group("/notes", requireAuth)
		{
			notes.GET("", RequirePermission(svcs.RBAC, "note", "read"), noteHandler.List)
			notes.POST("", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.Create)
			notes.DELETE("", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.BatchDelete)
			notes.GET("/trash", RequirePermission(svcs.RBAC, "note", "read"), noteHandler.Trash)
			notes.POST("/trash/restore", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.Restore)
			notes.DELETE("/trash", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.Purge)
			notes.POST("/attachments", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.UploadAttachment)
			notes.GET("/file-refs", RequirePermission(svcs.RBAC, "note", "read"), noteHandler.ListFileRefs)
			notes.POST("/file-refs", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.InsertFileRefs)
			notes.GET("/:id", RequirePermission(svcs.RBAC, "note", "read"), noteHandler.Get)
			notes.PUT("/:id", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.Update)
			notes.DELETE("/:id", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.Delete)
			notes.POST("/:id/pin", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.Pin)
			notes.POST("/:id/tags", RequirePermission(svcs.RBAC, "note", "write"), noteHandler.SetTags)
			notes.POST("/:id/export", RequirePermission(svcs.RBAC, "note", "read"), noteHandler.Export)
		}
		// 便签附件 / 网盘引用文件稳定签名访问（<img>/<a> 无法携带 Bearer，凭 uid + sig 访问）
		v1.GET("/notes/attachments/:id", noteHandler.RawAttachment)
		v1.GET("/notes/files/:id", noteHandler.RawNoteFile)

		// 即时聊天（M8，docs/04 §3.11）：REST 通道需登录 + chat:* 权限，服务层再校验功能开关与成员身份
		chat := v1.Group("/chat", requireAuth)
		{
			chat.GET("/users", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.ListUsers)
			chat.GET("/conversations", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.ListConversations)
			chat.POST("/conversations", RequirePermission(svcs.RBAC, "chat", "create"), chatHandler.CreateConversation)
			chat.GET("/conversations/:id", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.GetConversation)
			chat.PUT("/conversations/:id", RequirePermission(svcs.RBAC, "chat", "write"), chatHandler.UpdateConversation)
			chat.DELETE("/conversations/:id", RequirePermission(svcs.RBAC, "chat", "write"), chatHandler.DeleteConversation)
			chat.GET("/conversations/:id/messages", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.ListMessages)
			chat.GET("/conversations/:id/messages/:message_id/context", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.GetMessageContext)
			chat.GET("/messages/search", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.SearchMessages)
			chat.POST("/conversations/:id/messages", RequirePermission(svcs.RBAC, "chat", "write"), chatHandler.SendMessage)
			chat.POST("/conversations/:id/read", RequirePermission(svcs.RBAC, "chat", "write"), chatHandler.MarkRead)
			chat.POST("/ws-ticket", RequirePermission(svcs.RBAC, "chat", "read"), chatHandler.CreateWSTicket)
		}
		// WebSocket 握手：一次性 ticket 鉴权（不走 JWT 中间件，不记录 query）
		v1.GET("/chat/ws", chatHandler.WS)
		// 聊天文件消息签名访问（<img>/<a> 无法携带 Bearer，凭 uid + sig 访问；服务层校验会话成员身份）
		v1.GET("/chat/files/:id", chatHandler.RawChatFile)
	}

	// WebDAV 协议入口（golang.org/x/net/webdav，Basic / Bearer 认证）
	registerWebDAVRoutes(engine, newWebDAVHandler(svcs, logger))

	// 前端静态资源 + SPA fallback + 未匹配路由统一 JSON 404
	engine.NoRoute(spaHandler(webFS, logger))

	return &Server{cfg: cfg, db: db, logger: logger, engine: engine, svcs: svcs, webFS: webFS}, nil
}

// Handler 返回 http.Handler（供 http.Server 使用）。
func (s *Server) Handler() *gin.Engine {
	return s.engine
}

// Services 返回业务服务聚合（测试可读取初始化结果，如初始管理员密码）。
func (s *Server) Services() *service.Services {
	return s.svcs
}
