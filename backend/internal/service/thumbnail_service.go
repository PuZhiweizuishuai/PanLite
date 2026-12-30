package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/pkg/thumb"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

const (
	// thumbnailURLTTL 缩略图签名链接有效期（与预览链接一致，短时效防扩散）。
	thumbnailURLTTL = 10 * time.Minute
	// thumbnailMaxBytes 缩略图文件体积上限（50KB）。
	thumbnailMaxBytes = thumb.MaxBytes
	// thumbnailMaxDimension 缩略图最大边尺寸（像素）。
	thumbnailMaxDimension = thumb.DefaultMaxDimension
	// maxThumbnailBatch 批量获取缩略图地址的单次上限。
	maxThumbnailBatch = 200
)

// 缩略图类别（为后续视频封面扩展预留：图片 -> image，视频 -> video）。
const (
	ThumbnailKindImage = "image"
	ThumbnailKindVideo = "video"
)

// ThumbnailURLItem 是批量缩略图地址响应中的单个条目。
type ThumbnailURLItem struct {
	FileID    uint64 `json:"file_id"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expires_at"`
}

// ThumbnailURLResult 是 GET /files/thumbnails 的响应。
type ThumbnailURLResult struct {
	Items []ThumbnailURLItem `json:"items"`
}

// ThumbnailKindFor 返回文件可使用的缩略图类别：图片为 image，视频为 video（后续封面复用同一套
// thumbnail_key / 签名缩略图接口），其余返回空串。
func ThumbnailKindFor(name, mimeType string) string {
	switch PreviewKindFor(name, mimeType) {
	case PreviewKindImage:
		return ThumbnailKindImage
	case PreviewKindVideo:
		return ThumbnailKindVideo
	default:
		return ""
	}
}

// canGenerateThumbnail 判断当前后端是否已支持为该类文件自动生成缩略图。
// 目前仅图片；后续视频封面只需在此放开 video 并在 generateThumbnail 中实现抽帧。
func canGenerateThumbnail(name, mimeType string) bool {
	return ThumbnailKindFor(name, mimeType) == ThumbnailKindImage
}

// thumbnailsEnabled 读取缩略图开关（系统设置，默认关闭，热生效）。
func (s *FileService) thumbnailsEnabled(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	return s.settings.ThumbnailEnabled(ctx)
}

// ShouldScheduleThumbnail 返回本次上传是否需要异步生成缩略图（开关开启 + 类型支持）。
func (s *FileService) ShouldScheduleThumbnail(ctx context.Context, name, mimeType string) bool {
	if s == nil || !s.thumbnailsEnabled(ctx) {
		return false
	}
	return canGenerateThumbnail(name, mimeType)
}

// ScheduleThumbnail 将缩略图生成作为后台任务入队（不阻塞上传请求）。
// 入队失败时把文件缩略图状态置为 failed，不影响上传结果。
func (s *FileService) ScheduleThumbnail(ctx context.Context, fileID uint64) {
	if s == nil || fileID == 0 {
		return
	}
	if s.pool == nil {
		s.logger.Warn("任务池未初始化，跳过缩略图任务", "file_id", fileID)
		_ = s.store.Files.SetThumbnail(ctx, fileID, "", model.ThumbnailStatusFailed)
		return
	}
	if _, err := s.pool.Enqueue(ctx, model.TaskTypeThumbnail, map[string]any{"file_id": fileID}, 0); err != nil {
		s.logger.Warn("缩略图任务入队失败", "file_id", fileID, "error", err)
		_ = s.store.Files.SetThumbnail(ctx, fileID, "", model.ThumbnailStatusFailed)
	}
}

// thumbnailTaskPayload 是 thumbnail 任务的 payload。
type thumbnailTaskPayload struct {
	FileID uint64 `json:"file_id"`
}

