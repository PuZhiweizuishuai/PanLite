package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// InviteCodeRepository 邀请码（invite_codes 表）数据访问。
type InviteCodeRepository struct {
	db *gorm.DB
}

// InviteCodeFilter 邀请码列表查询条件。
type InviteCodeFilter struct {
	Status   string // unused / used；空表示全部
	Page     int
	PageSize int
}

// BatchCreate 批量创建邀请码。
func (r *InviteCodeRepository) BatchCreate(ctx context.Context, codes []model.InviteCode) error {
	if len(codes) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&codes).Error
}

// InsertIfAbsent 在邀请码不存在时插入（旧版邀请码迁移使用）。
func (r *InviteCodeRepository) InsertIfAbsent(ctx context.Context, ic *model.InviteCode) (bool, error) {
	res := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "code"}},
		DoNothing: true,
	}).Create(ic)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// FindByID 按主键查询邀请码。
func (r *InviteCodeRepository) FindByID(ctx context.Context, id uint64) (*model.InviteCode, error) {
	var ic model.InviteCode
	if err := r.db.WithContext(ctx).First(&ic, id).Error; err != nil {
		return nil, err
	}
	return &ic, nil
}

// FindByCode 按邀请码文本查询。
func (r *InviteCodeRepository) FindByCode(ctx context.Context, code string) (*model.InviteCode, error) {
	var ic model.InviteCode
	if err := r.db.WithContext(ctx).Where("code = ?", code).First(&ic).Error; err != nil {
		return nil, err
	}
	return &ic, nil
}

// List 分页查询邀请码（按 ID 倒序）。
func (r *InviteCodeRepository) List(ctx context.Context, f InviteCodeFilter) ([]model.InviteCode, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.InviteCode{})
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.InviteCode
	if err := q.Order("id DESC").
		Limit(f.PageSize).
		Offset((f.Page - 1) * f.PageSize).
		Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// Count 统计邀请码总数。
func (r *InviteCodeRepository) Count(ctx context.Context) (int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&model.InviteCode{}).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// MarkUsed 原子占用邀请码：仅当状态仍为 unused 时成功，保证一码一用（并发安全）。
func (r *InviteCodeRepository) MarkUsed(ctx context.Context, id, userID uint64, ip, ipLocation string, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("id = ? AND status = ?", id, model.InviteCodeStatusUnused).
		Updates(map[string]any{
			"status":           model.InviteCodeStatusUsed,
			"used_by":          userID,
			"used_at":          now,
			"used_ip":          ip,
			"used_ip_location": ipLocation,
			"updated_at":       now,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// DeleteUnused 删除未使用的邀请码；已使用（或不存在）时返回 false。
func (r *InviteCodeRepository) DeleteUnused(ctx context.Context, id uint64) (bool, error) {
	res := r.db.WithContext(ctx).
		Where("id = ? AND status = ?", id, model.InviteCodeStatusUnused).
		Delete(&model.InviteCode{})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}
