package handler

import (
	"io"
	"net/http"
	"path"

	"github.com/gin-gonic/gin"

	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// ArchiveList GET /files/:id/archive?path=
// 列出压缩包内指定目录（不传 path 为根目录）的直接子项与整包统计。
func (h *FileHandler) ArchiveList(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.files.ListArchive(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// ArchiveContent GET /files/:id/archive/content?path=
// 读取压缩包内文本 / 代码 / Markdown 文件原文（≤2MB）。
func (h *FileHandler) ArchiveContent(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.files.GetArchiveContent(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// ArchiveEntry GET /files/:id/archive/entry?path=&inline=1
// 读取压缩包内单个文件字节流：inline=1 仅允许安全的图片 / 音视频 / PDF 内联查看，其余按附件下载。
func (h *FileHandler) ArchiveEntry(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	inline := c.Query("inline") == "1"
	res, err := h.files.OpenArchiveEntry(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"), inline)
	if err != nil {
		response.Fail(c, err)
		return
	}
	defer func() { _ = res.Reader.Close() }()

	name := path.Base(res.Entry.Path)
	contentType := res.MimeType
	if inline {
		contentType = previewContentType(res.MimeType, name, res.Kind)
		c.Header("Content-Disposition", contentDispositionInline(name))
		c.Header("Cache-Control", "private, max-age=300")
	} else {
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Header("Content-Disposition", contentDispositionAttachment(name))
		c.Header("Cache-Control", "private, no-store")
	}
	c.Header("Content-Type", contentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Status(http.StatusOK)
	if _, copyErr := io.Copy(c.Writer, res.Reader); copyErr != nil {
		h.logger.Warn("压缩包条目流出中断", "file_id", id, "entry", res.Entry.Path, "error", copyErr)
	}
}

// ArchiveExtract POST /files/:id/extract
// 在线解压压缩包到指定目录下的同名新文件夹（自动去除单一顶层目录、同名目录自动追加序号）。
func (h *FileHandler) ArchiveExtract(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		TargetParentID uint64 `json:"target_parent_id"`
		TargetName     string `json:"target_name"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.files.ExtractArchive(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), service.ExtractArchiveInput{
		TargetParentID: req.TargetParentID,
		TargetName:     req.TargetName,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}
