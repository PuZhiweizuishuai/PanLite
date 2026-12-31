package handler

import (
	"github.com/gin-gonic/gin"

	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// TransferHandler 处理跨服务器传输任务接口（docs/04 §3.14 传输列表）：
// 挂载空间导入 / 导出入队（立即返回任务记录，后台执行），以及传输列表查询 / 取消 / 重试 / 移除 / 清理。
type TransferHandler struct {
	transfers *service.TransferService
}

// NewTransferHandler 创建传输任务处理器。
func NewTransferHandler(s *service.TransferService) *TransferHandler {
	return &TransferHandler{transfers: s}
}

// EnqueueImport POST /storages/:id/import
// 将挂载空间中的远端文件 / 文件夹「保存到我的文件」：入队后台传输任务并立即返回，
// 用户在右上角「传输列表」查看进度，无需停留在页面等待。
// body: { path: "远程文件或文件夹相对路径（必填）", parent_id?: 0, conflict?: "rename|overwrite|skip" }
func (h *TransferHandler) EnqueueImport(c *gin.Context) {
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
	dto, err := h.transfers.EnqueueImport(c.Request.Context(), CurrentUser(c).ID, id, req.Path, req.ParentID, req.Conflict, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// EnqueueExport POST /storages/:id/export
// 将「全部文件」中的文件上传到挂载空间指定目录：入队后台传输任务并立即返回（保持原文件名，不覆盖同名文件）。
// body: { file_id: 123, path?: "目标目录相对路径（空串=挂载根目录）" }
func (h *TransferHandler) EnqueueExport(c *gin.Context) {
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
	dto, err := h.transfers.EnqueueExport(c.Request.Context(), CurrentUser(c).ID, id, req.FileID, req.Path, requestMeta(c))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// List GET /transfers?type=&limit=
// 当前用户的传输任务列表（最新在前）+ 各类型进行中数量（顶栏角标 / 分栏角标）。
func (h *TransferHandler) List(c *gin.Context) {
	res, err := h.transfers.List(c.Request.Context(), CurrentUser(c).ID, c.Query("type"), parseQueryInt(c, "limit", 100))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// Get GET /transfers/:id 查询单个传输任务（含进度与结果）。
func (h *TransferHandler) Get(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	dto, err := h.transfers.Get(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Cancel POST /transfers/:id/cancel 取消排队中 / 运行中的传输任务。
func (h *TransferHandler) Cancel(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.transfers.Cancel(c.Request.Context(), CurrentUser(c).ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"canceled": true})
}

// Retry POST /transfers/:id/retry 重试失败 / 已取消的传输任务。
func (h *TransferHandler) Retry(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	dto, err := h.transfers.Retry(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// Remove DELETE /transfers/:id 移除已结束的任务记录。
func (h *TransferHandler) Remove(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.transfers.Remove(c.Request.Context(), CurrentUser(c).ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

// ClearFinished DELETE /transfers?type= 清理当前用户全部已结束任务记录。
func (h *TransferHandler) ClearFinished(c *gin.Context) {
	n, err := h.transfers.ClearFinished(c.Request.Context(), CurrentUser(c).ID, c.Query("type"))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": n})
}
