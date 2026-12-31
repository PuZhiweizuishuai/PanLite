package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// TransferRepository 跨服务器传输任务（transfer_tasks 表）数据访问。
type TransferRepository struct {
	db *gorm.DB
}

// Create 新增传输任务。
func (r *TransferRepository) Create(ctx context.Context, t *model.TransferTask) error {
	return r.db.WithContext(ctx).Create(t).Error
}

// FindByID 按主键查询传输任务。
func (r *TransferRepository) FindByID(ctx context.Context, id uint64) (*model.TransferTask, error) {
	var t model.TransferTask
	if err := r.db.WithContext(ctx).First(&t, id).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// ListByUser 查询用户的传输任务（按 id 倒序，最新在前）；typ 为空时不过滤类型。
func (r *TransferRepository) ListByUser(ctx context.Context, userID uint64, typ string, limit int) ([]model.TransferTask, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	q := r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("user_id = ?", userID)
	if typ != "" {
		q = q.Where("type = ?", typ)
	}
	var items []model.TransferTask
	err := q.Order("id DESC").Limit(limit).Find(&items).Error
	return items, err
}

// CountActiveByUser 统计用户进行中（pending / running）的传输任务数，按类型分组。
func (r *TransferRepository) CountActiveByUser(ctx context.Context, userID uint64) (map[string]int64, error) {
	type row struct {
		Type  string
		Count int64
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Select("type, COUNT(*) AS count").
		Where("user_id = ? AND status IN ?", userID,
			[]string{model.TransferStatusPending, model.TransferStatusRunning}).
		Group("type").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := map[string]int64{model.TransferTypeImport: 0, model.TransferTypeExport: 0, model.TransferTypeOffline: 0}
	for _, r2 := range rows {
		out[r2.Type] = r2.Count
	}
	return out, nil
}

// ClaimNext 原子领取一个 pending 传输任务并置为 running；没有可执行任务时返回 (nil, nil)。
// 与 TaskRepository.ClaimNext 相同的并发策略：SQLite 走「先查候选 + 条件更新」单语句自动提交路径，
// MySQL / PostgreSQL 使用 FOR UPDATE SKIP LOCKED。
func (r *TransferRepository) ClaimNext(ctx context.Context, now time.Time) (*model.TransferTask, error) {
	if r.db.Dialector.Name() == "sqlite" {
		return r.claimSQLite(ctx, now)
	}
	return r.claimLocking(ctx, now)
}

// transferWorkerTypes 是由 TransferService worker 执行的传输类型（离线下载由 OfflineService 调度）。
var transferWorkerTypes = []string{model.TransferTypeImport, model.TransferTypeExport}

func (r *TransferRepository) claimSQLite(ctx context.Context, now time.Time) (*model.TransferTask, error) {
	var candidate model.TransferTask
	err := r.db.WithContext(ctx).
		Where("status = ? AND type IN ?", model.TransferStatusPending, transferWorkerTypes).
		Order("id ASC").Limit(1).First(&candidate).Error
	if err != nil {
		if IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	res := r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND status = ?", candidate.ID, model.TransferStatusPending).
		Updates(map[string]any{
			"status":     model.TransferStatusRunning,
			"started_at": now,
			"updated_at": now,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, nil
	}
	if err := r.db.WithContext(ctx).First(&candidate, candidate.ID).Error; err != nil {
		return nil, err
	}
	return &candidate, nil
}

func (r *TransferRepository) claimLocking(ctx context.Context, now time.Time) (*model.TransferTask, error) {
	var claimed *model.TransferTask
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var candidate model.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? AND type IN ?", model.TransferStatusPending, transferWorkerTypes).
			Order("id ASC").Limit(1).First(&candidate).Error; err != nil {
			if IsNotFound(err) {
				return nil
			}
			return err
		}
		res := tx.Model(&model.TransferTask{}).
			Where("id = ? AND status = ?", candidate.ID, model.TransferStatusPending).
			Updates(map[string]any{
				"status":     model.TransferStatusRunning,
				"started_at": now,
				"updated_at": now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.First(&candidate, candidate.ID).Error; err != nil {
			return err
		}
		claimed = &candidate
		return nil
	})
	return claimed, err
}

// UpdateProgress 刷新运行中任务的进度（仅 running 状态生效，避免覆盖终态）。
func (r *TransferRepository) UpdateProgress(ctx context.Context, id uint64, transferred int64, currentFile string, imported, skipped, failed int, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND status = ?", id, model.TransferStatusRunning).
		Updates(map[string]any{
			"transferred_bytes": transferred,
			"current_file":      currentFile,
			"imported_count":    imported,
			"skipped_count":     skipped,
			"failed_count":      failed,
			"updated_at":        now,
		}).Error
}

// MarkDone 标记任务成功：写入最终进度、统计与结果 JSON。
func (r *TransferRepository) MarkDone(ctx context.Context, id uint64, result *string, transferred int64, imported, skipped, failed int, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("id = ?", id).Updates(map[string]any{
		"status":            model.TransferStatusDone,
		"result":            result,
		"error":             "",
		"transferred_bytes": transferred,
		"current_file":      "",
		"imported_count":    imported,
		"skipped_count":     skipped,
		"failed_count":      failed,
		"finished_at":       now,
		"updated_at":        now,
	}).Error
}

// MarkFailed 标记任务失败（不自动重试，由用户在传输列表手动重试）。
func (r *TransferRepository) MarkFailed(ctx context.Context, id uint64, errMsg string, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("id = ?", id).Updates(map[string]any{
		"status":      model.TransferStatusFailed,
		"error":       errMsg,
		"finished_at": now,
		"updated_at":  now,
	}).Error
}

// MarkCanceled 标记任务已取消。
func (r *TransferRepository) MarkCanceled(ctx context.Context, id uint64, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("id = ?", id).Updates(map[string]any{
		"status":      model.TransferStatusCanceled,
		"finished_at": now,
		"updated_at":  now,
	}).Error
}

// CancelPending 条件取消仍在排队的任务；返回是否取消成功（已被 worker 领取时返回 false）。
func (r *TransferRepository) CancelPending(ctx context.Context, id uint64, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND status = ?", id, model.TransferStatusPending).
		Updates(map[string]any{
			"status":      model.TransferStatusCanceled,
			"finished_at": now,
			"updated_at":  now,
		})
	return res.RowsAffected > 0, res.Error
}

// ResetForRetry 将失败 / 已取消任务重置为 pending 并清空进度，等待 worker 重新执行。
func (r *TransferRepository) ResetForRetry(ctx context.Context, id uint64, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("id = ?", id).Updates(map[string]any{
		"status":            model.TransferStatusPending,
		"error":             "",
		"result":            nil,
		"transferred_bytes": 0,
		"current_file":      "",
		"imported_count":    0,
		"skipped_count":     0,
		"failed_count":      0,
		"started_at":        nil,
		"finished_at":       nil,
		"updated_at":        now,
	}).Error
}

// DeleteFinished 删除用户指定的已结束（done / failed / canceled）任务记录；返回是否删除。
func (r *TransferRepository) DeleteFinished(ctx context.Context, id, userID uint64) (bool, error) {
	res := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND status IN ?", id, userID,
			[]string{model.TransferStatusDone, model.TransferStatusFailed, model.TransferStatusCanceled}).
		Delete(&model.TransferTask{})
	return res.RowsAffected > 0, res.Error
}

// ClearFinished 清理用户全部已结束任务记录（typ 为空时清理所有类型），返回删除条数。
func (r *TransferRepository) ClearFinished(ctx context.Context, userID uint64, typ string) (int64, error) {
	q := r.db.WithContext(ctx).
		Where("user_id = ? AND status IN ?", userID,
			[]string{model.TransferStatusDone, model.TransferStatusFailed, model.TransferStatusCanceled})
	if typ != "" {
		q = q.Where("type = ?", typ)
	}
	res := q.Delete(&model.TransferTask{})
	return res.RowsAffected, res.Error
}

// RecoverStale 启动恢复：将进程退出前遗留的 running 任务重置为 pending 并清空进度（重新执行）。
// 仅处理 import / export，离线下载任务由 OfflineService 按下载器状态恢复，避免重复提交下载。
func (r *TransferRepository) RecoverStale(ctx context.Context, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("status = ? AND type IN ?", model.TransferStatusRunning, transferWorkerTypes).
		Updates(map[string]any{
			"status":            model.TransferStatusPending,
			"transferred_bytes": 0,
			"current_file":      "",
			"imported_count":    0,
			"skipped_count":     0,
			"failed_count":      0,
			"started_at":        nil,
			"updated_at":        now,
		})
	return res.RowsAffected, res.Error
}

// DeleteFinishedBefore 分批删除 updated_at 早于 cutoff 的已结束任务记录（purge_history 保留期清理）。
func (r *TransferRepository) DeleteFinishedBefore(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = 1000
	}
	var total int64
	for {
		var ids []uint64
		if err := r.db.WithContext(ctx).Model(&model.TransferTask{}).
			Where("status IN ? AND updated_at < ?",
				[]string{model.TransferStatusDone, model.TransferStatusFailed, model.TransferStatusCanceled}, cutoff).
			Order("id ASC").Limit(batchSize).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			return total, nil
		}
		res := r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.TransferTask{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if len(ids) < batchSize {
			return total, nil
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
}

// ---------- 离线下载任务 ----------

// ListPendingOffline 查询待提交给下载器的离线下载任务（按入队顺序）。
func (r *TransferRepository) ListPendingOffline(ctx context.Context, limit int) ([]model.TransferTask, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	var items []model.TransferTask
	err := r.db.WithContext(ctx).
		Where("type = ? AND status = ?", model.TransferTypeOffline, model.TransferStatusPending).
		Order("id ASC").Limit(limit).Find(&items).Error
	return items, err
}

// ListRunningOffline 查询运行中且已提交下载器的离线下载任务（用于轮询进度与导入）。
func (r *TransferRepository) ListRunningOffline(ctx context.Context) ([]model.TransferTask, error) {
	var items []model.TransferTask
	err := r.db.WithContext(ctx).
		Where("type = ? AND status = ? AND external_id <> ''", model.TransferTypeOffline, model.TransferStatusRunning).
		Order("id ASC").Find(&items).Error
	return items, err
}

// ClaimOfflineSubmission 原子领取待提交的离线任务（pending → running），返回是否领取成功。
func (r *TransferRepository) ClaimOfflineSubmission(ctx context.Context, id uint64, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND type = ? AND status = ?", id, model.TransferTypeOffline, model.TransferStatusPending).
		Updates(map[string]any{
			"status":      model.TransferStatusRunning,
			"started_at":  now,
			"updated_at":  now,
			"external_id": "",
			"error":       "",
		})
	return res.RowsAffected > 0, res.Error
}

// MarkOfflineSubmitted 记录下载器返回的任务 ID 与快照信息。
func (r *TransferRepository) MarkOfflineSubmitted(ctx context.Context, id uint64, externalID, downloader, name string, size int64, now time.Time) error {
	updates := map[string]any{
		"external_id": externalID,
		"downloader":  downloader,
		"updated_at":  now,
	}
	if name != "" {
		updates["name"] = name
	}
	if size > 0 {
		updates["size"] = size
	}
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND status = ?", id, model.TransferStatusRunning).Updates(updates).Error
}

// UpdateOfflineProgress 刷新离线下载进度（仅 running 状态生效）。
func (r *TransferRepository) UpdateOfflineProgress(ctx context.Context, id uint64, progress float64, completed, size int64, currentFile, name string, now time.Time) error {
	updates := map[string]any{
		"progress":          progress,
		"transferred_bytes": completed,
		"current_file":      currentFile,
		"updated_at":        now,
	}
	if size > 0 {
		updates["size"] = size
	}
	if name != "" {
		updates["name"] = name
	}
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND status = ?", id, model.TransferStatusRunning).Updates(updates).Error
}

// MarkOfflineDone 标记离线下载任务完成并写入导入结果。
func (r *TransferRepository) MarkOfflineDone(ctx context.Context, id uint64, result *string, transferred, size int64, imported, skipped, failed int, now time.Time) error {
	updates := map[string]any{
		"status":            model.TransferStatusDone,
		"progress":          100.0,
		"result":            result,
		"error":             "",
		"transferred_bytes": transferred,
		"current_file":      "",
		"imported_count":    imported,
		"skipped_count":     skipped,
		"failed_count":      failed,
		"finished_at":       now,
		"updated_at":        now,
		"torrent_data":      nil,
	}
	if size > 0 {
		updates["size"] = size
	}
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("id = ?", id).Updates(updates).Error
}

// ResetOfflineForRetry 将失败 / 已取消的离线任务重置为 pending，清空下载器关联与进度等待重新提交。
func (r *TransferRepository) ResetOfflineForRetry(ctx context.Context, id uint64, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("id = ? AND type = ?", id, model.TransferTypeOffline).Updates(map[string]any{
		"status":            model.TransferStatusPending,
		"error":             "",
		"result":            nil,
		"progress":          0.0,
		"transferred_bytes": 0,
		"current_file":      "",
		"imported_count":    0,
		"skipped_count":     0,
		"failed_count":      0,
		"external_id":       "",
		"downloader":        "",
		"started_at":        nil,
		"finished_at":       nil,
		"updated_at":        now,
	}).Error
}

// ResetRunningOfflineWithoutExternalID 启动恢复：已被领取但尚未成功提交下载器的离线任务重置为 pending。
func (r *TransferRepository) ResetRunningOfflineWithoutExternalID(ctx context.Context, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.TransferTask{}).
		Where("type = ? AND status = ? AND external_id = ''", model.TransferTypeOffline, model.TransferStatusRunning).
		Updates(map[string]any{
			"status":     model.TransferStatusPending,
			"started_at": nil,
			"updated_at": now,
		})
	return res.RowsAffected, res.Error
}

// MarkOfflineFailed 标记离线任务失败并结束（保留进度 snapshot 便于排查）。
func (r *TransferRepository) MarkOfflineFailed(ctx context.Context, id uint64, errMsg string, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.TransferTask{}).Where("id = ? AND type = ?", id, model.TransferTypeOffline).
		Updates(map[string]any{
			"status":       model.TransferStatusFailed,
			"error":        errMsg,
			"current_file": "",
			"finished_at":  now,
			"updated_at":   now,
			"torrent_data": nil,
		}).Error
}
