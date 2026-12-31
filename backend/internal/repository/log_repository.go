package repository

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// LogRepository 登录日志与审计日志写入、查询（审计日志中心）。
type LogRepository struct {
	db *gorm.DB
}

// CreateLoginLog 写入登录日志。
func (r *LogRepository) CreateLoginLog(ctx context.Context, log *model.LoginLog) error {
	if log.CreatedAt.IsZero() {
		log.CreatedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(log).Error
}

// CreateAuditLog 写入审计日志。
func (r *LogRepository) CreateAuditLog(ctx context.Context, log *model.AuditLog) error {
	if log.CreatedAt.IsZero() {
		log.CreatedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(log).Error
}

// DeleteAuditLogsBefore 分批删除 created_at 早于 cutoff 的审计日志，返回删除总数。
// 采用「按 id 分批选取 + IN 删除」以兼容 SQLite / MySQL / PostgreSQL（避免 DELETE ... LIMIT 方言差异），
// 避免单条大 DELETE 长时间持有写锁、影响 SQLite 单连接下的其他写入。
func (r *LogRepository) DeleteAuditLogsBefore(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = 1000
	}
	var total int64
	for {
		var ids []uint64
		if err := r.db.WithContext(ctx).Model(&model.AuditLog{}).
			Where("created_at < ?", cutoff).
			Order("id ASC").Limit(batchSize).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			return total, nil
		}
		res := r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.AuditLog{})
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

// AuditLogFilter 是审计日志查询条件（全部可选；时间两端均包含）。
type AuditLogFilter struct {
	UserID       uint64
	Action       string
	ResourceType string
	TimeFrom     *time.Time
	TimeTo       *time.Time
	Page         int
	PageSize     int
	// ExportLimit 导出时的最大行数（>0 时忽略分页）。
	ExportLimit int
}

func (f AuditLogFilter) conditions() func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		if f.UserID > 0 {
			q = q.Where("user_id = ?", f.UserID)
		}
		if f.Action != "" {
			q = q.Where("action LIKE ?", "%"+escapeLike(f.Action)+"%")
		}
		if f.ResourceType != "" {
			q = q.Where("resource_type = ?", f.ResourceType)
		}
		if f.TimeFrom != nil {
			q = q.Where("created_at >= ?", *f.TimeFrom)
		}
		if f.TimeTo != nil {
			q = q.Where("created_at <= ?", *f.TimeTo)
		}
		return q
	}
}

func escapeLike(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return v
}

func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 50
	}
	return page, size
}

// ListAuditLogs 分页查询审计日志（按 id 倒序 = 时间倒序）。
func (r *LogRepository) ListAuditLogs(ctx context.Context, f AuditLogFilter) ([]model.AuditLog, int64, error) {
	cond := f.conditions()
	var total int64
	if err := cond(r.db.WithContext(ctx).Model(&model.AuditLog{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	query := cond(r.db.WithContext(ctx).Model(&model.AuditLog{})).Order("id DESC")
	if f.ExportLimit > 0 {
		query = query.Limit(f.ExportLimit)
	} else {
		page, size := normalizePage(f.Page, f.PageSize)
		query = query.Offset((page - 1) * size).Limit(size)
	}
	var items []model.AuditLog
	if err := query.Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// LoginLogFilter 是登录日志查询条件（全部可选）。
type LoginLogFilter struct {
	UserID        uint64
	Username      string
	Success       *bool
	ExcludeReason string
	TimeFrom      *time.Time
	TimeTo        *time.Time
	Page          int
	PageSize      int
}

// ListLoginLogs 分页查询登录日志（按 id 倒序）。
func (r *LogRepository) ListLoginLogs(ctx context.Context, f LoginLogFilter) ([]model.LoginLog, int64, error) {
	cond := func(q *gorm.DB) *gorm.DB {
		if f.UserID > 0 {
			q = q.Where("user_id = ?", f.UserID)
		}
		if f.Username != "" {
			q = q.Where("username LIKE ?", "%"+escapeLike(f.Username)+"%")
		}
		if f.Success != nil {
			q = q.Where("success = ?", *f.Success)
		}
		if f.ExcludeReason != "" {
			q = q.Where("reason <> ?", f.ExcludeReason)
		}
		if f.TimeFrom != nil {
			q = q.Where("created_at >= ?", *f.TimeFrom)
		}
		if f.TimeTo != nil {
			q = q.Where("created_at <= ?", *f.TimeTo)
		}
		return q
	}
	var total int64
	if err := cond(r.db.WithContext(ctx).Model(&model.LoginLog{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, size := normalizePage(f.Page, f.PageSize)
	var items []model.LoginLog
	err := cond(r.db.WithContext(ctx).Model(&model.LoginLog{})).
		Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&items).Error
	return items, total, err
}