// handleThumbnailTask 是 thumbnail 后台任务：异步读取对象内容 → 生成缩略图 → 写入同目录 → 更新文件记录。
// 幂等：对象缩略图已存在且合法时直接复用；文件已删除 / 开关关闭 / 类型不支持时跳过。
func (s *FileService) handleThumbnailTask(ctx context.Context, payload json.RawMessage) (any, error) {
	var p thumbnailTaskPayload
	if err := json.Unmarshal(payload, &p); err != nil || p.FileID == 0 {
		return nil, fmt.Errorf("缩略图任务 payload 无效: %s", string(payload))
	}
	f, err := s.store.Files.FindByID(ctx, p.FileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return map[string]any{"file_id": p.FileID, "skipped": "file_not_found"}, nil
		}
		return nil, err
	}
	if f.Kind != model.FileKindFile || f.ObjectKey == "" {
		return map[string]any{"file_id": f.ID, "skipped": "no_object"}, nil
	}
	if f.ThumbnailKey != "" {
		_ = s.store.Files.SetThumbnail(ctx, f.ID, f.ThumbnailKey, model.ThumbnailStatusReady)
		return map[string]any{"file_id": f.ID, "thumbnail_key": f.ThumbnailKey, "reused": true}, nil
	}
	if !s.thumbnailsEnabled(ctx) {
		_ = s.store.Files.SetThumbnail(ctx, f.ID, "", model.ThumbnailStatusNone)
		return map[string]any{"file_id": f.ID, "skipped": "disabled"}, nil
	}
	if !canGenerateThumbnail(f.Name, f.MimeType) {
		_ = s.store.Files.SetThumbnail(ctx, f.ID, "", model.ThumbnailStatusFailed)
		return map[string]any{"file_id": f.ID, "skipped": "unsupported"}, nil
	}
	driver, _, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		_ = s.store.Files.SetThumbnail(ctx, f.ID, "", model.ThumbnailStatusFailed)
		return nil, err
	}
	thumbKey, genErr := s.generateThumbnail(ctx, driver, f.ObjectKey)
	if genErr != nil {
		_ = s.store.Files.SetThumbnail(ctx, f.ID, "", model.ThumbnailStatusFailed)
		s.logger.Warn("异步生成缩略图失败", "file_id", f.ID, "name", f.Name, "object_key", f.ObjectKey, "error", genErr)
		// 解码失败 / 超限等永久性错误不再重试；存储抖动等其它错误交由任务池退避重试
		if errors.Is(genErr, thumb.ErrUnsupported) || errors.Is(genErr, thumb.ErrInputTooLarge) ||
			errors.Is(genErr, thumb.ErrDimensionsTooLarge) || errors.Is(genErr, thumb.ErrTooLarge) {
			return map[string]any{"file_id": f.ID, "skipped": genErr.Error()}, nil
		}
		return nil, genErr
	}
	if err := s.store.Files.SetThumbnail(ctx, f.ID, thumbKey, model.ThumbnailStatusReady); err != nil {
		return nil, err
	}
	return map[string]any{"file_id": f.ID, "thumbnail_key": thumbKey}, nil
}

// generateThumbnail 从存储对象生成缩略图并写到对象同目录（{stem}.thumb.jpg）。
// 若同目录缩略图对象已存在且不超过上限，直接复用（同内容去重上传 / 重试幂等）。
func (s *FileService) generateThumbnail(ctx context.Context, driver storage.Driver, objectKey string) (string, error) {
	thumbKey := storage.ThumbnailKey(objectKey)
	if thumbKey == "" {
		return "", fmt.Errorf("无法推导缩略图对象键")
	}
	if info, err := driver.Stat(ctx, thumbKey); err == nil && info.Size > 0 && info.Size <= thumbnailMaxBytes {
		return thumbKey, nil
	}
	rc, err := driver.Get(ctx, objectKey)
	if err != nil {
		return "", err
	}
	data, genErr := thumb.Generate(rc, thumbnailMaxDimension, thumbnailMaxBytes)
	_ = rc.Close()
	if genErr != nil {
		return "", genErr
	}
	if err := driver.Put(ctx, thumbKey, bytes.NewReader(data), int64(len(data))); err != nil {
		return "", err
	}
	return thumbKey, nil
}

// ThumbnailRefreshResult 是管理后台「刷新缺失缩略图」的结果统计。
type ThumbnailRefreshResult struct {
	// Enqueued 本次新提交后台生成任务的文件数。
	Enqueued int `json:"enqueued"`
	// SkippedPending 无缩略图但已在生成队列中、本次跳过的文件数。
	SkippedPending int `json:"skipped_pending"`
	// Failed 标记状态或入队失败的文件数。
	Failed int `json:"failed"`
}

