package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// UploadHandler 处理秒传与分片上传接口（docs/04 §3.5）。
type UploadHandler struct {
	uploads *service.UploadService
}

// NewUploadHandler 创建上传处理器。
func NewUploadHandler(uploads *service.UploadService) *UploadHandler {
	return &UploadHandler{uploads: uploads}
}

// Instant POST /uploads/instant
func (h *UploadHandler) Instant(c *gin.Context) {
	var req struct {
		ParentID uint64 `json:"parent_id"`
		PolicyID uint64 `json:"policy_id"`
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		SHA256   string `json:"sha256"`
		Conflict string `json:"conflict"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.uploads.Instant(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.InstantUploadInput{
		ParentID: req.ParentID, PolicyID: req.PolicyID, Name: req.Name, Size: req.Size, SHA256: req.SHA256, Conflict: req.Conflict,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Init POST /uploads/init
func (h *UploadHandler) Init(c *gin.Context) {
	var req struct {
		ParentID uint64 `json:"parent_id"`
		PolicyID uint64 `json:"policy_id"`
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		SHA256   string `json:"sha256"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.uploads.Init(c.Request.Context(), CurrentUser(c).ID, service.InitUploadInput{
		ParentID: req.ParentID, PolicyID: req.PolicyID, Name: req.Name, Size: req.Size, SHA256: req.SHA256,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// GetSession GET /uploads/:sid 查询已上传分片（断点续传）
func (h *UploadHandler) GetSession(c *gin.Context) {
	sid := c.Param("sid")
	if sid == "" {
		response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "缺少上传会话 ID"))
		return
	}
	res, err := h.uploads.GetSession(c.Request.Context(), CurrentUser(c).ID, sid)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// PutPart PUT /uploads/:sid/parts/:index 上传分片（请求体为分片原始字节）
func (h *UploadHandler) PutPart(c *gin.Context) {
	sid := c.Param("sid")
	if sid == "" {
		response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "缺少上传会话 ID"))
		return
	}
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || index < 0 {
		response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "无效的分片序号"))
		return
	}
	part, err := h.uploads.PutPart(c.Request.Context(), CurrentUser(c).ID, sid, index, c.Request.Body, c.Request.ContentLength)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, part)
}

// Complete POST /uploads/:sid/complete（请求体可选）
func (h *UploadHandler) Complete(c *gin.Context) {
	sid := c.Param("sid")
	if sid == "" {
		response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "缺少上传会话 ID"))
		return
	}
	var req struct {
		Conflict string `json:"conflict"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "请求参数格式错误"))
			return
		}
	}
	file, err := h.uploads.Complete(c.Request.Context(), CurrentUser(c).ID, sid, requestMeta(c), service.CompleteUploadInput{Conflict: req.Conflict})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, file)
}

// Cancel DELETE /uploads/:sid
func (h *UploadHandler) Cancel(c *gin.Context) {
	sid := c.Param("sid")
	if sid == "" {
		response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "缺少上传会话 ID"))
		return
	}
	if err := h.uploads.Cancel(c.Request.Context(), CurrentUser(c).ID, sid); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"canceled": true})
}
