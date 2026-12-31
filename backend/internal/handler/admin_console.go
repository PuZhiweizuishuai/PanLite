package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// 管理后台扩展：仪表盘、系统设置、审计 / 登录日志、任务中心（docs/04 §3.10）。

// Dashboard GET /api/v1/admin/dashboard：仪表盘统计（需 dashboard:view）。
func (h *AdminHandler) Dashboard(c *gin.Context) {
	stats, err := h.admin.Dashboard(c.Request.Context())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, stats)
}

// GetSettings GET /api/v1/admin/settings：系统设置（需 setting:manage）。
func (h *AdminHandler) GetSettings(c *gin.Context) {
	// 设置服务由 Services 注入到 AdminService 所在聚合；此处通过闭包注入的 settingsSvc 读取
	dto, err := h.settings.Get(c.Request.Context())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

type updateSettingsRequest struct {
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

// UpdateSettings PUT /api/v1/admin/settings：更新系统设置（热生效，需 setting:manage）。
func (h *AdminHandler) UpdateSettings(c *gin.Context) {
	var req updateSettingsRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	actorID := uint64(0)
	if user != nil {
		actorID = user.ID
	}
	dto, err := h.settings.Update(c.Request.Context(), requestMeta(c), actorID, service.UpdateSettingsInput{
		SiteName:               req.SiteName,
		SiteLogo:               req.SiteLogo,
		VditorCDN:              req.VditorCDN,
		RegisterMode:           req.RegisterMode,
		DefaultQuotaBytes:      req.DefaultQuotaBytes,
		TrashRetentionDays:     req.TrashRetentionDays,
		PasswordMinLength:      req.PasswordMinLength,
		ShareDefaultExpireDays: req.ShareDefaultExpireDays,
		ShareMaxDownloads:      req.ShareMaxDownloads,
		ShareDirectEnabled:     req.ShareDirectEnabled,
		ThumbnailEnabled:       req.ThumbnailEnabled,
		AllocationStrategy:     req.AllocationStrategy,
		MailEnabled:            req.MailEnabled,
		MailHost:               req.MailHost,
		MailPort:               req.MailPort,
		MailUser:               req.MailUser,
		MailPassword:           req.MailPassword,
		MailFrom:               req.MailFrom,
		MailSSL:                req.MailSSL,
		ChatEnabled:            req.ChatEnabled,
		OfflineEnabled:         req.OfflineEnabled,
		OfflineDownloader:      req.OfflineDownloader,
		OfflineAria2RPCURL:     req.OfflineAria2RPCURL,
		OfflineAria2Secret:     req.OfflineAria2Secret,
		OfflineQBittorrentURL:  req.OfflineQBittorrentURL,
		OfflineQBittorrentUser: req.OfflineQBittorrentUser,
		OfflineQBittorrentPass: req.OfflineQBittorrentPass,
		OfflineDownloadDir:     req.OfflineDownloadDir,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// RefreshThumbnails POST /api/v1/admin/settings/thumbnails/refresh
// 扫描系统内尚无缩略图的存量图片文件，批量提交后台异步生成任务。
func (h *AdminHandler) RefreshThumbnails(c *gin.Context) {
	user := CurrentUser(c)
	actorID := uint64(0)
	if user != nil {
		actorID = user.ID
	}
	result, err := h.files.RefreshMissingThumbnails(c.Request.Context(), requestMeta(c), actorID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

type testMailRequest struct {
	To string `json:"to" binding:"required"`
}

// SendTestMail POST /api/v1/admin/settings/mail/test：使用已保存的邮箱配置发送一封测试邮件。
func (h *AdminHandler) SendTestMail(c *gin.Context) {
	var req testMailRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	actorID := uint64(0)
	if actor != nil {
		actorID = actor.ID
	}
	if err := h.settings.SendTestMail(c.Request.Context(), requestMeta(c), actorID, req.To); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"sent": true})
}

// buildLogsQuery 组装日志查询参数（时间解析失败时返回 false）。
func buildLogsQuery(c *gin.Context, parseTime func(string) (*time.Time, error)) (service.ListLogsQuery, bool) {
	q := service.ListLogsQuery{
		Page:         parseQueryInt(c, "page", 1),
		PageSize:     parseQueryInt(c, "page_size", 50),
		UserID:       parseQueryUint(c, "user_id"),
		Action:       c.Query("action"),
		ResourceType: c.Query("resource_type"),
		Username:     c.Query("username"),
	}
	if raw := c.Query("time_from"); raw != "" {
		t, err := parseTime(raw)
		if err != nil {
			response.Fail(c, err)
			return q, false
		}
		q.TimeFrom = t
	}
	if raw := c.Query("time_to"); raw != "" {
		t, err := parseTime(raw)
		if err != nil {
			response.Fail(c, err)
			return q, false
		}
		q.TimeTo = t
	}
	if raw := c.Query("success"); raw != "" {
		success := raw == "true" || raw == "1"
		q.Success = &success
	}
	return q, true
}

// ListAuditLogs GET /api/v1/admin/audit-logs：审计日志查询（需 audit:view）。
func (h *AdminHandler) ListAuditLogs(c *gin.Context) {
	q, ok := buildLogsQuery(c, service.ParseLogTime)
	if !ok {
		return
	}
	result, err := h.admin.ListAuditLogs(c.Request.Context(), q)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

// ExportAuditLogs GET /api/v1/admin/audit-logs/export：审计日志 CSV 导出（需 audit:view，最多 10000 行）。
func (h *AdminHandler) ExportAuditLogs(c *gin.Context) {
	q, ok := buildLogsQuery(c, service.ParseLogTime)
	if !ok {
		return
	}
	data, err := h.admin.ExportAuditLogs(c.Request.Context(), q)
	if err != nil {
		response.Fail(c, err)
		return
	}
	filename := "audit-logs-" + time.Now().Format("20060102-150405") + ".csv"
	c.Header("Content-Disposition", "attachment; filename="+filename)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}

// ListLoginLogs GET /api/v1/admin/login-logs：登录日志查询（需 audit:view）。
func (h *AdminHandler) ListLoginLogs(c *gin.Context) {
	q, ok := buildLogsQuery(c, service.ParseLogTime)
	if !ok {
		return
	}
	result, err := h.admin.ListLoginLogs(c.Request.Context(), q)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

// ListTasks GET /api/v1/admin/tasks：任务中心（需 task:view；type / status 过滤）。
func (h *AdminHandler) ListTasks(c *gin.Context) {
	q := service.ListLogsQuery{
		Page:         parseQueryInt(c, "page", 1),
		PageSize:     parseQueryInt(c, "page_size", 50),
		Action:       c.Query("type"),
		ResourceType: c.Query("status"),
	}
	result, err := h.admin.ListTasks(c.Request.Context(), q)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}
