package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/mail"
	"panlite/internal/model"
	"panlite/internal/offline"
	"panlite/internal/pkg/cryptoutil"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// DefaultVditorCDN 是 Vditor 运行时资源的默认加载地址（本地自托管模式，随应用同域分发）。
const DefaultVditorCDN = "/vditor"

// 系统设置键（docs/04 §3.10；管理后台「系统设置」，修改后无需重启即时生效）。
const (
	SettingRegisterMode = "auth.register_mode"
	// SettingInviteCodes 是旧版邀请码（JSON 数组）设置键，仅用于启动时迁移到 invite_codes 表。
	SettingInviteCodes        = "auth.invite_codes"
	SettingShareDefaultExpire = "share.default_expire_days"
	SettingShareMaxDownloads  = "share.max_downloads"
	// SettingShareDirectEnabled 直链分享总开关（默认关闭，需管理员在管理后台开启，热生效）。
	SettingShareDirectEnabled = "share.direct_enabled"
	SettingSiteNameGroup      = "site"
	SettingSecurityGroup      = "security"

	// 邮箱（SMTP）配置：管理后台修改后热生效，密码使用主密钥加密存储（未配置主密钥时明文）。
	SettingMailEnabled  = "mail.enabled"
	SettingMailHost     = "mail.host"
	SettingMailPort     = "mail.port"
	SettingMailUser     = "mail.user"
	SettingMailPassword = "mail.password"
	SettingMailFrom     = "mail.from"
	SettingMailSSL      = "mail.ssl"
	SettingMailGroup    = "mail"

	// 离线下载配置：管理后台修改后热生效；aria2 secret 与 qBittorrent 密码使用主密钥加密存储。
	SettingOfflineEnabled         = "offline.enabled"
	SettingOfflineDownloader      = "offline.downloader"
	SettingOfflineAria2RPCURL     = "offline.aria2_rpc_url"
	SettingOfflineAria2Secret     = "offline.aria2_secret"
	SettingOfflineQBittorrentURL  = "offline.qbittorrent_url"
	SettingOfflineQBittorrentUser = "offline.qbittorrent_username"
	SettingOfflineQBittorrentPass = "offline.qbittorrent_password"
	SettingOfflineDownloadDir     = "offline.download_dir"
	SettingOfflineGroup           = "offline"
)

// SettingService 负责系统设置的读取 / 更新与「热生效」取值（数据库设置优先，缺失时回退 config.yml 默认值）。
type SettingService struct {
	cfg    *config.Config
	store  *repository.Store
	cipher *cryptoutil.Cipher
	mailer mail.Sender
	rbac   *auth.RBAC // 仅用于校验「仅超级管理员可修改 chat.enabled」
	logger *slog.Logger
}

// NewSettingService 创建系统设置服务。
func NewSettingService(cfg *config.Config, store *repository.Store, logger *slog.Logger) *SettingService {
	return &SettingService{
		cfg:    cfg,
		store:  store,
		cipher: cryptoutil.NewCipher(cfg.Security.MasterKey),
		logger: logger,
	}
}

// SetMailer 注入邮件发送器（用于管理后台发送测试邮件）。
func (s *SettingService) SetMailer(sender mail.Sender) {
	s.mailer = sender
}

// SetRBAC 注入 RBAC（用于校验超级管理员专属设置项，如 chat.enabled）。
func (s *SettingService) SetRBAC(rbac *auth.RBAC) {
	s.rbac = rbac
}

