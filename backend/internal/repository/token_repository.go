package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// TokenRepository refresh token（会话）数据访问。
type TokenRepository struct {
	db *gorm.DB
}

// Create 新增 refresh token 记录（只存哈希）。
func (r *TokenRepository) Create(ctx context.Context, t *model.RefreshToken) error {
	return r.db.WithContext(ctx).Create(t).Error
}

// FindByHash 按令牌哈希查询（包含已吊销记录，用于重用检测）。
func (r *TokenRepository) FindByHash(ctx context.Context, hash string) (*model.RefreshToken, error) {
	var t model.RefreshToken
	if err := r.db.WithContext(ctx).Where("token_hash = ?", hash).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// FindByID 按主键查询。
func (r *TokenRepository) FindByID(ctx context.Context, id uint64) (*model.RefreshToken, error) {
	var t model.RefreshToken
	if err := r.db.WithContext(ctx).First(&t, id).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// RevokeIfActive 仅当令牌尚未吊销时写入 revoked_at，返回是否成功抢占（防并发重复刷新）。
func (r *TokenRepository) RevokeIfActive(ctx context.Context, id uint64, at time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.RefreshToken{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", at)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// RevokeFamily 吊销整个令牌族（重用检测：已作废 refresh 再现 → 整族吊销）。
func (r *TokenRepository) RevokeFamily(ctx context.Context, familyID string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.RefreshToken{}).
		Where("family_id = ? AND revoked_at IS NULL", familyID).
		Update("revoked_at", at).Error
}

// RevokeAllForUser 吊销用户的全部刷新令牌。
func (r *TokenRepository) RevokeAllForUser(ctx context.Context, userID uint64, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.RefreshToken{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Update("revoked_at", at).Error
}

// RevokeAllExceptFamily 吊销用户除指定会话族外的全部刷新令牌（改密时保留当前会话）。
func (r *TokenRepository) RevokeAllExceptFamily(ctx context.Context, userID uint64, familyID string, at time.Time) error {
	q := r.db.WithContext(ctx).Model(&model.RefreshToken{}).
		Where("user_id = ? AND revoked_at IS NULL", userID)
	if familyID != "" {
		q = q.Where("family_id <> ?", familyID)
	}
	return q.Update("revoked_at", at).Error
}

// ListActive 列出用户当前活跃会话（未吊销且未过期）。
func (r *TokenRepository) ListActive(ctx context.Context, userID uint64, now time.Time) ([]model.RefreshToken, error) {
	var list []model.RefreshToken
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND revoked_at IS NULL AND expires_at > ?", userID, now).
		Order("COALESCE(last_used_at, created_at) DESC, id DESC").
		Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// Touch 更新最后使用时间。
func (r *TokenRepository) Touch(ctx context.Context, id uint64, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.RefreshToken{}).
		Where("id = ?", id).
		Updates(map[string]any{"last_used_at": at}).Error
}
