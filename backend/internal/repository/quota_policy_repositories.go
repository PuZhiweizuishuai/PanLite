package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// QuotaRepository 用户配额（user_quotas）数据访问。
type QuotaRepository struct {
	db *gorm.DB
}

// ListByUser 返回用户在各策略上的配额记录。
func (r *QuotaRepository) ListByUser(ctx context.Context, userID uint64) ([]model.UserQuota, error) {
	var list []model.UserQuota
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// Find 查询某用户在某策略上的配额记录。
func (r *QuotaRepository) Find(ctx context.Context, userID, policyID uint64) (*model.UserQuota, error) {
	var q model.UserQuota
	if err := r.db.WithContext(ctx).Where("user_id = ? AND policy_id = ?", userID, policyID).First(&q).Error; err != nil {
		return nil, err
	}
	return &q, nil
}

// UpsertQuota 设置用户在某策略上的配额（不存在则创建）。
func (r *QuotaRepository) UpsertQuota(ctx context.Context, userID, policyID uint64, quotaBytes int64) error {
	now := time.Now()
	q := model.UserQuota{
		UserID:     userID,
		PolicyID:   policyID,
		QuotaBytes: quotaBytes,
		UsedBytes:  0,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "policy_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"quota_bytes": quotaBytes,
			"updated_at":  now,
		}),
	}).Create(&q).Error
}

// ListAll 返回全部配额记录（用量重算任务使用）。
func (r *QuotaRepository) ListAll(ctx context.Context) ([]model.UserQuota, error) {
	var list []model.UserQuota
	if err := r.db.WithContext(ctx).Order("id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// Ensure 保证用户在某策略上的配额记录存在（不存在时按 defaultQuota 创建，used=0）。
func (r *QuotaRepository) Ensure(ctx context.Context, userID, policyID uint64, defaultQuota int64) error {
	now := time.Now()
	q := model.UserQuota{
		UserID:     userID,
		PolicyID:   policyID,
		QuotaBytes: defaultQuota,
		UsedBytes:  0,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "policy_id"}},
		DoNothing: true,
	}).Create(&q).Error
}

// TryAddUsed 在配额内原子增加已用字节（delta > 0）。
// 条件更新保证并发下不会超额；返回 false 表示将超出配额。调用前需先 Ensure 记录存在。
func (r *QuotaRepository) TryAddUsed(ctx context.Context, userID, policyID uint64, delta int64) (bool, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&model.UserQuota{}).
		Where("user_id = ? AND policy_id = ? AND (quota_bytes = 0 OR used_bytes + ? <= quota_bytes)", userID, policyID, delta).
		Updates(map[string]any{
			"used_bytes": gorm.Expr("used_bytes + ?", delta),
			"updated_at": now,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// AddUsed 增减已用字节（delta 可为负；结果不小于 0，用于释放配额）。
func (r *QuotaRepository) AddUsed(ctx context.Context, userID, policyID uint64, delta int64) error {
	now := time.Now()
	return r.db.WithContext(ctx).Model(&model.UserQuota{}).
		Where("user_id = ? AND policy_id = ?", userID, policyID).
		Updates(map[string]any{
			"used_bytes": gorm.Expr("CASE WHEN used_bytes + ? < 0 THEN 0 ELSE used_bytes + ? END", delta, delta),
			"updated_at": now,
		}).Error
}

// UpsertUsed 把已用字节重算为 used（不存在记录时创建；不覆盖 quota_bytes 的配额上限）。
func (r *QuotaRepository) UpsertUsed(ctx context.Context, userID, policyID uint64, used, defaultQuota int64) error {
	now := time.Now()
	if used < 0 {
		used = 0
	}
	q := model.UserQuota{
		UserID:     userID,
		PolicyID:   policyID,
		QuotaBytes: defaultQuota,
		UsedBytes:  used,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "policy_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"used_bytes": used,
			"updated_at": now,
		}),
	}).Create(&q).Error
}

// PolicyRepository 存储策略（storage_policies）数据访问。
type PolicyRepository struct {
	db *gorm.DB
}

