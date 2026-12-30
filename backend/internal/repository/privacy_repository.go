package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// PrivacyRepository 隐私空间门禁（privacy_folders）数据访问。
type PrivacyRepository struct {
	db *gorm.DB
}

// FindByFileID 按文件夹 ID 查询门禁记录。
func (r *PrivacyRepository) FindByFileID(ctx context.Context, fileID uint64) (*model.PrivacyFolder, error) {
	var p model.PrivacyFolder
	if err := r.db.WithContext(ctx).Where("file_id = ?", fileID).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// FindByFileIDForUser 按文件夹 ID + 用户查询（防越权）。
func (r *PrivacyRepository) FindByFileIDForUser(ctx context.Context, userID, fileID uint64) (*model.PrivacyFolder, error) {
	var p model.PrivacyFolder
	if err := r.db.WithContext(ctx).Where("user_id = ? AND file_id = ?", userID, fileID).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// ListByUser 返回用户全部隐私空间门禁记录。
func (r *PrivacyRepository) ListByUser(ctx context.Context, userID uint64) ([]model.PrivacyFolder, error) {
	var list []model.PrivacyFolder
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// Create 新增隐私门禁记录。
func (r *PrivacyRepository) Create(ctx context.Context, p *model.PrivacyFolder) error {
	return r.db.WithContext(ctx).Create(p).Error
}

// UpdateFields 更新门禁字段。
func (r *PrivacyRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	fields["updated_at"] = time.Now()
	return r.db.WithContext(ctx).Model(&model.PrivacyFolder{}).Where("id = ?", id).Updates(fields).Error
}

// DeleteByFileID 解除隐私空间门禁。
func (r *PrivacyRepository) DeleteByFileID(ctx context.Context, fileID uint64) error {
	return r.db.WithContext(ctx).Where("file_id = ?", fileID).Delete(&model.PrivacyFolder{}).Error
}