// AdminSettingsDTO 是 GET /admin/settings 的响应（可见设置全集）。
// VditorCDN 为当前生效的 Vditor 运行时资源地址（"/vditor" 本地自托管，或 https://unpkg.com/vditor@版本号 等 CDN）。
type AdminSettingsDTO struct {
	SiteName               string `json:"site_name"`
	SiteLogo               string `json:"site_logo"`
	VditorCDN              string `json:"vditor_cdn"`
	RegisterMode           string `json:"register_mode"`
	DefaultQuotaBytes      int64  `json:"default_quota_bytes"`
	TrashRetentionDays     int    `json:"trash_retention_days"`
	PasswordMinLength      int    `json:"password_min_length"`
	ShareDefaultExpireDays int    `json:"share_default_expire_days"`
	ShareMaxDownloads      int    `json:"share_max_downloads"`
	// ShareDirectEnabled 直链分享功能总开关（默认关闭，管理员在后台开启；开启后拥有 share:direct 权限的用户可创建直链分享）。
	ShareDirectEnabled bool `json:"share_direct_enabled"`
	// ThumbnailEnabled 是否为后续上传的图片生成缩略图（默认关闭）。
	ThumbnailEnabled bool `json:"thumbnail_enabled"`
	// AllocationStrategy 系统级存储池分配策略：fill_first（默认，顺序填充满后切换）/ most_available（剩余空间优先）。
	AllocationStrategy string `json:"allocation_strategy"`
	// 邮箱（SMTP）配置：密码不回传明文，仅返回是否已设置。
	MailEnabled     bool   `json:"mail_enabled"`
	MailHost        string `json:"mail_host"`
	MailPort        int    `json:"mail_port"`
	MailUser        string `json:"mail_user"`
	MailFrom        string `json:"mail_from"`
	MailSSL         bool   `json:"mail_ssl"`
	MailPasswordSet bool   `json:"mail_password_set"`
	// ChatEnabled 即时聊天功能总开关（仅超级管理员可修改）。
	ChatEnabled bool `json:"chat_enabled"`
	// 离线下载配置：敏感凭据不回传明文，仅返回是否已设置。
	OfflineEnabled                bool   `json:"offline_enabled"`
	OfflineDownloader             string `json:"offline_downloader"`
	OfflineAria2RPCURL            string `json:"offline_aria2_rpc_url"`
	OfflineAria2SecretSet         bool   `json:"offline_aria2_secret_set"`
	OfflineQBittorrentURL         string `json:"offline_qbittorrent_url"`
	OfflineQBittorrentUsername    string `json:"offline_qbittorrent_username"`
	OfflineQBittorrentPasswordSet bool   `json:"offline_qbittorrent_password_set"`
	OfflineDownloadDir            string `json:"offline_download_dir"`
}

// UpdateSettingsInput 是 PUT /admin/settings 的输入（nil 表示不修改）。
type UpdateSettingsInput struct {
	SiteName               *string `json:"site_name"`
	SiteLogo               *string `json:"site_logo"`
	VditorCDN              *string `json:"vditor_cdn"`
	RegisterMode           *string `json:"register_mode"`
	DefaultQuotaBytes      *int64  `json:"default_quota_bytes"`
	TrashRetentionDays     *int    `json:"trash_retention_days"`
	PasswordMinLength      *int    `json:"password_min_length"`
	ShareDefaultExpireDays *int    `json:"share_default_expire_days"`
	ShareMaxDownloads      *int    `json:"share_max_downloads"`
	ShareDirectEnabled     *bool   `json:"share_direct_enabled"`
	ThumbnailEnabled       *bool   `json:"thumbnail_enabled"`
	AllocationStrategy     *string `json:"allocation_strategy"`
	MailEnabled            *bool   `json:"mail_enabled"`
	MailHost               *string `json:"mail_host"`
	MailPort               *int    `json:"mail_port"`
	MailUser               *string `json:"mail_user"`
	MailPassword           *string `json:"mail_password"`
	MailFrom               *string `json:"mail_from"`
	MailSSL                *bool   `json:"mail_ssl"`
	ChatEnabled            *bool   `json:"chat_enabled"`
	OfflineEnabled         *bool   `json:"offline_enabled"`
	OfflineDownloader      *string `json:"offline_downloader"`
	OfflineAria2RPCURL     *string `json:"offline_aria2_rpc_url"`
	OfflineAria2Secret     *string `json:"offline_aria2_secret"`
	OfflineQBittorrentURL  *string `json:"offline_qbittorrent_url"`
	OfflineQBittorrentUser *string `json:"offline_qbittorrent_username"`
	OfflineQBittorrentPass *string `json:"offline_qbittorrent_password"`
	OfflineDownloadDir     *string `json:"offline_download_dir"`
}

