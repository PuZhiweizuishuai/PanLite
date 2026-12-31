package handler

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"panlite/internal/offline"
	errors2 "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// OfflineHandler 处理离线下载接口（docs/04 §3.15 离线下载）：
// 功能状态查询、创建磁力 / HTTP / 种子任务；进度与取消 / 重试 / 移除复用 /transfers 传输列表接口。
type OfflineHandler struct {
	offline *service.OfflineService
}

// NewOfflineHandler 创建离线下载处理器。
func NewOfflineHandler(s *service.OfflineService) *OfflineHandler {
	return &OfflineHandler{offline: s}
}

// Availability GET /offline/availability
// 返回离线下载开关、下载器配置状态与支持的来源类型（前端据此决定入口与来源选项）。
func (h *OfflineHandler) Availability(c *gin.Context) {
	response.OK(c, h.offline.Availability(c.Request.Context()))
}

// Create POST /offline/tasks
// 创建离线下载任务：
//   - JSON：{ source_type: "magnet|http", source: "...", parent_id?: 0, conflict?: "rename|overwrite|skip" }
//   - multipart/form-data：source_type=torrent + torrent 文件字段 + parent_id + conflict
func (h *OfflineHandler) Create(c *gin.Context) {
	user := CurrentUser(c)
	ctx := c.Request.Context()
	var in service.EnqueueOfflineInput

	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.HasPrefix(contentType, "multipart/form-data") {
		// 种子文件上限 2 MiB，预留表单字段空间后限制总请求体 4 MiB
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, offline.MaxTorrentSize+2<<20)
		if err := c.Request.ParseMultipartForm(offline.MaxTorrentSize + 1<<20); err != nil {
			response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "上传内容过大或表单格式错误"))
			return
		}
		in.SourceType = c.PostForm("source_type")
		in.Source = c.PostForm("source")
		in.Conflict = c.PostForm("conflict")
		if rawParent := strings.TrimSpace(c.PostForm("parent_id")); rawParent != "" {
			parentID, err := strconv.ParseUint(rawParent, 10, 64)
			if err != nil {
				response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "parent_id 格式不正确"))
				return
			}
			in.ParentID = parentID
		}
		fileHeader, err := c.FormFile("torrent")
		if err != nil {
			fileHeader, err = c.FormFile("file")
		}
		if err != nil {
			response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "请选择 .torrent 种子文件"))
			return
		}
		if fileHeader.Size > offline.MaxTorrentSize {
			response.Fail(c, errors2.WithMessage(errors2.ErrOfflineSourceInvalid, "种子文件大小不能超过 2 MiB"))
			return
		}
		f, err := fileHeader.Open()
		if err != nil {
			response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "读取种子文件失败"))
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(f, offline.MaxTorrentSize+1))
		_ = f.Close()
		if readErr != nil {
			response.Fail(c, errors2.WithMessage(errors2.ErrInvalidParams, "读取种子文件失败"))
			return
		}
		if len(data) > offline.MaxTorrentSize {
			response.Fail(c, errors2.WithMessage(errors2.ErrOfflineSourceInvalid, "种子文件大小不能超过 2 MiB"))
			return
		}
		in.Torrent = data
		in.TorrentFilename = fileHeader.Filename
	} else {
		var req struct {
			SourceType string `json:"source_type"`
			Source     string `json:"source"`
			ParentID   uint64 `json:"parent_id"`
			Conflict   string `json:"conflict"`
		}
		if !bindJSON(c, &req) {
			return
		}
		in.SourceType = req.SourceType
		in.Source = req.Source
		in.ParentID = req.ParentID
		in.Conflict = req.Conflict
	}

	dto, err := h.offline.Enqueue(ctx, user.ID, requestMeta(c), in)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// TestDownloader POST /admin/settings/offline/test
// 使用当前已保存的下载器配置测试 aria2 RPC / qBittorrent WebUI 连通性。
func (h *OfflineHandler) TestDownloader(c *gin.Context) {
	res, err := h.offline.Test(c.Request.Context(), requestMeta(c), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}
