package handler

import (
	"github.com/gin-gonic/gin"

	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// PrivacyHandler 处理隐私空间门禁接口（docs/04 §3.10）。
type PrivacyHandler struct {
	privacy *service.PrivacyService
}

// NewPrivacyHandler 创建隐私空间处理器。
func NewPrivacyHandler(p *service.PrivacyService) *PrivacyHandler {
	return &PrivacyHandler{privacy: p}
}

// List GET /privacy/folders
func (h *PrivacyHandler) List(c *gin.Context) {
	items, err := h.privacy.ListFolders(c.Request.Context(), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// Set POST /privacy/folders
func (h *PrivacyHandler) Set(c *gin.Context) {
	var req struct {
		FileID          uint64 `json:"file_id"`
		Password        string `json:"password"`
		AutoLockMinutes int    `json:"auto_lock_minutes"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.privacy.SetPrivacy(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), req.FileID, req.Password, req.AutoLockMinutes)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Unlock POST /privacy/unlock
func (h *PrivacyHandler) Unlock(c *gin.Context) {
	var req struct {
		FileID   uint64 `json:"file_id"`
		Password string `json:"password"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.privacy.Unlock(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), req.FileID, req.Password)
	if err != nil {
		response.Fail(c, err)
		return
	}
	c.Header("X-Privacy-Token", res.UnlockToken)
	response.OK(c, res)
}

// Lock POST /privacy/lock
func (h *PrivacyHandler) Lock(c *gin.Context) {
	var req struct {
		FileID uint64 `json:"file_id"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if err := h.privacy.Lock(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), req.FileID); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"locked": true})
}

// ChangePassword PUT /privacy/folders/:file_id/password
func (h *PrivacyHandler) ChangePassword(c *gin.Context) {
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.privacy.ChangePassword(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), fileID, req.NewPassword)
	if err != nil {
		response.Fail(c, err)
		return
	}
	c.Header("X-Privacy-Token", res.UnlockToken)
	response.OK(c, res)
}

// Remove DELETE /privacy/folders/:file_id
func (h *PrivacyHandler) Remove(c *gin.Context) {
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	if err := h.privacy.RemovePrivacy(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), fileID); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"removed": true})
}

// Status GET /privacy/status?file_id=
func (h *PrivacyHandler) Status(c *gin.Context) {
	fileID, ok := parseQueryID(c, "file_id")
	if !ok || fileID == 0 {
		response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "file_id 不能为空"))
		return
	}
	res, err := h.privacy.Status(c.Request.Context(), CurrentUser(c).ID, fileID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Reset POST /privacy/folders/:file_id/reset（管理员重置隐私密码，需 user:manage 权限）
func (h *PrivacyHandler) Reset(c *gin.Context) {
	fileID, ok := parseIDParam(c, "file_id")
	if !ok {
		return
	}
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if err := h.privacy.AdminReset(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), fileID, req.NewPassword); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"reset": true})
}
