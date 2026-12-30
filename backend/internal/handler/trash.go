package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// TrashHandler 处理回收站接口（docs/04 §3.6）。
type TrashHandler struct {
	files *service.FileService
}

// NewTrashHandler 创建回收站处理器。
func NewTrashHandler(files *service.FileService) *TrashHandler {
	return &TrashHandler{files: files}
}

// List GET /trash?page=&page_size=
func (h *TrashHandler) List(c *gin.Context) {
	res, err := h.files.ListTrash(c.Request.Context(), CurrentUser(c).ID, parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 50))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Restore POST /trash/restore
func (h *TrashHandler) Restore(c *gin.Context) {
	var req struct {
		IDs []uint64 `json:"ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.files.Restore(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), req.IDs)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Purge DELETE /trash（ids 为空表示清空回收站）
func (h *TrashHandler) Purge(c *gin.Context) {
	var req struct {
		IDs []uint64 `json:"ids"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.Fail(c, errors.New(errors.CodeInvalidParams, http.StatusBadRequest, "请求参数格式错误"))
			return
		}
	}
	res, err := h.files.Purge(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), req.IDs)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}
