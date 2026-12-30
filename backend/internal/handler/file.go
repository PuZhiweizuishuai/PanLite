package handler

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
	"panlite/internal/storage"
)

// FileHandler 处理文件 / 文件夹管理、下载与 ZIP 打包接口（docs/04 §3.4 / §3.9）。
type FileHandler struct {
	files  *service.FileService
	logger *slog.Logger
}

// NewFileHandler 创建文件处理器。
func NewFileHandler(files *service.FileService, logger *slog.Logger) *FileHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &FileHandler{files: files, logger: logger}
}

// parseQueryID 解析可为 0 的 uint64 查询参数（缺省为 0；非法值返回参数错误）。
func parseQueryID(c *gin.Context, name string) (uint64, bool) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return 0, true
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "无效的 "+name+" 参数"))
		return 0, false
	}
	return v, true
}

// List GET /files?parent_id=&tag_id=&kind=&keyword=&sort=&order=&page=&page_size=
func (h *FileHandler) List(c *gin.Context) {
	user := CurrentUser(c)
	parentID, ok := parseQueryID(c, "parent_id")
	if !ok {
		return
	}
	tagID, ok := parseQueryID(c, "tag_id")
	if !ok {
		return
	}
	res, err := h.files.List(c.Request.Context(), user.ID, service.FileListInput{
		ParentID: parentID,
		TagID:    tagID,
		Kind:     c.Query("kind"),
		Keyword:  c.Query("keyword"),
		Sort:     c.Query("sort"),
		Order:    c.Query("order"),
		Page:     parseQueryInt(c, "page", 1),
		PageSize: parseQueryInt(c, "page_size", 50),
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Recent GET /files/recent?kind=&page=&page_size= 最近使用（按访问时间倒序）
func (h *FileHandler) Recent(c *gin.Context) {
	res, err := h.files.Recent(c.Request.Context(), CurrentUser(c).ID, c.Query("kind"), parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 50))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Starred GET /files/starred?kind=&sort=&order=&page=&page_size= 收藏列表
func (h *FileHandler) Starred(c *gin.Context) {
	res, err := h.files.Starred(c.Request.Context(), CurrentUser(c).ID, c.Query("kind"), c.Query("sort"), c.Query("order"), parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 50))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Search GET /files/search?keyword=&kind=&sort=&order=&page=&page_size= 全局搜索（名称 / 备注 / 标签）
func (h *FileHandler) Search(c *gin.Context) {
	res, err := h.files.Search(c.Request.Context(), CurrentUser(c).ID, c.Query("keyword"), c.Query("kind"), c.Query("sort"), c.Query("order"), parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 50))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Tree GET /files/tree?parent_id= 目录树懒加载（仅返回子文件夹）
func (h *FileHandler) Tree(c *gin.Context) {
	user := CurrentUser(c)
	parentID, ok := parseQueryID(c, "parent_id")
	if !ok {
		return
	}
	items, err := h.files.Tree(c.Request.Context(), user.ID, parentID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// Get GET /files/:id
func (h *FileHandler) Get(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	detail, err := h.files.Get(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, detail)
}

// CreateFolder POST /files/folder
func (h *FileHandler) CreateFolder(c *gin.Context) {
	var req struct {
		ParentID uint64 `json:"parent_id"`
		Name     string `json:"name"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.files.CreateFolder(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.CreateFolderInput{ParentID: req.ParentID, Name: req.Name})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Update PATCH /files/:id
func (h *FileHandler) Update(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Remark      *string `json:"remark"`
		CoverFileID *uint64 `json:"cover_file_id"`
		IsStarred   *bool   `json:"is_starred"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.files.Update(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), service.UpdateFileInput{
		Name: req.Name, Remark: req.Remark, CoverFileID: req.CoverFileID, IsStarred: req.IsStarred,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Move POST /files/move
func (h *FileHandler) Move(c *gin.Context) {
	var req struct {
		IDs            []uint64 `json:"ids"`
		TargetParentID uint64   `json:"target_parent_id"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.files.Move(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.BatchTargetInput{IDs: req.IDs, TargetParentID: req.TargetParentID})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Copy POST /files/copy
func (h *FileHandler) Copy(c *gin.Context) {
	var req struct {
		IDs            []uint64 `json:"ids"`
		TargetParentID uint64   `json:"target_parent_id"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.files.Copy(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.BatchTargetInput{IDs: req.IDs, TargetParentID: req.TargetParentID})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Delete DELETE /files
func (h *FileHandler) Delete(c *gin.Context) {
	var req struct {
		IDs []uint64 `json:"ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.files.Delete(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), req.IDs)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Download GET /files/:id/download 代理下载（支持 Range，强制 attachment）
func (h *FileHandler) Download(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	info, err := h.files.PrepareDownload(ctx, CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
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
	contentType := f.MimeType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Content-Type", contentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", contentDispositionAttachment(f.Name))

	if rs, ok := rc.(io.ReadSeeker); ok {
		// 本地文件 *os.File 支持 Seek，由 ServeContent 处理 Range / If-Modified-Since / 416
		http.ServeContent(c.Writer, c.Request, "", f.UpdatedAt, rs)
		return
	}
	if f.Size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
	}
	c.Status(http.StatusOK)
	if _, copyErr := io.Copy(c.Writer, rc); copyErr != nil {
		h.logger.Warn("下载流写出中断", "file_id", f.ID, "error", copyErr)
	}
}

// DownloadURL GET /files/:id/download-url
func (h *FileHandler) DownloadURL(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.files.DownloadURL(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// PreviewURL GET /files/:id/preview-url 返回预览类型与短时效签名链接（或内容接口标记）
func (h *FileHandler) PreviewURL(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.files.PreviewURL(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Content GET /files/:id/content 文本 / 代码 / Markdown 原文（Vditor 渲染）
func (h *FileHandler) Content(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.files.GetContent(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UpdateContent PUT /files/:id/content 在线编辑保存文本 / 代码 / Markdown 内容
func (h *FileHandler) UpdateContent(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Content *string `json:"content"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.Content == nil {
		response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "缺少 content 字段"))
		return
	}
	res, err := h.files.SaveContent(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), *req.Content)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Thumbnails GET /files/thumbnails?ids=1,2,3 批量获取有缩略图文件的签名访问地址
func (h *FileHandler) Thumbnails(c *gin.Context) {
	raw := strings.TrimSpace(c.Query("ids"))
	ids := make([]uint64, 0)
	if raw != "" {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			v, err := strconv.ParseUint(part, 10, 64)
			if err != nil || v == 0 {
				response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "无效的 ids 参数"))
				return
			}
			ids = append(ids, v)
		}
	}
	res, err := h.files.ThumbnailURLs(c.Request.Context(), CurrentUser(c).ID, ids)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// RawThumbnail GET /thumbnail/:id?uid=&exp=&sig= 浏览器原生的签名缩略图访问
func (h *FileHandler) RawThumbnail(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid, ok := parseQueryID(c, "uid")
	if !ok || uid == 0 {
		response.Fail(c, errors2.ErrUnauthorized)
		return
	}
	expRaw := strings.TrimSpace(c.Query("exp"))
	sig := strings.TrimSpace(c.Query("sig"))
	var exp int64
	if expRaw != "" {
		if v, err := strconv.ParseInt(expRaw, 10, 64); err == nil {
			exp = v
		}
	}
	if !h.files.VerifyThumbSignature(uid, id, exp, sig) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnauthorized, "缩略图链接无效或已过期"))
		return
	}
	ctx := c.Request.Context()
	if pt := strings.TrimSpace(c.Query("ptoken")); pt != "" {
		ctx = service.WithPrivacyToken(ctx, pt)
		c.Header("Cache-Control", "private, no-store")
	} else {
		c.Header("Cache-Control", "private, max-age=600")
	}
	info, err := h.files.PrepareThumbnail(ctx, uid, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	rc, err := info.Driver.Get(ctx, info.File.ThumbnailKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			response.Fail(c, errors2.ErrFileNotFound)
			return
		}
		response.Fail(c, errors2.Wrap(errors2.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取缩略图失败", err))
		return
	}
	defer func() { _ = rc.Close() }()
	c.Header("Content-Type", "image/jpeg")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, "", info.File.UpdatedAt, rs)
		return
	}
	c.Status(http.StatusOK)
	if _, copyErr := io.Copy(c.Writer, rc); copyErr != nil {
		h.logger.Warn("缩略图流写出中断", "file_id", info.File.ID, "error", copyErr)
	}
}

// RawPreview GET /preview/:id?uid=&exp=&sig= 浏览器原生的签名内联预览（图片 / 音视频 / PDF）
func (h *FileHandler) RawPreview(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid, ok := parseQueryID(c, "uid")
	if !ok || uid == 0 {
		response.Fail(c, errors2.ErrUnauthorized)
		return
	}
	expRaw := strings.TrimSpace(c.Query("exp"))
	sig := strings.TrimSpace(c.Query("sig"))
	var exp int64
	if expRaw != "" {
		if v, err := strconv.ParseInt(expRaw, 10, 64); err == nil {
			exp = v
		}
	}
	if !h.files.VerifyPreviewSignature(uid, id, exp, sig) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnauthorized, "预览链接无效或已过期"))
		return
	}
	ctx := c.Request.Context()
	if pt := strings.TrimSpace(c.Query("ptoken")); pt != "" {
		ctx = service.WithPrivacyToken(ctx, pt)
		c.Header("Cache-Control", "private, no-store")
	}
	info, kind, err := h.files.PrepareRawPreview(ctx, uid, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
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
	c.Header("Content-Type", previewContentType(f.MimeType, f.Name, kind))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("Content-Disposition", contentDispositionInline(f.Name))
	c.Header("Referrer-Policy", "no-referrer")
	// 内联预览（尤其 PDF）由同源页面 <iframe> 承载，覆盖全局 X-Frame-Options: DENY，仅放行同源嵌入
	c.Header("X-Frame-Options", "SAMEORIGIN")

	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, "", f.UpdatedAt, rs)
		return
	}
	if f.Size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
	}
	c.Status(http.StatusOK)
	if _, copyErr := io.Copy(c.Writer, rc); copyErr != nil {
		h.logger.Warn("预览流写出中断", "file_id", f.ID, "error", copyErr)
	}
}

