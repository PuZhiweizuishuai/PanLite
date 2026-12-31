package handler

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// StorageHandler 处理存储策略管理接口（docs/04 §3.11）：
// 管理员维护全局策略（local / s3 / openlist），用户维护自己的 S3 / OpenList 个人存储。
type StorageHandler struct {
	storages *service.StorageService
}

// NewStorageHandler 创建存储策略处理器。
func NewStorageHandler(s *service.StorageService) *StorageHandler {
	return &StorageHandler{storages: s}
}

type storagePolicyRequest struct {
	Name         string         `json:"name"`
	Driver       string         `json:"driver"`
	Config       map[string]any `json:"config"`
	RootPath     string         `json:"root_path"`
	TransferMode string         `json:"transfer_mode"`
	MaxFileSize  int64          `json:"max_file_size"`
	ChunkSize    int64          `json:"chunk_size"`
	Status       string         `json:"status"`
	IsDefault    bool           `json:"is_default"`
	Priority     *int           `json:"priority"`
}

func (r storagePolicyRequest) toInput() service.StoragePolicyInput {
	return service.StoragePolicyInput{
		Name: r.Name, Driver: r.Driver, Config: r.Config, RootPath: r.RootPath,
		TransferMode: r.TransferMode, MaxFileSize: r.MaxFileSize, ChunkSize: r.ChunkSize,
		Status: r.Status, IsDefault: r.IsDefault, Priority: r.Priority,
	}
}

// ---------- 管理员全局存储 ----------

