package handler

import (
	"github.com/gin-gonic/gin"

	"panlite/internal/config"
	"panlite/internal/model"
	"panlite/internal/pkg/response"
	"panlite/internal/repository"
	"panlite/internal/service"
	"panlite/internal/version"
)

// SystemHandler 提供公开的系统信息接口（docs/04 §3.11）。
type SystemHandler struct {
	cfg      *config.Config
	store    *repository.Store
	settings *service.SettingService
}

// NewSystemHandler 创建系统信息处理器。
func NewSystemHandler(cfg *config.Config, store *repository.Store, settings *service.SettingService) *SystemHandler {
	return &SystemHandler{cfg: cfg, store: store, settings: settings}
}

// InfoResponse 是 GET /api/v1/system/info 的响应（登录页 / 注册页展示用）。
// vditor_cdn 为当前生效的 Vditor 运行时资源地址（"/vditor" 本地自托管，或 CDN 地址）。
type InfoResponse struct {
	SiteName          string `json:"site_name"`
	SiteLogo          string `json:"site_logo"`
	VditorCDN         string `json:"vditor_cdn"`
	Version           string `json:"version"`
	RegisterMode      string `json:"register_mode"`
	InviteRequired    bool   `json:"invite_required"`
	PasswordMinLength int    `json:"password_min_length"`
	// MailEnabled 管理员是否已开启邮箱服务（为 true 时登录页开放「忘记密码」与邮箱验证码登录）。
	MailEnabled bool `json:"mail_enabled"`
}

// Info GET /api/v1/system/info：站点名、Logo、版本与注册模式（无需登录）。
// 注册模式 / 密码最小长度改为系统设置热生效（数据库设置优先，缺失回退 config）。
func (h *SystemHandler) Info(c *gin.Context) {
	ctx := c.Request.Context()
	siteName, ok, _ := h.store.Settings.GetString(ctx, model.SettingSiteName)
	if !ok || siteName == "" {
		siteName = "PanLite"
	}
	logo, _, _ := h.store.Settings.GetString(ctx, model.SettingSiteLogo)

	registerMode := h.cfg.Auth.RegisterMode
	if v, ok, _ := h.store.Settings.GetString(ctx, service.SettingRegisterMode); ok && v != "" {
		switch v {
		case "open", "invite", "admin_only", "closed":
			registerMode = v
		}
	}
	minLen := 0
	if v, ok, _ := h.store.Settings.GetInt64(ctx, model.SettingPasswordMinLen); ok && v >= 6 && v <= 128 {
		minLen = int(v)
	}
	if minLen <= 0 {
		minLen = h.cfg.Auth.PasswordMinLength
	}
	if minLen <= 0 {
		minLen = 8
	}
	vditorCDN := service.DefaultVditorCDN
	if h.settings != nil {
		vditorCDN = h.settings.VditorCDN(ctx)
	}
	response.OK(c, InfoResponse{
		SiteName:          siteName,
		SiteLogo:          logo,
		VditorCDN:         vditorCDN,
		Version:           version.Version,
		RegisterMode:      registerMode,
		InviteRequired:    registerMode == "invite",
		PasswordMinLength: minLen,
		MailEnabled:       h.settings != nil && h.settings.MailEnabled(ctx),
	})
}