// Get 返回当前全部可见设置。
func (s *SettingService) Get(ctx context.Context) (*AdminSettingsDTO, error) {
	dto := &AdminSettingsDTO{
		SiteName:               s.SiteName(ctx),
		SiteLogo:               s.SiteLogo(ctx),
		VditorCDN:              s.VditorCDN(ctx),
		RegisterMode:           s.RegisterMode(ctx),
		DefaultQuotaBytes:      defaultQuotaBytes(ctx, s.store),
		TrashRetentionDays:     s.TrashRetentionDays(ctx),
		PasswordMinLength:      s.PasswordMinLength(ctx),
		ShareDefaultExpireDays: s.ShareDefaultExpireDays(ctx),
		ShareMaxDownloads:      s.ShareMaxDownloads(ctx),
		ShareDirectEnabled:     s.ShareDirectEnabled(ctx),
		ThumbnailEnabled:       s.ThumbnailEnabled(ctx),
		AllocationStrategy:     s.StorageAllocationStrategy(ctx),
		ChatEnabled:            s.ChatEnabled(ctx),
	}
	mailCfg := s.MailConfig(ctx)
	dto.MailEnabled = mailCfg.Enabled
	dto.MailHost = mailCfg.Host
	dto.MailPort = mailCfg.Port
	dto.MailUser = mailCfg.User
	dto.MailFrom = mailCfg.From
	dto.MailSSL = mailCfg.SSL
	dto.MailPasswordSet = mailCfg.Password != ""
	offlineCfg := s.OfflineConfig(ctx)
	dto.OfflineEnabled = s.OfflineEnabled(ctx)
	dto.OfflineDownloader = offlineCfg.Downloader
	dto.OfflineAria2RPCURL = offlineCfg.Aria2RPCURL
	dto.OfflineAria2SecretSet = offlineCfg.Aria2Secret != ""
	dto.OfflineQBittorrentURL = offlineCfg.QBittorrentURL
	dto.OfflineQBittorrentUsername = offlineCfg.QBittorrentUsername
	dto.OfflineQBittorrentPasswordSet = offlineCfg.QBittorrentPassword != ""
	dto.OfflineDownloadDir = offlineCfg.DownloadDir
	return dto, nil
}

