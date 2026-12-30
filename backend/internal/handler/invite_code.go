package handler

import (
	"strings"

	"github.com/gin-gonic/gin"

	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// InviteCodeHandler 管理后台 · 邀请码管理（需 setting:manage 权限）。
type InviteCodeHandler struct {
	svc *service.InviteCodeService
}

// NewInviteCodeHandler 创建邀请码处理器。
func NewInviteCodeHandler(svc *service.InviteCodeService) *InviteCodeHandler {
	return &InviteCodeHandler{svc: svc}
}

// List GET /api/v1/admin/invite-codes：分页查询邀请码（status=unused|used 过滤）。
func (h *InviteCodeHandler) List(c *gin.Context) {
	result, err := h.svc.List(c.Request.Context(), service.ListInviteCodesQuery{
		Page:     parseQueryInt(c, "page", 1),
		PageSize: parseQueryInt(c, "page_size", 20),
		Status:   strings.TrimSpace(c.Query("status")),
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

type generateInviteCodesRequest struct {
	Count int    `json:"count"`
	Note  string `json:"note"`
}

// Generate POST /api/v1/admin/invite-codes：按 UUID 生成邀请码（默认 1 个，单次最多 20 个）。
func (h *InviteCodeHandler) Generate(c *gin.Context) {
	var req generateInviteCodesRequest
	if !bindJSON(c, &req) {
		return
	}
	actor := CurrentUser(c)
	actorID := uint64(0)
	if actor != nil {
		actorID = actor.ID
	}
	items, err := h.svc.Generate(c.Request.Context(), requestMeta(c), actorID, service.GenerateInviteCodesInput{
		Count: req.Count,
		Note:  req.Note,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// Delete DELETE /api/v1/admin/invite-codes/:id：删除未使用的邀请码（已使用记录保留）。
func (h *InviteCodeHandler) Delete(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	actor := CurrentUser(c)
	actorID := uint64(0)
	if actor != nil {
		actorID = actor.ID
	}
	if err := h.svc.Delete(c.Request.Context(), requestMeta(c), actorID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}
