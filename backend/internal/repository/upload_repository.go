package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// UploadRepository 分片上传会话（upload_sessions）与分片（upload_parts）数据访问。
type UploadRepository struct {
	db *gorm.DB
}

// CreateSession 新增上传会话。
func (r *UploadRepository) CreateSession(ctx context.Context, s *model.UploadSession) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// FindSession 按会话 ID 查询。
func (r *UploadRepository) FindSession(ctx context.Context, id string) (*model.UploadSession, error) {
	var s model.UploadSession
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// UpdateSessionFields 局部更新上传会话。
func (r *UploadRepository) UpdateSessionFields(ctx context.Context, id string, fields map[string]any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.UploadSession{}).Where("id = ?", id).Updates(fields).Error
}

// DeleteSession 删除会话及其全部分片记录。
func (r *UploadRepository) DeleteSession(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ?", id).Delete(&model.UploadPart{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&model.UploadSession{}).Error
	})
}

// UpsertPart 写入 / 覆盖已上传分片记录。
func (r *UploadRepository) UpsertPart(ctx context.Context, p *model.UploadPart) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "session_id"}, {Name: "part_index"}},
		DoUpdates: clause.Assignments(map[string]any{
			"size":        p.Size,
			"etag":        p.ETag,
			"uploaded_at": p.UploadedAt,
		}),
	}).Create(p).Error
}

// ListParts 返回会话已上传的分片（按分片序号升序）。
func (r *UploadRepository) ListParts(ctx context.Context, sessionID string) ([]model.UploadPart, error) {
	var parts []model.UploadPart
	if err := r.db.WithContext(ctx).Where("session_id = ?", sessionID).Order("part_index ASC").Find(&parts).Error; err != nil {
		return nil, err
	}
	return parts, nil
}

// DeleteParts 删除某会话的全部分片记录。
func (r *UploadRepository) DeleteParts(ctx context.Context, sessionID string) error {
	return r.db.WithContext(ctx).Where("session_id = ?", sessionID).Delete(&model.UploadPart{}).Error
}

// ListExpiredSessions 返回已过期的上传会话（clean_uploads 任务清理临时分片用）。
func (r *UploadRepository) ListExpiredSessions(ctx context.Context, now time.Time, limit int) ([]model.UploadSession, error) {
	if limit <= 0 {
		limit = 100
	}
	var list []model.UploadSession
	err := r.db.WithContext(ctx).Where("expires_at < ?", now).Order("expires_at ASC").Limit(limit).Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}
