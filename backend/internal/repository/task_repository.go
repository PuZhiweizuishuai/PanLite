package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// TaskRepository 后台任务（tasks 表）数据访问。
type TaskRepository struct {
	db *gorm.DB
}

// Create 新增任务。
func (r *TaskRepository) Create(ctx context.Context, t *model.Task) error {
	return r.db.WithContext(ctx).Create(t).Error
}

// FindByID 按主键查询任务。
func (r *TaskRepository) FindByID(ctx context.Context, id uint64) (*model.Task, error) {
	var t model.Task
	if err := r.db.WithContext(ctx).First(&t, id).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// ClaimNext 原子领取一个到期的 pending 任务并置为 running（attempts + 1）。
// 没有可执行任务时返回 (nil, nil)。
//
// SQLite 使用「先查候选 + 条件更新」的单语句自动提交路径：SQLite 的读事务升级为写事务时
// 若期间已有其他写入会立即返回 SQLITE_BUSY_SNAPSHOT（无法靠 busy_timeout 等待），
// 因此不在显式事务内先读后写。MySQL / PostgreSQL 使用 FOR UPDATE SKIP LOCKED 提升多实例并发。
func (r *TaskRepository) ClaimNext(ctx context.Context, workerID string, now time.Time) (*model.Task, error) {
	if r.db.Dialector.Name() == "sqlite" {
		return r.claimSQLite(ctx, workerID, now)
	}
	return r.claimLocking(ctx, workerID, now)
}

func (r *TaskRepository) claimSQLite(ctx context.Context, workerID string, now time.Time) (*model.Task, error) {
	var candidate model.Task
	err := r.db.WithContext(ctx).
		Where("status = ? AND run_after <= ?", model.TaskStatusPending, now).
		Order("priority DESC, id ASC").Limit(1).First(&candidate).Error
	if err != nil {
		if IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	res := r.db.WithContext(ctx).Model(&model.Task{}).
		Where("id = ? AND status = ?", candidate.ID, model.TaskStatusPending).
		Updates(map[string]any{
			"status":     model.TaskStatusRunning,
			"attempts":   gorm.Expr("attempts + 1"),
			"locked_by":  workerID,
			"locked_at":  now,
			"updated_at": now,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		// 已被其他 worker 抢先领取
		return nil, nil
	}
	if err := r.db.WithContext(ctx).First(&candidate, candidate.ID).Error; err != nil {
		return nil, err
	}
	return &candidate, nil
}

func (r *TaskRepository) claimLocking(ctx context.Context, workerID string, now time.Time) (*model.Task, error) {
	var claimed *model.Task
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var candidate model.Task
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? AND run_after <= ?", model.TaskStatusPending, now).
			Order("priority DESC, id ASC").Limit(1).First(&candidate).Error; err != nil {
			if IsNotFound(err) {
				return nil
			}
			return err
		}
		// 条件更新兜底：仅当仍为 pending 时抢占成功
		res := tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", candidate.ID, model.TaskStatusPending).
			Updates(map[string]any{
				"status":     model.TaskStatusRunning,
				"attempts":   gorm.Expr("attempts + 1"),
				"locked_by":  workerID,
				"locked_at":  now,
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

// MarkDone 标记任务成功并写入结果 JSON。
func (r *TaskRepository) MarkDone(ctx context.Context, id uint64, result *string, now time.Time) error {
	fields := map[string]any{
		"status":     model.TaskStatusDone,
		"result":     result,
		"error":      "",
		"locked_by":  "",
		"locked_at":  nil,
		"updated_at": now,
	}
	return r.db.WithContext(ctx).Model(&model.Task{}).Where("id = ?", id).Updates(fields).Error
}

// MarkFailed 标记任务失败（不再重试）。
func (r *TaskRepository) MarkFailed(ctx context.Context, id uint64, errMsg string, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.Task{}).Where("id = ?", id).Updates(map[string]any{
		"status":     model.TaskStatusFailed,
		"error":      errMsg,
		"locked_by":  "",
		"locked_at":  nil,
		"updated_at": now,
	}).Error
}

// MarkRetry 将任务重置为 pending 并设置下次可执行时间（指数退避）。
func (r *TaskRepository) MarkRetry(ctx context.Context, id uint64, errMsg string, runAfter, now time.Time) error {
	return r.db.WithContext(ctx).Model(&model.Task{}).Where("id = ?", id).Updates(map[string]any{
		"status":     model.TaskStatusPending,
		"error":      errMsg,
		"run_after":  runAfter,
		"locked_by":  "",
		"locked_at":  nil,
		"updated_at": now,
	}).Error
}

// RecoverStale 将启动前遗留的超时 running 任务重置为 pending（进程崩溃恢复）。
func (r *TaskRepository) RecoverStale(ctx context.Context, olderThan, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.Task{}).
		Where("status = ? AND locked_at IS NOT NULL AND locked_at < ?", model.TaskStatusRunning, olderThan).
		Updates(map[string]any{
			"status":     model.TaskStatusPending,
			"locked_by":  "",
			"locked_at":  nil,
			"updated_at": now,
		})
	return res.RowsAffected, res.Error
}

// HasActiveOfType 判断某类型任务是否已有 pending / running 实例（周期调度去重）。
func (r *TaskRepository) HasActiveOfType(ctx context.Context, taskType string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.Task{}).
		Where("type = ? AND status IN ?", taskType, []string{model.TaskStatusPending, model.TaskStatusRunning}).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// DeleteFinishedBefore 分批删除 updated_at 早于 cutoff 的已结束（done / failed）任务记录，返回删除总数。
// 仅清理终态任务，保留 pending / running，避免误删仍在排队或执行中的任务；
// 以 updated_at 判定终态任务的实际结束时间，长时间运行的任务不会因创建时间较早而被提前清理。
func (r *TaskRepository) DeleteFinishedBefore(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = 1000
	}
	var total int64
	for {
		var ids []uint64
		if err := r.db.WithContext(ctx).Model(&model.Task{}).
			Where("status IN ? AND updated_at < ?",
				[]string{model.TaskStatusDone, model.TaskStatusFailed}, cutoff).
			Order("id ASC").Limit(batchSize).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			return total, nil
		}
		res := r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.Task{})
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

// TaskListFilter 是任务中心查询条件。
type TaskListFilter struct {
	Type     string
	Status   string
	Page     int
	PageSize int
}

// List 分页查询任务（按 id 倒序）。
func (r *TaskRepository) List(ctx context.Context, f TaskListFilter) ([]model.Task, int64, error) {
	cond := func(q *gorm.DB) *gorm.DB {
		if f.Type != "" {
			q = q.Where("type = ?", f.Type)
		}
		if f.Status != "" {
			q = q.Where("status = ?", f.Status)
		}
		return q
	}
	var total int64
	if err := cond(r.db.WithContext(ctx).Model(&model.Task{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page := f.Page
	if page < 1 {
		page = 1
	}
	size := f.PageSize
	if size < 1 || size > 200 {
		size = 50
	}
	var items []model.Task
	err := cond(r.db.WithContext(ctx).Model(&model.Task{})).
		Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&items).Error
	return items, total, err
}

// CountByStatus 统计各状态任务数量。
func (r *TaskRepository) CountByStatus(ctx context.Context) (map[string]int64, error) {
	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&model.Task{}).
		Select("status, COUNT(*) AS count").
		Group("status").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r2 := range rows {
		out[r2.Status] = r2.Count
	}
	return out, nil
}