// previewContentType 返回内联预览的内容类型；禁止把危险类型按 HTML / SVG 提供。
func previewContentType(stored, name, kind string) string {
	ct := strings.ToLower(strings.TrimSpace(stored))
	if ct != "" && ct != "application/octet-stream" && !strings.Contains(ct, "html") && ct != "image/svg+xml" {
		return ct
	}
	ext := strings.ToLower(filepath.Ext(name))
	if mt := mime.TypeByExtension(ext); mt != "" {
		if i := strings.Index(mt, ";"); i >= 0 {
			mt = strings.TrimSpace(mt[:i])
		}
		if !strings.Contains(mt, "html") && mt != "image/svg+xml" {
			return mt
		}
	}
	switch kind {
	case service.PreviewKindImage:
		return "image/*"
	case service.PreviewKindVideo:
		return "video/*"
	case service.PreviewKindAudio:
		return "audio/*"
	case service.PreviewKindPDF:
		return "application/pdf"
	}
	return "application/octet-stream"
}

// Zip POST /files/zip 同步流式 ZIP；大批量或 async=true 时转异步任务
func (h *FileHandler) Zip(c *gin.Context) {
	var req struct {
		IDs   []uint64 `json:"ids"`
		Async bool     `json:"async"`
	}
	if !bindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	res, err := h.files.RequestZip(ctx, CurrentUser(c).ID, req.IDs, req.Async)
	if err != nil {
		response.Fail(c, err)
		return
	}
	if res.Async {
		response.OK(c, gin.H{"async": true, "task_id": res.TaskID})
		return
	}
	downloadName := fmt.Sprintf("panlite-%s.zip", time.Now().Format("20060102-150405"))
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", contentDispositionAttachment(downloadName))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Status(http.StatusOK)
	if err := h.files.StreamZip(ctx, &flushWriter{w: c.Writer}, res.Plan); err != nil {
		h.logger.Warn("ZIP 流式打包中断", "error", err)
	}
}