// List 返回全部存储策略。
func (r *PolicyRepository) List(ctx context.Context) ([]model.StoragePolicy, error) {
	var list []model.StoragePolicy
	if err := r.db.WithContext(ctx).Order("id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// ListActive 返回启用状态的存储策略。
func (r *PolicyRepository) ListActive(ctx context.Context) ([]model.StoragePolicy, error) {
	var list []model.StoragePolicy
	if err := r.db.WithContext(ctx).Where("status = ?", model.PolicyStatusActive).Order("id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// FindByID 按主键查询策略。
func (r *PolicyRepository) FindByID(ctx context.Context, id uint64) (*model.StoragePolicy, error) {
	var p model.StoragePolicy
	if err := r.db.WithContext(ctx).First(&p, id).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// FindDefault 返回全局默认存储策略。
func (r *PolicyRepository) FindDefault(ctx context.Context) (*model.StoragePolicy, error) {
	var p model.StoragePolicy
	if err := r.db.WithContext(ctx).Where("is_default = ?", true).Order("id ASC").First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// Count 返回策略总数。
func (r *PolicyRepository) Count(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&model.StoragePolicy{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// Create 新增存储策略。
func (r *PolicyRepository) Create(ctx context.Context, p *model.StoragePolicy) error {
	return r.db.WithContext(ctx).Create(p).Error
}

// ListByOwner 返回某个归属（0 为全局，>0 为用户个人）的全部策略。
// 全局策略按分配优先级升序、id 升序排列（与系统级存储池分配顺序一致）。
func (r *PolicyRepository) ListByOwner(ctx context.Context, ownerID uint64) ([]model.StoragePolicy, error) {
	var list []model.StoragePolicy
	if err := r.db.WithContext(ctx).Where("owner_id = ?", ownerID).Order("priority ASC, id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// ListActiveGlobal 返回全部启用的全局存储策略（按分配优先级升序、id 升序）。
func (r *PolicyRepository) ListActiveGlobal(ctx context.Context) ([]model.StoragePolicy, error) {
	var list []model.StoragePolicy
	if err := r.db.WithContext(ctx).
		Where("owner_id = 0 AND status = ?", model.PolicyStatusActive).
		Order("priority ASC, id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// ListVisibleForUser 返回用户可见的策略：全局策略 + 本人创建的个人策略。
func (r *PolicyRepository) ListVisibleForUser(ctx context.Context, userID uint64) ([]model.StoragePolicy, error) {
	var list []model.StoragePolicy
	if err := r.db.WithContext(ctx).Where("owner_id = 0 OR owner_id = ?", userID).Order("id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// FindByIDForOwner 按 ID + 归属查询（防越权访问他人个人策略）。
func (r *PolicyRepository) FindByIDForOwner(ctx context.Context, id, ownerID uint64) (*model.StoragePolicy, error) {
	var p model.StoragePolicy
	if err := r.db.WithContext(ctx).Where("id = ? AND owner_id = ?", id, ownerID).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// UpdateFields 更新策略字段。
func (r *PolicyRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	fields["updated_at"] = time.Now()
	return r.db.WithContext(ctx).Model(&model.StoragePolicy{}).Where("id = ?", id).Updates(fields).Error
}

// ClearDefault 清除全部全局策略的默认标记（设置新默认前调用）。
func (r *PolicyRepository) ClearDefault(ctx context.Context) error {
	return r.db.WithContext(ctx).Model(&model.StoragePolicy{}).
		Where("owner_id = 0 AND is_default = ?", true).
		Update("is_default", false).Error
}

// Delete 删除策略。
func (r *PolicyRepository) Delete(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&model.StoragePolicy{}).Error
}

// CountFilesByPolicy 统计仍引用某个策略的文件节点数（含回收站，用于删除前校验）。
func (r *PolicyRepository) CountFilesByPolicy(ctx context.Context, policyID uint64) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&model.File{}).Unscoped().
		Where("policy_id = ? AND kind = ?", policyID, model.FileKindFile).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// SumFileSizeByPolicy 汇总某个策略下的文件逻辑大小之和（含回收站，用于容量上限判定与展示）。
func (r *PolicyRepository) SumFileSizeByPolicy(ctx context.Context, policyID uint64) (int64, error) {
	var total int64
	err := r.db.WithContext(ctx).Model(&model.File{}).Unscoped().
		Select("COALESCE(SUM(size), 0)").
		Where("policy_id = ? AND kind = ?", policyID, model.FileKindFile).
		Scan(&total).Error
	if err != nil {
		return 0, err
	}
	return total, nil
}
