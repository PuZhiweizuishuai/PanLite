package handler

import (
	"strings"

	"github.com/gin-gonic/gin"

	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// AdminHandler 提供管理后台的用户与角色基础接口（docs/04 §3.10）。
type AdminHandler struct {
	admin    *service.AdminService
	settings *service.SettingService // 系统设置
	files    *service.FileService    // 缩略图补生成（刷新缺失缩略图）
}

// NewAdminHandler 创建管理后台处理器。
func NewAdminHandler(admin *service.AdminService, settings *service.SettingService, files *service.FileService) *AdminHandler {
	return &AdminHandler{admin: admin, settings: settings, files: files}
}

// ---------- 用户管理 ----------

// ListUsers GET /api/v1/admin/users
func (h *AdminHandler) ListUsers(c *gin.Context) {
	result, err := h.admin.ListUsers(c.Request.Context(), service.ListUsersQuery{
		Page:     parseQueryInt(c, "page", 1),
		PageSize: parseQueryInt(c, "page_size", 20),
		Keyword:  strings.TrimSpace(c.Query("keyword")),
		Status:   strings.TrimSpace(c.Query("status")),
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

// GetUser GET /api/v1/admin/users/:id
func (h *AdminHandler) GetUser(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	dto, err := h.admin.GetUser(c.Request.Context(), id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

type createUserRequest struct {
	Username           string   `json:"username" binding:"required"`
	Email              string   `json:"email"`
	Password           string   `json:"password"`
	Nickname           string   `json:"nickname"`
	Bio                string   `json:"bio"`
	Roles              []string `json:"roles"`
	Status             string   `json:"status"`
	MustChangePassword bool     `json:"must_change_password"`
	QuotaBytes         *int64   `json:"quota_bytes"`
}

// CreateUser POST /api/v1/admin/users
func (h *AdminHandler) CreateUser(c *gin.Context) {
	var req createUserRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	result, err := h.admin.CreateUser(c.Request.Context(), requestMeta(c), actor.ID, service.CreateUserInput{
		Username:           req.Username,
		Email:              req.Email,
		Password:           req.Password,
		Nickname:           req.Nickname,
		Bio:                req.Bio,
		Roles:              req.Roles,
		Status:             req.Status,
		MustChangePassword: req.MustChangePassword,
		QuotaBytes:         req.QuotaBytes,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

type updateUserRequest struct {
	Nickname *string `json:"nickname"`
	Email    *string `json:"email"`
	Bio      *string `json:"bio"`
}

// UpdateUser PUT /api/v1/admin/users/:id
func (h *AdminHandler) UpdateUser(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req updateUserRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	dto, err := h.admin.UpdateUser(c.Request.Context(), requestMeta(c), actor.ID, id, service.UpdateUserInput{
		Nickname: req.Nickname, Email: req.Email, Bio: req.Bio,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

type setStatusRequest struct {
	Status string `json:"status" binding:"required"`
}

// SetUserStatus PUT /api/v1/admin/users/:id/status
func (h *AdminHandler) SetUserStatus(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req setStatusRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	dto, err := h.admin.SetUserStatus(c.Request.Context(), requestMeta(c), actor.ID, id, req.Status)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

type setRolesRequest struct {
	Roles []string `json:"roles"`
}

// SetUserRoles PUT /api/v1/admin/users/:id/roles
func (h *AdminHandler) SetUserRoles(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req setRolesRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	dto, err := h.admin.SetUserRoles(c.Request.Context(), requestMeta(c), actor.ID, id, req.Roles)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// ResetUserPassword POST /api/v1/admin/users/:id/reset-password
func (h *AdminHandler) ResetUserPassword(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	actor := CurrentUser(c)
	result, err := h.admin.ResetUserPassword(c.Request.Context(), requestMeta(c), actor.ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

type setQuotaRequest struct {
	PolicyID   uint64 `json:"policy_id"`
	QuotaBytes int64  `json:"quota_bytes"`
}

// SetUserQuota PUT /api/v1/admin/users/:id/quota
func (h *AdminHandler) SetUserQuota(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req setQuotaRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	summary, err := h.admin.SetUserQuota(c.Request.Context(), requestMeta(c), actor.ID, id, req.PolicyID, req.QuotaBytes)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, summary)
}

// DeleteUser DELETE /api/v1/admin/users/:id
func (h *AdminHandler) DeleteUser(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	actor := CurrentUser(c)
	if err := h.admin.DeleteUser(c.Request.Context(), requestMeta(c), actor.ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

// ---------- 角色管理 ----------

// ListRoles GET /api/v1/admin/roles
func (h *AdminHandler) ListRoles(c *gin.Context) {
	roles, err := h.admin.ListRoles(c.Request.Context())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": roles})
}

type createRoleRequest struct {
	Name        string   `json:"name" binding:"required"`
	DisplayName string   `json:"display_name" binding:"required"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

// CreateRole POST /api/v1/admin/roles
func (h *AdminHandler) CreateRole(c *gin.Context) {
	var req createRoleRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	dto, err := h.admin.CreateRole(c.Request.Context(), requestMeta(c), actor.ID, service.CreateRoleInput{
		Name: req.Name, DisplayName: req.DisplayName, Description: req.Description, Permissions: req.Permissions,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

type updateRoleRequest struct {
	Name        *string `json:"name"`
	DisplayName *string `json:"display_name"`
	Description *string `json:"description"`
}

// UpdateRole PUT /api/v1/admin/roles/:id
func (h *AdminHandler) UpdateRole(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req updateRoleRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	dto, err := h.admin.UpdateRole(c.Request.Context(), requestMeta(c), actor.ID, id, service.UpdateRoleInput{
		Name: req.Name, DisplayName: req.DisplayName, Description: req.Description,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// DeleteRole DELETE /api/v1/admin/roles/:id
func (h *AdminHandler) DeleteRole(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	actor := CurrentUser(c)
	if err := h.admin.DeleteRole(c.Request.Context(), requestMeta(c), actor.ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

type setRolePermissionsRequest struct {
	Permissions []string `json:"permissions"`
}

// SetRolePermissions PUT /api/v1/admin/roles/:id/permissions
func (h *AdminHandler) SetRolePermissions(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req setRolePermissionsRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	dto, err := h.admin.SetRolePermissions(c.Request.Context(), requestMeta(c), actor.ID, id, req.Permissions)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// ListPermissions GET /api/v1/admin/permissions
func (h *AdminHandler) ListPermissions(c *gin.Context) {
	response.OK(c, gin.H{"items": h.admin.ListPermissions()})
}
