package handler

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// NoteHandler 处理便签 CRUD、置顶、标签、回收站、附件与导出接口（docs/04 §3.8）。
type NoteHandler struct {
	notes *service.NoteService
}

// NewNoteHandler 创建便签处理器。
func NewNoteHandler(notes *service.NoteService) *NoteHandler {
	return &NoteHandler{notes: notes}
}

func parseOptionalBoolQuery(c *gin.Context, name string) *bool {
	raw := strings.ToLower(strings.TrimSpace(c.Query(name)))
	if raw == "" {
		return nil
	}
	var v bool
	switch raw {
	case "1", "true", "yes":
		v = true
	case "0", "false", "no":
		v = false
	default:
		return nil
	}
	return &v
}

// List GET /notes?keyword=&tag_id=&pinned=&page=&page_size=
func (h *NoteHandler) List(c *gin.Context) {
	res, err := h.notes.List(c.Request.Context(), CurrentUser(c).ID,
		c.Query("keyword"), parseQueryUint(c, "tag_id"), parseOptionalBoolQuery(c, "pinned"),
		parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 50))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Create POST /notes {title, content, color, pinned, tag_ids}
func (h *NoteHandler) Create(c *gin.Context) {
	var req struct {
		Title   string   `json:"title"`
		Content string   `json:"content"`
		Color   string   `json:"color"`
		Pinned  bool     `json:"pinned"`
		TagIDs  []uint64 `json:"tag_ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.notes.Create(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), service.CreateNoteInput{
		Title: req.Title, Content: req.Content, Color: req.Color, Pinned: req.Pinned, TagIDs: req.TagIDs,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Get GET /notes/:id
func (h *NoteHandler) Get(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	dto, err := h.notes.Get(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Update PUT /notes/:id {title?, content?, color?, pinned?, tag_ids?}
func (h *NoteHandler) Update(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Title   *string   `json:"title"`
		Content *string   `json:"content"`
		Color   *string   `json:"color"`
		Pinned  *bool     `json:"pinned"`
		TagIDs  *[]uint64 `json:"tag_ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.notes.Update(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), service.UpdateNoteInput{
		Title: req.Title, Content: req.Content, Color: req.Color, Pinned: req.Pinned, TagIDs: req.TagIDs,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Delete DELETE /notes/:id
func (h *NoteHandler) Delete(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	n, err := h.notes.SoftDelete(c.Request.Context(), CurrentUser(c).ID, []uint64{id}, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": n})
}

// BatchDelete DELETE /notes {ids}
func (h *NoteHandler) BatchDelete(c *gin.Context) {
	var req struct {
		IDs []uint64 `json:"ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	n, err := h.notes.SoftDelete(c.Request.Context(), CurrentUser(c).ID, req.IDs, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": n})
}

// Pin POST /notes/:id/pin {pinned?}
func (h *NoteHandler) Pin(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Pinned *bool `json:"pinned"`
	}
	// 允许空请求体（表示切换置顶）
	if c.Request.ContentLength > 0 {
		if !bindJSON(c, &req) {
			return
		}
	}
	dto, err := h.notes.SetPinned(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), req.Pinned)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// SetTags POST /notes/:id/tags {tag_ids}
func (h *NoteHandler) SetTags(c *gin.Context) {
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
	items, err := h.notes.SetTags(c.Request.Context(), CurrentUser(c).ID, id, requestMeta(c), req.TagIDs)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// Trash GET /notes/trash
func (h *NoteHandler) Trash(c *gin.Context) {
	res, err := h.notes.ListTrash(c.Request.Context(), CurrentUser(c).ID,
		parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 50))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Restore POST /notes/trash/restore {ids}
func (h *NoteHandler) Restore(c *gin.Context) {
	var req struct {
		IDs []uint64 `json:"ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	n, err := h.notes.Restore(c.Request.Context(), CurrentUser(c).ID, req.IDs, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"restored": n})
}

// Purge DELETE /notes/trash {ids?}（ids 为空时清空回收站）
func (h *NoteHandler) Purge(c *gin.Context) {
	var req struct {
		IDs []uint64 `json:"ids"`
	}
	_ = c.ShouldBindJSON(&req)
	n, err := h.notes.Purge(c.Request.Context(), CurrentUser(c).ID, req.IDs, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"purged": n})
}

// Export POST /notes/:id/export {format: md|html|pdf}
func (h *NoteHandler) Export(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Format string `json:"format"`
	}
	if c.Request.ContentLength > 0 {
		if !bindJSON(c, &req) {
			return
		}
	}
	res, err := h.notes.Export(c.Request.Context(), CurrentUser(c).ID, id, req.Format)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UploadAttachment POST /notes/attachments （multipart 字段 file）
func (h *NoteHandler) UploadAttachment(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		fh, err = c.FormFile("files[]")
	}
	if err != nil {
		fh, err = c.FormFile("upload")
	}
	if err != nil || fh == nil {
		response.Fail(c, errors2.New(errors2.CodeInvalidParams, 400, "请选择要上传的附件（表单字段 file）"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		response.Fail(c, errors2.New(errors2.CodeInvalidParams, 400, "无法读取上传附件"))
		return
	}
	defer func() { _ = f.Close() }()
	dto, err := h.notes.SaveAttachment(c.Request.Context(), CurrentUser(c).ID, requestMeta(c), fh.Filename, fh.Size, f)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// RawAttachment GET /notes/attachments/:id?uid=&sig= （稳定签名访问；图片等安全类型内联，其余强制下载）
func (h *NoteHandler) RawAttachment(c *gin.Context) {
	fileID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid := parseQueryUint(c, "uid")
	sig := strings.TrimSpace(c.Query("sig"))
	if uid == 0 || !h.notes.VerifyAttachmentSignature(uid, fileID, sig) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnauthorized, "附件链接无效"))
		return
	}
	info, kind, err := h.notes.PrepareAttachment(c.Request.Context(), uid, fileID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	inline := service.IsRawInlineKind(kind)
	serveDownloadInfo(c, info, inline, kind, "private, max-age=300")
}

// parseUintCSVQuery 解析逗号分隔的 uint64 列表查询参数；格式非法时直接写入错误响应。
func parseUintCSVQuery(c *gin.Context, name string) ([]uint64, bool) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return nil, true
	}
	parts := strings.Split(raw, ",")
	out := make([]uint64, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := strconv.ParseUint(part, 10, 64)
		if err != nil || v == 0 {
			response.Fail(c, errors2.New(errors2.CodeInvalidParams, 400, "无效的 "+name+" 参数"))
			return nil, false
		}
		out = append(out, v)
	}
	return out, true
}

// ListFileRefs GET /notes/file-refs?ids=1,2,3 （返回便签已引用网盘文件的元数据；失效/隐私引用静默跳过）
func (h *NoteHandler) ListFileRefs(c *gin.Context) {
	ids, ok := parseUintCSVQuery(c, "ids")
	if !ok {
		return
	}
	items, err := h.notes.ListFileRefs(c.Request.Context(), CurrentUser(c).ID, ids)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// InsertFileRefs POST /notes/file-refs {file_ids:[...]} （为选中的网盘文件生成插入便签的 Markdown 片段）
func (h *NoteHandler) InsertFileRefs(c *gin.Context) {
	var req struct {
		FileIDs []uint64 `json:"file_ids"`
	}
	if !bindJSON(c, &req) {
		return
	}
	items, err := h.notes.InsertFileRefs(c.Request.Context(), CurrentUser(c).ID, req.FileIDs)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// RawNoteFile GET /notes/files/:id?uid=&sig= （便签内引用网盘文件的稳定签名访问；按预览类型内联或强制下载）
func (h *NoteHandler) RawNoteFile(c *gin.Context) {
	fileID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid := parseQueryUint(c, "uid")
	sig := strings.TrimSpace(c.Query("sig"))
	if uid == 0 || !h.notes.VerifyNoteFileSignature(uid, fileID, sig) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnauthorized, "文件链接无效"))
		return
	}
	info, kind, err := h.notes.PrepareNoteFile(c.Request.Context(), uid, fileID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	inline := service.IsRawInlineKind(kind)
	serveDownloadInfo(c, info, inline, kind, "private, max-age=300")
}
