package handler

import (
	"github.com/gin-gonic/gin"

	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// TagHandler 处理标签管理与文件标签绑定接口（docs/04 §3.5）。
type TagHandler struct {
	tags *service.TagService
}

// NewTagHandler 创建标签处理器。
func NewTagHandler(tags *service.TagService) *TagHandler {
	return &TagHandler{tags: tags}
}

// List GET /tags
func (h *TagHandler) List(c *gin.Context) {
	items, err := h.tags.List(c.Request.Context(), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// Create POST /tags {name, color?}
func (h *TagHandler) Create(c *gin.Context) {
	var req struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.tags.Create(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.TagInput{
		Name: &req.Name, Color: &req.Color,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Update PATCH /tags/:id {name?, color?}
func (h *TagHandler) Update(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.tags.Update(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), service.TagInput{
		Name: req.Name, Color: req.Color,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Delete DELETE /tags/:id
func (h *TagHandler) Delete(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.tags.Delete(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c)); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

// SetFileTags POST /files/:id/tags {tag_ids}
func (h *TagHandler) SetFileTags(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		TagIDs []uint64 `json:"tag_ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	items, err := h.tags.SetFileTags(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), req.TagIDs)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}
