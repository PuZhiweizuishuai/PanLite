package handler

import (
	"github.com/gin-gonic/gin"

	errs "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// WebDAVHandler 提供个人 WebDAV 管理接口（/api/v1/users/me/webdav*）。
type WebDAVHandler struct {
	webdav *service.WebDAVService
}

// NewWebDAVHandler 创建 WebDAV 管理处理器。
func NewWebDAVHandler(webdav *service.WebDAVService) *WebDAVHandler {
	return &WebDAVHandler{webdav: webdav}
}

// Overview GET /api/v1/users/me/webdav：开关状态、连接用户名 / 路径与未吊销设备列表。
func (h *WebDAVHandler) Overview(c *gin.Context) {
	user := CurrentUser(c)
	overview, err := h.webdav.Overview(c.Request.Context(), user.ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, overview)
}

type webdavToggleRequest struct {
	Enabled *bool `json:"enabled"`
}

// SetEnabled PUT /api/v1/users/me/webdav：开启 / 关闭 WebDAV 服务。
func (h *WebDAVHandler) SetEnabled(c *gin.Context) {
	var req webdavToggleRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.Enabled == nil {
		response.Fail(c, errs.WithMessage(errs.ErrInvalidParams, "缺少 enabled 参数"))
		return
	}
	user := CurrentUser(c)
	overview, err := h.webdav.SetEnabled(c.Request.Context(), user.ID, requestMeta(c), *req.Enabled)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, overview)
}

type webdavDeviceRequest struct {
	Name string `json:"name"`
}

// CreateDevice POST /api/v1/users/me/webdav/devices：新建设备凭据，密码明文仅本次返回。
func (h *WebDAVHandler) CreateDevice(c *gin.Context) {
	var req webdavDeviceRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	result, err := h.webdav.CreateDevice(c.Request.Context(), user.ID, requestMeta(c), req.Name)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

// RenameDevice PATCH /api/v1/users/me/webdav/devices/:id：重命名设备。
func (h *WebDAVHandler) RenameDevice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req webdavDeviceRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	device, err := h.webdav.RenameDevice(c.Request.Context(), user.ID, id, requestMeta(c), req.Name)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, device)
}

// RevokeDevice DELETE /api/v1/users/me/webdav/devices/:id：吊销设备凭据（立即失效）。
func (h *WebDAVHandler) RevokeDevice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	user := CurrentUser(c)
	if err := h.webdav.RevokeDevice(c.Request.Context(), user.ID, id, requestMeta(c)); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"revoked": true})
}