// Update 校验并保存设置（仅写入提交的字段，未提交字段保持不变），写审计 setting.update。
func (s *SettingService) Update(ctx context.Context, meta RequestMeta, actorID uint64, in UpdateSettingsInput) (*AdminSettingsDTO, error) {
	updates := make([]struct {
		key   string
		group string
		value any
	}, 0, 16)
	if in.SiteName != nil {
		name := strings.TrimSpace(*in.SiteName)
		if name == "" || len([]rune(name)) > 64 {
			return nil, validationError("站点名称长度需为 1-64 个字符")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingSiteName, SettingSiteNameGroup, name})
	}
	if in.SiteLogo != nil {
		logo := strings.TrimSpace(*in.SiteLogo)
		if len(logo) > 512 {
			return nil, validationError("站点 Logo 地址不能超过 512 个字符")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingSiteLogo, SettingSiteNameGroup, logo})
	}
	if in.VditorCDN != nil {
		cdn, ok := normalizeVditorCDN(*in.VditorCDN)
		if !ok {
			return nil, validationError("Vditor 资源地址仅支持本地路径（如 /vditor）或 http(s):// 开头的 CDN 地址（如 https://unpkg.com/vditor@4.0.1）")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingVditorCDN, SettingSiteNameGroup, cdn})
	}
	if in.RegisterMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*in.RegisterMode))
		switch mode {
		case "open", "invite", "admin_only", "closed":
		default:
			return nil, validationError("注册模式仅支持 open / invite / admin_only / closed")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingRegisterMode, SettingSecurityGroup, mode})
	}
	if in.DefaultQuotaBytes != nil {
		if *in.DefaultQuotaBytes < 0 {
			return nil, validationError("默认配额不能为负数")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingDefaultQuota, "quota", *in.DefaultQuotaBytes})
	}
	if in.TrashRetentionDays != nil {
		if *in.TrashRetentionDays < 1 || *in.TrashRetentionDays > 3650 {
			return nil, validationError("回收站保留天数需为 1-3650")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingTrashRetention, "trash", *in.TrashRetentionDays})
	}
	if in.PasswordMinLength != nil {
		if *in.PasswordMinLength < 6 || *in.PasswordMinLength > 128 {
			return nil, validationError("密码最小长度需为 6-128")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingPasswordMinLen, SettingSecurityGroup, *in.PasswordMinLength})
	}
	if in.ShareDefaultExpireDays != nil {
		if *in.ShareDefaultExpireDays < 0 || *in.ShareDefaultExpireDays > 3650 {
			return nil, validationError("分享默认有效期需为 0-3650 天（0 = 永久）")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingShareDefaultExpire, "share", *in.ShareDefaultExpireDays})
	}
	if in.ShareMaxDownloads != nil {
		if *in.ShareMaxDownloads < 0 {
			return nil, validationError("分享默认最大下载次数不能为负数")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingShareMaxDownloads, "share", *in.ShareMaxDownloads})
	}
	if in.ShareDirectEnabled != nil {
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingShareDirectEnabled, "share", *in.ShareDirectEnabled})
	}
	if in.ThumbnailEnabled != nil {
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingThumbnailEnabled, "storage", *in.ThumbnailEnabled})
	}
	if in.AllocationStrategy != nil {
		strategy := strings.ToLower(strings.TrimSpace(*in.AllocationStrategy))
		switch strategy {
		case model.AllocationFillFirst, model.AllocationMostAvailable:
		default:
			return nil, validationError("存储池分配策略仅支持 fill_first / most_available")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingStorageAllocation, "storage", strategy})
	}
	if in.ChatEnabled != nil {
		// 聊天功能开关仅超级管理员可修改（即使其他角色被授予 setting:manage 也不允许）。
		isSuper := false
		if s.rbac != nil {
			ok, err := s.rbac.HasRole(actorID, model.RoleSuperAdmin)
			if err != nil {
				return nil, err
			}
			isSuper = ok
		}
		if !isSuper {
			return nil, forbiddenError("仅超级管理员可以开启或关闭聊天功能")
		}
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{model.SettingChatEnabled, "chat", *in.ChatEnabled})
	}
	// 邮箱（SMTP）配置：逐项校验后写入，启用时要求配置完整
	mailNext := s.MailConfig(ctx)
	mailTouched := false
	if in.MailHost != nil {
		host := strings.TrimSpace(*in.MailHost)
		if len(host) > 255 {
			return nil, validationError("SMTP 服务器地址不能超过 255 个字符")
		}
		mailNext.Host = host
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailHost, SettingMailGroup, host})
	}
	if in.MailPort != nil {
		if *in.MailPort < 1 || *in.MailPort > 65535 {
			return nil, validationError("SMTP 端口需为 1-65535")
		}
		mailNext.Port = *in.MailPort
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailPort, SettingMailGroup, *in.MailPort})
	}
	if in.MailUser != nil {
		user := strings.TrimSpace(*in.MailUser)
		if len(user) > 255 {
			return nil, validationError("SMTP 用户名不能超过 255 个字符")
		}
		mailNext.User = user
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailUser, SettingMailGroup, user})
	}
	if in.MailPassword != nil {
		pwd := *in.MailPassword
		if len(pwd) > 512 {
			return nil, validationError("SMTP 密码不能超过 512 个字符")
		}
		mailNext.Password = pwd
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailPassword, SettingMailGroup, s.cipher.Encrypt(pwd)})
	}
	if in.MailFrom != nil {
		from := strings.TrimSpace(*in.MailFrom)
		if len(from) > 255 {
			return nil, validationError("发件人邮箱不能超过 255 个字符")
		}
		if from != "" {
			if err := validateEmail(from); err != nil {
				return nil, err
			}
		}
		mailNext.From = from
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailFrom, SettingMailGroup, from})
	}
	if in.MailSSL != nil {
		mailNext.SSL = *in.MailSSL
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailSSL, SettingMailGroup, *in.MailSSL})
	}
	if in.MailEnabled != nil {
		mailNext.Enabled = *in.MailEnabled
		mailTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingMailEnabled, SettingMailGroup, *in.MailEnabled})
	}
	if mailTouched && mailNext.Enabled {
		if strings.TrimSpace(mailNext.Host) == "" {
			return nil, validationError("开启邮箱服务前请填写 SMTP 服务器地址")
		}
		if mailNext.Port < 1 || mailNext.Port > 65535 {
			return nil, validationError("SMTP 端口需为 1-65535")
		}
		sender := strings.TrimSpace(mailNext.From)
		if sender == "" {
			sender = strings.TrimSpace(mailNext.User)
		}
		if sender == "" {
			return nil, validationError("开启邮箱服务前请填写发件人邮箱（或与 SMTP 用户名相同）")
		}
		if err := validateEmail(sender); err != nil {
			return nil, validationError("发件人邮箱格式不正确")
		}
	}

	// 离线下载配置：逐项校验后写入；启用时要求所选下载器配置完整。
	offlineNext := s.OfflineConfig(ctx)
	offlineTouched := false
	if in.OfflineEnabled != nil {
		offlineTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingOfflineEnabled, SettingOfflineGroup, *in.OfflineEnabled})
	}
	offlineEnabledNext := s.OfflineEnabled(ctx)
	if in.OfflineEnabled != nil {
		offlineEnabledNext = *in.OfflineEnabled
	}
	if in.OfflineDownloader != nil {
		dl := strings.ToLower(strings.TrimSpace(*in.OfflineDownloader))
		if dl == "" {
			dl = offline.DownloaderAria2
		}
		if dl != offline.DownloaderAria2 && dl != offline.DownloaderQBittorrent {
			return nil, validationError("离线下载器仅支持 aria2 或 qbittorrent")
		}
		offlineNext.Downloader = dl
		offlineTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingOfflineDownloader, SettingOfflineGroup, dl})
	}
	if in.OfflineAria2RPCURL != nil {
		u := strings.TrimSpace(*in.OfflineAria2RPCURL)
		if len(u) > 512 {
			return nil, validationError("aria2 RPC 地址不能超过 512 个字符")
		}
		if u != "" {
			if err := validateOfflineHTTPURL(u); err != nil {
				return nil, validationError("aria2 RPC 地址" + err.Error())
			}
		}
		offlineNext.Aria2RPCURL = u
		offlineTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingOfflineAria2RPCURL, SettingOfflineGroup, u})
	}
	if in.OfflineAria2Secret != nil {
		secret := *in.OfflineAria2Secret
		if len(secret) > 512 {
			return nil, validationError("aria2 RPC 密钥不能超过 512 个字符")
		}
		if secret != "" {
			offlineNext.Aria2Secret = secret
			offlineTouched = true
			updates = append(updates, struct {
				key   string
				group string
				value any
			}{SettingOfflineAria2Secret, SettingOfflineGroup, s.cipher.Encrypt(secret)})
		}
	}
	if in.OfflineQBittorrentURL != nil {
		u := strings.TrimRight(strings.TrimSpace(*in.OfflineQBittorrentURL), "/")
		if len(u) > 512 {
			return nil, validationError("qBittorrent WebUI 地址不能超过 512 个字符")
		}
		if u != "" {
			if err := validateOfflineHTTPURL(u); err != nil {
				return nil, validationError("qBittorrent WebUI 地址" + err.Error())
			}
		}
		offlineNext.QBittorrentURL = u
		offlineTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingOfflineQBittorrentURL, SettingOfflineGroup, u})
	}
	if in.OfflineQBittorrentUser != nil {
		username := strings.TrimSpace(*in.OfflineQBittorrentUser)
		if len(username) > 255 {
			return nil, validationError("qBittorrent 用户名不能超过 255 个字符")
		}
		offlineNext.QBittorrentUsername = username
		offlineTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingOfflineQBittorrentUser, SettingOfflineGroup, username})
	}
	if in.OfflineQBittorrentPass != nil {
		password := *in.OfflineQBittorrentPass
		if len(password) > 512 {
			return nil, validationError("qBittorrent 密码不能超过 512 个字符")
		}
		if password != "" {
			offlineNext.QBittorrentPassword = password
			offlineTouched = true
			updates = append(updates, struct {
				key   string
				group string
				value any
			}{SettingOfflineQBittorrentPass, SettingOfflineGroup, s.cipher.Encrypt(password)})
		}
	}
	if in.OfflineDownloadDir != nil {
		dir := strings.TrimSpace(*in.OfflineDownloadDir)
		if len(dir) > 512 {
			return nil, validationError("下载目录不能超过 512 个字符")
		}
		offlineNext.DownloadDir = dir
		offlineTouched = true
		updates = append(updates, struct {
			key   string
			group string
			value any
		}{SettingOfflineDownloadDir, SettingOfflineGroup, dir})
	}
	if offlineTouched {
		offlineNext.Normalize()
		if offlineEnabledNext {
			if err := offlineNext.Validate(); err != nil {
				return nil, validationError("开启离线下载前请先完整配置所选下载器：" + err.Error())
			}
		}
	}

	if len(updates) > 0 {
		err := s.store.Transaction(ctx, func(tx *repository.Store) error {
			for _, item := range updates {
				if err := writeSettingValue(ctx, tx, item.key, item.group, item.value); err != nil {
					return err
				}
			}
			changed := make([]string, 0, len(updates))
			for _, item := range updates {
				changed = append(changed, item.key)
			}
			writeAudit(ctx, tx, s.logger, meta, actorID, "setting.update", "setting", 0, map[string]any{"keys": changed})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return s.Get(ctx)
}

func writeSettingValue(ctx context.Context, store *repository.Store, key, group string, value any) error {
	switch v := value.(type) {
	case string:
		return store.Settings.SetString(ctx, key, group, v)
	case int:
		return store.Settings.SetInt64(ctx, key, group, int64(v))
	case int64:
		return store.Settings.SetInt64(ctx, key, group, v)
	case []string:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return store.Settings.SetRaw(ctx, key, group, string(b))
	case bool:
		n := int64(0)
		if v {
			n = 1
		}
		return store.Settings.SetInt64(ctx, key, group, n)
	default:
		return validationError("不支持的设置值类型")
	}
}

// ---------- 热生效取值（数据库设置优先，缺失 / 非法回退 config 默认值） ----------

// SiteName 返回站点名称（缺省 PanLite）。
func (s *SettingService) SiteName(ctx context.Context) string {
	v, ok, err := s.store.Settings.GetString(ctx, model.SettingSiteName)
	if err != nil || !ok || strings.TrimSpace(v) == "" {
		return "PanLite"
	}
	return v
}

// SiteLogo 返回站点 Logo 地址（可为空）。
func (s *SettingService) SiteLogo(ctx context.Context) string {
	v, _, err := s.store.Settings.GetString(ctx, model.SettingSiteLogo)
	if err != nil {
		return ""
	}
	return v
}

// normalizeVditorCDN 规范化并校验 Vditor 资源地址：
//   - 空值 / "/vditor" → 本地自托管默认地址；
//   - 以单个 "/" 开头的站内路径 → 允许（如 "/vditor"）；
//   - http(s):// 开头且带 host 的 URL → 允许（如 "https://unpkg.com/vditor@4.0.1"），去掉末尾斜杠；
//   - 其他（javascript:、协议相对地址、含空白 / 引号 / 尖括号等）→ 拒绝。
func normalizeVditorCDN(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return DefaultVditorCDN, true
	}
	if len(v) > 512 || strings.ContainsAny(v, " \t\r\n\"'<>\\") {
		return "", false
	}
	v = strings.TrimRight(v, "/")
	if v == "" || v == "/" {
		return DefaultVditorCDN, true
	}
	if strings.HasPrefix(v, "/") {
		if strings.HasPrefix(v, "//") {
			return "", false
		}
		return v, true
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", false
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return v, true
}

// VditorCDN 返回当前生效的 Vditor 运行时资源地址（数据库设置优先，缺失 / 非法回退本地自托管 /vditor）。
func (s *SettingService) VditorCDN(ctx context.Context) string {
	v, ok, err := s.store.Settings.GetString(ctx, model.SettingVditorCDN)
	if err != nil || !ok {
		return DefaultVditorCDN
	}
	cdn, valid := normalizeVditorCDN(v)
	if !valid {
		return DefaultVditorCDN
	}
	return cdn
}

// RegisterMode 返回注册模式（open / invite / admin_only / closed）。
func (s *SettingService) RegisterMode(ctx context.Context) string {
	v, ok, err := s.store.Settings.GetString(ctx, SettingRegisterMode)
	if err != nil || !ok || v == "" {
		return s.cfg.Auth.RegisterMode
	}
	switch v {
	case "open", "invite", "admin_only", "closed":
		return v
	default:
		return s.cfg.Auth.RegisterMode
	}
}

// PasswordMinLength 返回密码最小长度（6-128）。
func (s *SettingService) PasswordMinLength(ctx context.Context) int {
	v, ok, err := s.store.Settings.GetInt64(ctx, model.SettingPasswordMinLen)
	if err == nil && ok && v >= 6 && v <= 128 {
		return int(v)
	}
	minLen := s.cfg.Auth.PasswordMinLength
	if minLen < 6 || minLen > 128 {
		minLen = 8
	}
	return minLen
}

// TrashRetentionDays 返回回收站保留天数（1-3650）。
func (s *SettingService) TrashRetentionDays(ctx context.Context) int {
	v, ok, err := s.store.Settings.GetInt64(ctx, model.SettingTrashRetention)
	if err == nil && ok && v >= 1 && v <= 3650 {
		return int(v)
	}
	days := s.cfg.Trash.RetentionDays
	if days < 1 {
		days = 30
	}
	return days
}

// ShareDefaultExpireDays 返回分享默认有效期天数（0 = 永久）。
func (s *SettingService) ShareDefaultExpireDays(ctx context.Context) int {
	v, ok, err := s.store.Settings.GetInt64(ctx, SettingShareDefaultExpire)
	if err == nil && ok && v >= 0 && v <= 3650 {
		return int(v)
	}
	return s.cfg.Share.DefaultExpireDays
}

// ShareMaxDownloads 返回分享默认最大下载次数（0 = 不限）。
func (s *SettingService) ShareMaxDownloads(ctx context.Context) int {
	v, ok, err := s.store.Settings.GetInt64(ctx, SettingShareMaxDownloads)
	if err == nil && ok && v >= 0 {
		return int(v)
	}
	return s.cfg.Share.MaxDownloads
}

// ShareDirectEnabled 返回直链分享功能是否开启（默认关闭，需管理员在管理后台开启）。
func (s *SettingService) ShareDirectEnabled(ctx context.Context) bool {
	v, ok, err := s.store.Settings.GetInt64(ctx, SettingShareDirectEnabled)
	if err != nil || !ok {
		return false
	}
	return v != 0
}

// ThumbnailEnabled 返回是否为后续上传的图片生成缩略图（默认关闭）。
func (s *SettingService) ThumbnailEnabled(ctx context.Context) bool {
	v, ok, err := s.store.Settings.GetInt64(ctx, model.SettingThumbnailEnabled)
	if err != nil || !ok {
		return false
	}
	return v != 0
}

// ChatEnabled 返回即时聊天功能是否开启（默认取 config.chat.enabled，管理后台设置优先）。
func (s *SettingService) ChatEnabled(ctx context.Context) bool {
	v, ok, err := s.store.Settings.GetInt64(ctx, model.SettingChatEnabled)
	if err != nil || !ok {
		return s.cfg.Chat.Enabled
	}
	return v != 0
}

// StorageAllocationStrategy 返回系统级存储池分配策略（默认 fill_first：一个存储池满后切换到下一个）。
func (s *SettingService) StorageAllocationStrategy(ctx context.Context) string {
	v, ok, err := s.store.Settings.GetString(ctx, model.SettingStorageAllocation)
	if err != nil || !ok || v == "" {
		return model.AllocationFillFirst
	}
	switch v {
	case model.AllocationFillFirst, model.AllocationMostAvailable:
		return v
	default:
		return model.AllocationFillFirst
	}
}

// MailConfig 返回当前生效的 SMTP 邮箱配置（数据库设置优先，缺失时回退 config.yml 的 mail 段）。
func (s *SettingService) MailConfig(ctx context.Context) mail.Config {
	cfg := mail.Config{
		Enabled:  s.cfg.Mail.Enabled,
		Host:     s.cfg.Mail.Host,
		Port:     s.cfg.Mail.Port,
		User:     s.cfg.Mail.User,
		Password: s.cfg.Mail.Password,
		From:     s.cfg.Mail.From,
		SSL:      s.cfg.Mail.SSL,
	}
	if v, ok, err := s.store.Settings.GetInt64(ctx, SettingMailEnabled); err == nil && ok {
		cfg.Enabled = v != 0
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingMailHost); err == nil && ok {
		cfg.Host = v
	}
	if v, ok, err := s.store.Settings.GetInt64(ctx, SettingMailPort); err == nil && ok && v > 0 && v <= 65535 {
		cfg.Port = int(v)
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingMailUser); err == nil && ok {
		cfg.User = v
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingMailPassword); err == nil && ok {
		cfg.Password = s.cipher.Decrypt(v)
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingMailFrom); err == nil && ok {
		cfg.From = v
	}
	if v, ok, err := s.store.Settings.GetInt64(ctx, SettingMailSSL); err == nil && ok {
		cfg.SSL = v != 0
	}
	return cfg
}

// MailEnabled 返回邮箱服务是否已开启且具备基本发信配置（登录 / 忘记密码等公开接口据此决定是否开放）。
func (s *SettingService) MailEnabled(ctx context.Context) bool {
	cfg := s.MailConfig(ctx)
	if !cfg.Enabled {
		return false
	}
	if strings.TrimSpace(cfg.Host) == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return false
	}
	sender := strings.TrimSpace(cfg.From)
	if sender == "" {
		sender = strings.TrimSpace(cfg.User)
	}
	return sender != ""
}

// OfflineEnabled 返回离线下载功能是否开启（默认关闭，需管理员在管理后台开启）。
func (s *SettingService) OfflineEnabled(ctx context.Context) bool {
	v, ok, err := s.store.Settings.GetInt64(ctx, SettingOfflineEnabled)
	if err != nil || !ok {
		return false
	}
	return v != 0
}

// OfflineConfig 返回当前生效的离线下载器配置（含解密后的敏感凭据）。
func (s *SettingService) OfflineConfig(ctx context.Context) offline.Config {
	cfg := offline.Config{Downloader: offline.DownloaderAria2}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineDownloader); err == nil && ok && strings.TrimSpace(v) != "" {
		cfg.Downloader = v
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineAria2RPCURL); err == nil && ok {
		cfg.Aria2RPCURL = v
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineAria2Secret); err == nil && ok {
		cfg.Aria2Secret = s.cipher.Decrypt(v)
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineQBittorrentURL); err == nil && ok {
		cfg.QBittorrentURL = v
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineQBittorrentUser); err == nil && ok {
		cfg.QBittorrentUsername = v
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineQBittorrentPass); err == nil && ok {
		cfg.QBittorrentPassword = s.cipher.Decrypt(v)
	}
	if v, ok, err := s.store.Settings.GetString(ctx, SettingOfflineDownloadDir); err == nil && ok {
		cfg.DownloadDir = v
	}
	cfg.Normalize()
	return cfg
}