// DownloadZipTask GET /files/zip/:task_id 下载异步打包结果
func (h *FileHandler) DownloadZipTask(c *gin.Context) {
	taskID, ok := parseIDParam(c, "task_id")
	if !ok {
		return
	}
	path, name, _, err := h.files.TaskZipDownload(c.Request.Context(), CurrentUser(c).ID, taskID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.FileAttachment(path, name)
}

// flushWriter 每次写入后刷新响应，降低流式 ZIP 的首字节延迟。
type flushWriter struct {
	w gin.ResponseWriter
}

func (f *flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err == nil {
		f.w.Flush()
	}
	return n, err
}

// contentDispositionAttachment 构造兼容 ASCII 与 UTF-8 文件名的 attachment 头（RFC 5987）。
func contentDispositionAttachment(name string) string {
	fallback := asciiFallbackName(name)
	encoded := url.PathEscape(name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, encoded)
}

// contentDispositionInline 构造内联预览的 Content-Disposition 头（RFC 5987）。
func contentDispositionInline(name string) string {
	fallback := asciiFallbackName(name)
	encoded := url.PathEscape(name)
	return fmt.Sprintf(`inline; filename="%s"; filename*=UTF-8''%s`, fallback, encoded)
}

func asciiFallbackName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 0x20 && r < 0x7f && r != '"' && r != '\\' && r != ';' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || strings.Trim(out, "_") == "" {
		return "download"
	}
	return out
}
