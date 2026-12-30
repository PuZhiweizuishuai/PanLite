package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// WebDAVRepository 负责 WebDAV 设备凭据的数据访问。
type WebDAVRepository struct {
	db *gorm.DB
}

// CreateCredential 新增设备凭据。
func (r *WebDAVRepository) CreateCredential(ctx context.Context, c *model.WebDAVCredential) error {
	return r.db.WithContext(ctx).Create(c).Error
}

// FindCredentialByID 按主键查询凭据（含已吊销记录，供认证与审计核对状态）。
func (r *WebDAVRepository) FindCredentialByID(ctx context.Context, id uint64) (*model.WebDAVCredential, error) {
	var c model.WebDAVCredential
	if err := r.db.WithContext(ctx).First(&c, id).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// FindActiveCredentialForUser 查询用户某个未吊销的凭据。
func (r *WebDAVRepository) FindActiveCredentialForUser(ctx context.Context, userID, id uint64) (*model.WebDAVCredential, error) {
	var c model.WebDAVCredential
	if err := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", id, userID).
		First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// ListActiveByUser 列出用户全部未吊销的设备凭据（新建在前）。
func (r *WebDAVRepository) ListActiveByUser(ctx context.Context, userID uint64) ([]model.WebDAVCredential, error) {
	var list []model.WebDAVCredential
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Order("id DESC").
		Find(&list).Error
	return list, err
}

// CountActiveByUser 统计用户未吊销的设备凭据数量。
func (r *WebDAVRepository) CountActiveByUser(ctx context.Context, userID uint64) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.WebDAVCredential{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Count(&count).Error
	return count, err
}

// UpdateActiveCredentialFields 局部更新用户某个未吊销凭据（名称等）；未命中返回 ErrRecordNotFound。
func (r *WebDAVRepository) UpdateActiveCredentialFields(ctx context.Context, userID, id uint64, fields map[string]any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	res := r.db.WithContext(ctx).Model(&model.WebDAVCredential{}).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", id, userID).
		Updates(fields)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RevokeCredential 吊销用户某个未吊销凭据；返回是否命中（幂等：重复吊销返回 false）。
func (r *WebDAVRepository) RevokeCredential(ctx context.Context, userID, id uint64, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.WebDAVCredential{}).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", id, userID).
		Updates(map[string]any{"revoked_at": now, "updated_at": now})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// UpdateCredentialUsage 更新凭据最近使用信息（认证成功后按节流频率调用）。
func (r *WebDAVRepository) UpdateCredentialUsage(ctx context.Context, id uint64, fields map[string]any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.WebDAVCredential{}).
		Where("id = ?", id).
		Updates(fields).Error
}