// RefreshMissingThumbnails 扫描系统内未删除、尚无缩略图的图片文件，批量提交后台缩略图生成任务。
// 仅当缩略图功能已开启时可用；已有 pending 任务的文件会跳过，失败 / 从未生成的文件会重新入队。
func (s *FileService) RefreshMissingThumbnails(ctx context.Context, meta RequestMeta, actorID uint64) (*ThumbnailRefreshResult, error) {
	if s == nil {
		return nil, errs.ErrInternal
	}
	if !s.thumbnailsEnabled(ctx) {
		return nil, validationError("请先开启并保存缩略图生成设置，再刷新存量缩略图")
	}
	if s.pool == nil {
		return nil, errs.Wrap(errs.CodeInternal, 500, "任务池未初始化，无法提交缩略图任务", nil)
	}

	s.thumbRefreshMu.Lock()
	defer s.thumbRefreshMu.Unlock()

	files, err := s.store.Files.ListThumbnailCandidates(ctx)
	if err != nil {
		return nil, err
	}
	result := &ThumbnailRefreshResult{}
	for i := range files {
		f := &files[i]
		if !canGenerateThumbnail(f.Name, f.MimeType) {
			continue
		}
		if f.ThumbnailStatus == model.ThumbnailStatusPending {
			result.SkippedPending++
			continue
		}
		// 先置为 pending 再入队，避免任务被 worker 立即执行完成后又被旧状态覆盖；
		// 入队失败时回退为 failed，便于管理员再次点击刷新重试。
		if err := s.store.Files.SetThumbnail(ctx, f.ID, "", model.ThumbnailStatusPending); err != nil {
			s.logger.Warn("标记缩略图待生成状态失败", "file_id", f.ID, "error", err)
			result.Failed++
			continue
		}
		if _, err := s.pool.Enqueue(ctx, model.TaskTypeThumbnail, map[string]any{"file_id": f.ID}, 0); err != nil {
			s.logger.Warn("补生成缩略图任务入队失败", "file_id", f.ID, "error", err)
			_ = s.store.Files.SetThumbnail(ctx, f.ID, "", model.ThumbnailStatusFailed)
			result.Failed++
			continue
		}
		result.Enqueued++
	}

	writeAudit(ctx, s.store, s.logger, meta, actorID, "setting.thumbnail_refresh", "setting", 0, result)
	return result, nil
}

// ThumbnailURLs 批量签发缩略图访问地址（仅返回存在缩略图的文件；未解锁的隐私节点自动跳过）。
func (s *FileService) ThumbnailURLs(ctx context.Context, userID uint64, ids []uint64) (*ThumbnailURLResult, error) {
	result := &ThumbnailURLResult{Items: []ThumbnailURLItem{}}
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		return result, nil
	}
	if len(ids) > maxThumbnailBatch {
		return nil, validationError(fmt.Sprintf("一次最多获取 %d 个缩略图地址", maxThumbnailBatch))
	}
	if s.signer == nil {
		return nil, errs.Wrap(errs.CodeInternal, 500, "缩略图签名器未初始化", fmt.Errorf("resource signer not configured"))
	}
	checker, err := s.privacyChecker(ctx, userID)
	if err != nil {
		return nil, err
	}
	files, err := s.store.Files.ListByIDsForUser(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	for i := range files {
		f := &files[i]
		if f.Kind != model.FileKindFile || f.ThumbnailKey == "" {
			continue
		}
		inPrivacy := false
		if checker != nil {
			if err := checker.EnsureNode(ctx, f.ID); err != nil {
				continue
			}
			inPrivacy, _, _ = checker.StateFor(ctx, f.ID)
		}
		exp, sig := s.signer.SignThumb(userID, f.ID, thumbnailURLTTL)
		u := fmt.Sprintf("/api/v1/thumbnail/%d?uid=%d&exp=%d&sig=%s", f.ID, userID, exp, url.QueryEscape(sig))
		if inPrivacy {
			if pt := PrivacyTokenFromContext(ctx); pt != "" {
				u += "&ptoken=" + url.QueryEscape(pt)
			}
		}
		result.Items = append(result.Items, ThumbnailURLItem{FileID: f.ID, URL: u, ExpiresAt: exp})
	}
	return result, nil
}

// VerifyThumbSignature 校验缩略图签名链接是否有效。
func (s *FileService) VerifyThumbSignature(userID, fileID uint64, exp int64, sig string) bool {
	if s.signer == nil {
		return false
	}
	return s.signer.VerifyThumb(userID, fileID, exp, sig)
}

// PrepareThumbnail 校验所有权并返回缩略图对象所在的存储驱动（供签名缩略图接口读取）。
func (s *FileService) PrepareThumbnail(ctx context.Context, userID, id uint64) (*DownloadInfo, error) {
	f, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if f.Kind != model.FileKindFile || f.ThumbnailKey == "" {
		return nil, errs.ErrFileNotFound
	}
	driver, policy, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, err
	}
	return &DownloadInfo{File: f, Driver: driver, Policy: policy}, nil
}
