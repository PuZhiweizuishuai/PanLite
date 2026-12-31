package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
	"panlite/internal/storage"
)

// ShareHandler 处理分享管理与公开 / 内部访问接口（docs/04 §3.7）。
type ShareHandler struct {
	shares *service.ShareService
}

// NewShareHandler 创建分享处理器。
func NewShareHandler(shares *service.ShareService) *ShareHandler {
	return &ShareHandler{shares: shares}
}

func parseQueryUint(c *gin.Context, name string) uint64 {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseOptionalTime(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	layouts := []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"}
	for i, layout := range layouts {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			if i == len(layouts)-1 {
				// 仅日期：按当天 23:59:59 生效
				t = t.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
			}
			return &t, nil
		}
	}
	return nil, errors2.New(errors2.CodeInvalidParams, http.StatusBadRequest, "expires_at 时间格式无效")
}

// Create POST /shares
func (h *ShareHandler) Create(c *gin.Context) {
	var req struct {
		FileID        uint64                     `json:"file_id"`
		Kind          string                     `json:"kind"`
		Password      string                     `json:"password"`
		ExpireDays    *int                       `json:"expire_days"`
		ExpiresAt     string                     `json:"expires_at"`
		MaxDownloads  *int                       `json:"max_downloads"`
		AllowPreview  *bool                      `json:"allow_preview"`
		AllowDownload *bool                      `json:"allow_download"`
		Targets       []service.ShareTargetInput `json:"targets"`
	}
	if !bindJSON(c, &req) {
		return
	}
	expiresAt, err := parseOptionalTime(req.ExpiresAt)
	if err != nil {
		response.Fail(c, err)
		return
	}
	dto, err := h.shares.CreateShare(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.CreateShareInput{
		FileID: req.FileID, Kind: req.Kind, Password: req.Password, ExpireDays: req.ExpireDays,
		ExpiresAt: expiresAt, MaxDownloads: req.MaxDownloads, AllowPreview: req.AllowPreview,
		AllowDownload: req.AllowDownload, Targets: req.Targets,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// List GET /shares
func (h *ShareHandler) List(c *gin.Context) {
	res, err := h.shares.ListShares(c.Request.Context(), CurrentUser(c).ID,
		c.Query("kind"), c.Query("status"), parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 20))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Targets GET /shares/targets（内部分享可选目标用户 / 角色）
func (h *ShareHandler) Targets(c *gin.Context) {
	res, err := h.shares.ListTargets(c.Request.Context(), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Received GET /shares/received
func (h *ShareHandler) Received(c *gin.Context) {
	items, err := h.shares.ListReceived(c.Request.Context(), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// Update PUT /shares/:id
func (h *ShareHandler) Update(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Password      *string                     `json:"password"`
		ExpireDays    *int                        `json:"expire_days"`
		MaxDownloads  *int                        `json:"max_downloads"`
		AllowPreview  *bool                       `json:"allow_preview"`
		AllowDownload *bool                       `json:"allow_download"`
		Targets       *[]service.ShareTargetInput `json:"targets"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.shares.UpdateShare(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), service.UpdateShareInput{
		Password: req.Password, ExpireDays: req.ExpireDays, MaxDownloads: req.MaxDownloads,
		AllowPreview: req.AllowPreview, AllowDownload: req.AllowDownload, Targets: req.Targets,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Delete DELETE /shares/:id（取消分享）
func (h *ShareHandler) Delete(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.shares.RevokeShare(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c)); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"revoked": true})
}

// Logs GET /shares/:id/logs
func (h *ShareHandler) Logs(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.shares.ListLogs(c.Request.Context(), CurrentUser(c).ID, id,
		parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 20))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// ---------- 公开分享（免登录，/public/shares/:token） ----------

func shareTokenHeader(c *gin.Context) string {
	return strings.TrimSpace(c.GetHeader("X-Share-Token"))
}

// PublicMeta GET /public/shares/:token
func (h *ShareHandler) PublicMeta(c *gin.Context) {
	meta, err := h.shares.GetPublicMeta(c.Request.Context(), c.Param("token"), requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, meta)
}

// PublicUnlock POST /public/shares/:token/unlock
func (h *ShareHandler) PublicUnlock(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.shares.UnlockPublicShare(c.Request.Context(), c.Param("token"), req.Password, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// PublicFiles GET /public/shares/:token/files
func (h *ShareHandler) PublicFiles(c *gin.Context) {
	res, err := h.shares.BrowsePublic(c.Request.Context(), c.Param("token"), shareTokenHeader(c),
		parseQueryUint(c, "parent_id"), parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 100))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// PublicDownload GET /public/shares/:token/download/:file_id
func (h *ShareHandler) PublicDownload(c *gin.Context) {
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	info, err := h.shares.PreparePublicDownload(c.Request.Context(), c.Param("token"), shareTokenHeader(c), fileID, "download", requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	serveDownloadInfo(c, info, false, "", "private, no-store")
}

// PublicPreview GET /public/shares/:token/preview/:file_id
func (h *ShareHandler) PublicPreview(c *gin.Context) {
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	info, err := h.shares.PreparePublicDownload(c.Request.Context(), c.Param("token"), shareTokenHeader(c), fileID, "preview", requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	kind := service.PreviewKindFor(info.File.Name, info.File.MimeType)
	if !service.IsRawInlineKind(kind) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnsupportedType, "该类型不支持直接内联预览，请使用内容接口或下载"))
		return
	}
	serveDownloadInfo(c, info, true, kind, "private, no-store")
}

// PublicDirect GET|HEAD /public/direct/:token
// 直链分享（对象存储风格）：免登录直接返回文件原始内容，无落地页。
// 图片 / 音视频 / PDF 等安全类型内联返回（支持 Range 断点 / 拖动播放），其余类型强制按附件下载；?download=1 强制下载。
func (h *ShareHandler) PublicDirect(c *gin.Context) {
	info, err := h.shares.PreparePublicDirect(c.Request.Context(), c.Param("token"), requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	forceDownload := c.Query("download") == "1" || strings.EqualFold(c.Query("download"), "true")
	kind := service.PreviewKindFor(info.File.Name, info.File.MimeType)
	serveDirectInfo(c, info, !forceDownload && service.IsRawInlineKind(kind), kind)
}

// PublicContent GET /public/shares/:token/content/:file_id
func (h *ShareHandler) PublicContent(c *gin.Context) {
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	res, err := h.shares.PublicContent(c.Request.Context(), c.Param("token"), shareTokenHeader(c), fileID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

type shareZipRequest struct {
	IDs     []uint64 `json:"ids"`
	FileIDs []uint64 `json:"file_ids"`
}

// PublicZip POST /public/shares/:token/zip
func (h *ShareHandler) PublicZip(c *gin.Context) {
	var req shareZipRequest
	_ = c.ShouldBindJSON(&req)
	ids := append(append([]uint64{}, req.IDs...), req.FileIDs...)
	plan, err := h.shares.PreparePublicZip(c.Request.Context(), c.Param("token"), shareTokenHeader(c), ids, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	streamZipPlan(c, h.shares, plan, "share-files.zip")
}

// ---------- 内部分享访问（需登录 + 目标 ACL） ----------

// InternalFiles GET /shares/:id/files
func (h *ShareHandler) InternalFiles(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.shares.BrowseInternal(c.Request.Context(), CurrentUser(c).ID, id,
		parseQueryUint(c, "parent_id"), parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 100))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// InternalDownload GET /shares/:id/download/:file_id
func (h *ShareHandler) InternalDownload(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	info, err := h.shares.PrepareInternalDownload(c.Request.Context(), CurrentUser(c).ID, id, fileID, "download", requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	serveDownloadInfo(c, info, false, "", "private, no-store")
}

// InternalPreview GET /shares/:id/preview/:file_id
func (h *ShareHandler) InternalPreview(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	info, err := h.shares.PrepareInternalDownload(c.Request.Context(), CurrentUser(c).ID, id, fileID, "preview", requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	kind := service.PreviewKindFor(info.File.Name, info.File.MimeType)
	if !service.IsRawInlineKind(kind) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnsupportedType, "该类型不支持直接内联预览"))
		return
	}
	serveDownloadInfo(c, info, true, kind, "private, no-store")
}

// InternalContent GET /shares/:id/content/:file_id
func (h *ShareHandler) InternalContent(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	res, err := h.shares.InternalContent(c.Request.Context(), CurrentUser(c).ID, id, fileID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// InternalZip POST /shares/:id/zip
func (h *ShareHandler) InternalZip(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req shareZipRequest
	_ = c.ShouldBindJSON(&req)
	ids := append(append([]uint64{}, req.IDs...), req.FileIDs...)
	plan, err := h.shares.PrepareInternalZip(c.Request.Context(), CurrentUser(c).ID, id, ids, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	streamZipPlan(c, h.shares, plan, "share-files.zip")
}

func streamZipPlan(c *gin.Context, svc *service.ShareService, plan *service.ZipPlan, filename string) {
	c.Header("Content-Type", "application/zip")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", contentDispositionAttachment(filename))
	c.Status(http.StatusOK)
	if err := svc.StreamZip(c.Request.Context(), c.Writer, plan); err != nil {
		// 响应头已写出，只能记录日志并中断连接
		_ = c.Error(err)
		return
	}
}

// serveDownloadInfo 将文件对象写出为下载（inline=false）或内联预览（inline=true）。
func serveDownloadInfo(c *gin.Context, info *service.DownloadInfo, inline bool, kind, cacheControl string) {
	ctx := c.Request.Context()
	rc, err := info.Driver.Get(ctx, info.File.ObjectKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			response.Fail(c, errors2.ErrFileNotFound)
			return
		}
		response.Fail(c, errors2.Wrap(errors2.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取文件对象失败", err))
		return
	}
	defer func() { _ = rc.Close() }()
	f := info.File
	if inline {
		c.Header("Content-Type", previewContentType(f.MimeType, f.Name, kind))
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", cacheControl)
		c.Header("Content-Disposition", contentDispositionInline(f.Name))
		c.Header("Referrer-Policy", "no-referrer")
		// 内联预览（尤其 PDF）由同源页面 <iframe> 承载，覆盖全局 X-Frame-Options: DENY，仅放行同源嵌入
		c.Header("X-Frame-Options", "SAMEORIGIN")
	} else {
		contentType := strings.TrimSpace(f.MimeType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Header("Content-Type", contentType)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Header("Cache-Control", cacheControl)
		c.Header("Content-Disposition", contentDispositionAttachment(f.Name))
	}
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, "", f.UpdatedAt, rs)
		return
	}
	if f.Size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)
}

// serveDirectInfo 写出直链分享内容：inline=true 仅用于图片 / 音视频 / PDF 等安全类型，
// 允许 Range 与跨站嵌入；其余类型强制附件 + CSP sandbox，避免 HTML / SVG 等同源执行。
func serveDirectInfo(c *gin.Context, info *service.DownloadInfo, inline bool, kind string) {
	ctx := c.Request.Context()
	rc, err := info.Driver.Get(ctx, info.File.ObjectKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			response.Fail(c, errors2.ErrFileNotFound)
			return
		}
		response.Fail(c, errors2.Wrap(errors2.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取文件对象失败", err))
		return
	}
	defer func() { _ = rc.Close() }()
	f := info.File
	if inline {
		c.Header("Content-Type", previewContentType(f.MimeType, f.Name, kind))
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "private, max-age=300")
		c.Header("Content-Disposition", contentDispositionInline(f.Name))
		c.Header("Referrer-Policy", "no-referrer")
		// 直链用于对象存储风格的外部引用（如 <img>/<video>/<iframe> 嵌入），移除全局 X-Frame-Options: DENY
		c.Writer.Header().Del("X-Frame-Options")
	} else {
		contentType := strings.TrimSpace(f.MimeType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Header("Content-Type", contentType)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Header("Cache-Control", "private, no-store")
		c.Header("Content-Disposition", contentDispositionAttachment(f.Name))
	}
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, "", f.UpdatedAt, rs)
		return
	}
	if f.Size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
	}
	c.Status(http.StatusOK)
	if c.Request.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(c.Writer, rc)
}