// OfflineConfigured 判断当前下载器配置是否完整可用（不检查开关）。
func (s *SettingService) OfflineConfigured(ctx context.Context) bool {
	return s.OfflineConfig(ctx).Validate() == nil
}

func validateOfflineHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("格式不正确，应为 http(s)://host:port/path")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("仅支持 http 或 https 协议")
	}
	return nil
}

// SendTestMail 使用当前已保存的邮箱配置向指定地址发送一封测试邮件。
func (s *SettingService) SendTestMail(ctx context.Context, meta RequestMeta, actorID uint64, to string) error {
	to = strings.ToLower(strings.TrimSpace(to))
	if to == "" {
		return validationError("请输入测试收件邮箱")
	}
	if err := validateEmail(to); err != nil {
		return err
	}
	if !s.MailEnabled(ctx) {
		return errs.ErrMailNotConfigured
	}
	if s.mailer == nil {
		return errs.Wrap(errs.ErrMailSendFailed.Code, errs.ErrMailSendFailed.HTTPStatus, errs.ErrMailSendFailed.Message, errors.New("邮件发送器未初始化"))
	}
	site := s.SiteName(ctx)
	subject := fmt.Sprintf("【%s】SMTP 配置测试", site)
	body := fmt.Sprintf("这是一封来自 %s 的测试邮件。\r\n\r\n收到此邮件说明管理后台的 SMTP 邮箱配置可以正常发信。\r\n发送时间：%s\r\n", site, time.Now().Format("2006-01-02 15:04:05"))
	if err := s.mailer.Send(ctx, mail.Message{To: to, Subject: subject, Body: body}); err != nil {
		if s.logger != nil {
			s.logger.Warn("发送测试邮件失败", "to", to, "error", err)
		}
		return errs.Wrap(errs.ErrMailSendFailed.Code, errs.ErrMailSendFailed.HTTPStatus, errs.ErrMailSendFailed.Message, err)
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "setting.mail_test", "setting", 0, map[string]any{"to": to})
	return nil
}