// AdminList GET /admin/storages
func (h *StorageHandler) AdminList(c *gin.Context) {
	items, err := h.storages.ListGlobal(c.Request.Context())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// AdminCreate POST /admin/storages
func (h *StorageHandler) AdminCreate(c *gin.Context) {
	var req storagePolicyRequest
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.storages.CreateGlobal(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, req.toInput())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// AdminUpdate PUT /admin/storages/:id
func (h *StorageHandler) AdminUpdate(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req storagePolicyRequest
	if !bindJSON(c, &req) {
		return
	}
	dto, err := h.storages.UpdateGlobal(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, id, req.toInput())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// AdminDelete DELETE /admin/storages/:id
func (h *StorageHandler) AdminDelete(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.storages.DeleteGlobal(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

// AdminTest POST /admin/storages/:id/test
func (h *StorageHandler) AdminTest(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.storages.TestGlobal(c.Request.Context(), id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true, "message": "连接成功"})
}

// AdminSetDefault POST /admin/storages/:id/default
func (h *StorageHandler) AdminSetDefault(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	dto, err := h.storages.SetGlobalDefault(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// ---------- 用户个人存储 ----------

// UserList GET /storages（仅本人个人存储 + 系统分配可用空间汇总，不暴露管理员全局存储池）
func (h *StorageHandler) UserList(c *gin.Context) {
	result, err := h.storages.ListForUser(c.Request.Context(), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

// UserCreate POST /storages（仅 s3 / openlist）
func (h *StorageHandler) UserCreate(c *gin.Context) {
	var req storagePolicyRequest
	if !bindJSON(c, &req) {
		return
	}
	req.IsDefault = false
	dto, err := h.storages.CreatePersonal(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, req.toInput())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// UserUpdate PUT /storages/:id
func (h *StorageHandler) UserUpdate(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req storagePolicyRequest
	if !bindJSON(c, &req) {
		return
	}
	req.IsDefault = false
	dto, err := h.storages.UpdatePersonal(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, id, req.toInput())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// UserDelete DELETE /storages/:id
func (h *StorageHandler) UserDelete(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.storages.DeletePersonal(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

// UserTest POST /storages/:id/test
func (h *StorageHandler) UserTest(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.storages.TestPersonal(c.Request.Context(), CurrentUser(c).ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true, "message": "连接成功"})
}

// UserSetDefault POST /storages/default {policy_id}（policy_id=0 表示使用系统分配空间）
func (h *StorageHandler) UserSetDefault(c *gin.Context) {
	var req struct {
		PolicyID *uint64 `json:"policy_id"`
	}
	if !bindJSON(c, &req) {
		return
	}
	policyID := uint64(0)
	if req.PolicyID != nil {
		policyID = *req.PolicyID
	}
	dto, err := h.storages.SetUserDefault(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, policyID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// ---------- 用户挂载空间（个人 S3 / OpenList 远端内容直览与独立上传） ----------

// UserMountFiles GET /storages/:id/files?path=&keyword=&sort=&order=&page=&page_size=
// 直接列出挂载存储远端目录内容，不写入 files 表、不进入「全部文件」。
func (h *StorageHandler) UserMountFiles(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.storages.ListMountFiles(
		c.Request.Context(), CurrentUser(c).ID, id,
		c.Query("path"), c.Query("keyword"), c.Query("sort"), c.Query("order"),
		parseQueryInt(c, "page", 1), parseQueryInt(c, "page_size", 100),
	)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UserMountUpload POST /storages/:id/files?path= （multipart 字段 file）
// 上传文件到挂载空间当前目录：保持原文件名与路径，不覆盖同名文件，不写入 files 表。
func (h *StorageHandler) UserMountUpload(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	fh, err := c.FormFile("file")
	if err != nil || fh == nil {
		response.Fail(c, errors2.New(errors2.CodeInvalidParams, http.StatusBadRequest, "请选择要上传的文件（表单字段 file）"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		response.Fail(c, errors2.New(errors2.CodeInvalidParams, http.StatusBadRequest, "无法读取上传文件"))
		return
	}
	defer func() { _ = f.Close() }()
	res, err := h.storages.UploadMountFile(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"), fh.Filename, f, fh.Size)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UserMountPreviewURL GET /storages/:id/preview-url?path=
func (h *StorageHandler) UserMountPreviewURL(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.storages.MountPreviewURL(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UserMountContent GET /storages/:id/content?path= 读取文本 / 代码 / Markdown 原文
func (h *StorageHandler) UserMountContent(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.storages.GetMountContent(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UserMountSaveContent PUT /storages/:id/content?path= 在线编辑保存挂载空间文本 / 代码 / Markdown 文件
func (h *StorageHandler) UserMountSaveContent(c *gin.Context) {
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
	res, err := h.storages.SaveMountContent(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"), *req.Content, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UserMountDownload GET /storages/:id/download?path= 代理下载挂载空间文件（强制 attachment）
func (h *StorageHandler) UserMountDownload(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.storages.OpenMountFile(c.Request.Context(), CurrentUser(c).ID, id, c.Query("path"), false)
	if err != nil {
		response.Fail(c, err)
		return
	}
	defer func() { _ = res.Reader.Close() }()
	c.Header("Content-Type", "application/octet-stream")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", contentDispositionAttachment(res.Name))
	if res.Size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(res.Size, 10))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, res.Reader)
}

// UserMountImport POST /storages/:id/import
// 将挂载空间中的远端文件 / 文件夹下载到「全部文件」VFS 保存（支持 WebDAV / S3 / OpenList 挂载）。
// 文件夹会递归导入并保留目录结构；单个文件失败不中断整个文件夹，结果返回成功 / 跳过 / 失败计数与原因摘要。
// body: { path: "远程文件或文件夹相对路径（必填）", parent_id?: 0, conflict?: "rename|overwrite|skip" }
func (h *StorageHandler) UserMountImport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Path     string `json:"path"`
		ParentID uint64 `json:"parent_id"`
		Conflict string `json:"conflict"`
	}
	if !bindJSON(c, &req) {
		return
	}
	res, err := h.storages.ImportMountPath(c.Request.Context(), CurrentUser(c).ID, id, req.Path, req.ParentID, req.Conflict, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// UserMountExport POST /storages/:id/export
// 将「全部文件」中的文件上传到挂载空间指定目录（保持原文件名，不覆盖同名文件）。
// body: { file_id: 123, path?: "目标目录相对路径（空串=挂载根目录）" }
func (h *StorageHandler) UserMountExport(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		FileID uint64 `json:"file_id"`
		Path   string `json:"path"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.FileID == 0 {
		response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "缺少 file_id"))
		return
	}
	res, err := h.storages.ExportFileToMount(c.Request.Context(), CurrentUser(c).ID, id, req.FileID, req.Path, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// RawMountPreview GET /mount-preview/:id?path=&uid=&exp=&sig=
// 浏览器原生签名内联预览（图片 / 音视频 / PDF；<img>/<video>/<iframe> 无法携带 Bearer）。
func (h *StorageHandler) RawMountPreview(c *gin.Context) {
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
	rawPath := c.Query("path")
	if !h.storages.VerifyMountPreviewSignature(uid, id, rawPath, exp, sig) {
		response.Fail(c, errors2.WithMessage(errors2.ErrUnauthorized, "预览链接无效或已过期"))
		return
	}
	res, err := h.storages.OpenMountFile(c.Request.Context(), uid, id, rawPath, true)
	if err != nil {
		response.Fail(c, err)
		return
	}
	defer func() { _ = res.Reader.Close() }()
	c.Header("Content-Type", previewContentType(res.MimeType, res.Name, res.Kind))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("Content-Disposition", contentDispositionInline(res.Name))
	c.Header("Referrer-Policy", "no-referrer")
	// 内联预览（尤其 PDF）由同源页面 <iframe> 承载，覆盖全局 X-Frame-Options: DENY，仅放行同源嵌入
	c.Header("X-Frame-Options", "SAMEORIGIN")
	if res.Size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(res.Size, 10))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, res.Reader)
}
