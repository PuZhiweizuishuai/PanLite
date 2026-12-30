package repository

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// NoteRepository 是便签（notes / note_tags）的数据访问层（docs/03 §3.10）。
type NoteRepository struct {
	db *gorm.DB
}

// NoteListQuery 便签列表查询条件。
type NoteListQuery struct {
	UserID   uint64
	Keyword  string
	TagID    uint64
	Pinned   *bool
	Page     int
	PageSize int
}

// Create 新增便签。
func (r *NoteRepository) Create(ctx context.Context, n *model.Note) error {
	return r.db.WithContext(ctx).Create(n).Error
}

// FindByIDForUser 按主键查询属于指定用户的未删除便签。
func (r *NoteRepository) FindByIDForUser(ctx context.Context, userID, id uint64) (*model.Note, error) {
	var n model.Note
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&n).Error; err != nil {
		return nil, err
	}
	return &n, nil
}

// FindByIDForUserUnscoped 按主键查询属于指定用户的便签（含回收站中的便签）。
func (r *NoteRepository) FindByIDForUserUnscoped(ctx context.Context, userID, id uint64) (*model.Note, error) {
	var n model.Note
	if err := r.db.WithContext(ctx).Unscoped().Where("id = ? AND user_id = ?", id, userID).First(&n).Error; err != nil {
		return nil, err
	}
	return &n, nil
}

// UpdateFields 局部更新便签（自动维护 updated_at）。
func (r *NoteRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.Note{}).Where("id = ?", id).Updates(fields).Error
}

// List 分页查询未删除便签（列表不返回 content 全文，仅返回 content_plain 摘要）。
func (r *NoteRepository) List(ctx context.Context, q NoteListQuery) ([]model.Note, int64, error) {
	base := r.db.WithContext(ctx).Model(&model.Note{}).Where("notes.user_id = ?", q.UserID)
	if kw := strings.ToLower(strings.TrimSpace(q.Keyword)); kw != "" {
		like := "%" + kw + "%"
		base = base.Where("(LOWER(notes.title) LIKE ? OR LOWER(notes.content_plain) LIKE ?)", like, like)
	}
	if q.Pinned != nil {
		base = base.Where("notes.pinned = ?", *q.Pinned)
	}
	if q.TagID > 0 {
		base = base.Joins("JOIN note_tags nt ON nt.note_id = notes.id AND nt.tag_id = ?", q.TagID)
	}
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Note
	err := base.Select("notes.id, notes.user_id, notes.title, notes.content_plain, notes.pinned, notes.color, notes.created_at, notes.updated_at, notes.deleted_at").
		Order("notes.pinned DESC, notes.updated_at DESC, notes.id DESC").
		Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).
		Find(&list).Error
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// ListTrash 分页查询回收站中的便签（按删除时间倒序）。
func (r *NoteRepository) ListTrash(ctx context.Context, userID uint64, page, pageSize int) ([]model.Note, int64, error) {
	base := r.db.WithContext(ctx).Unscoped().Model(&model.Note{}).
		Where("user_id = ? AND deleted_at IS NOT NULL", userID)
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Note
	err := base.Select("id, user_id, title, content_plain, pinned, color, deleted_at, created_at, updated_at").
		Order("deleted_at DESC, id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&list).Error
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// SoftDelete 将一批未删除便签移入回收站。
func (r *NoteRepository) SoftDelete(ctx context.Context, userID uint64, ids []uint64, at time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&model.Note{}).
		Where("user_id = ? AND id IN ?", userID, ids).
		Update("deleted_at", at)
	return res.RowsAffected, res.Error
}

// Restore 将一批回收站中的便签恢复（清空 deleted_at）。
func (r *NoteRepository) Restore(ctx context.Context, userID uint64, ids []uint64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Unscoped().Model(&model.Note{}).
		Where("user_id = ? AND id IN ? AND deleted_at IS NOT NULL", userID, ids).
		Update("deleted_at", nil)
	return res.RowsAffected, res.Error
}

// HardDelete 彻底删除一批回收站中的便签（仅删除 deleted_at 非空的记录）。
func (r *NoteRepository) HardDelete(ctx context.Context, userID uint64, ids []uint64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Unscoped().Where("user_id = ? AND id IN ? AND deleted_at IS NOT NULL", userID, ids).Delete(&model.Note{})
	return res.RowsAffected, res.Error
}

// ListTrashedIDsForUser 返回指定用户回收站中的便签 ID（用于清空回收站）。
func (r *NoteRepository) ListTrashedIDsForUser(ctx context.Context, userID uint64) ([]uint64, error) {
	var ids []uint64
	err := r.db.WithContext(ctx).Unscoped().Model(&model.Note{}).
		Where("user_id = ? AND deleted_at IS NOT NULL", userID).
		Pluck("id", &ids).Error
	return ids, err
}

// ReplaceNoteTags 覆盖设置某便签的标签绑定。
func (r *NoteRepository) ReplaceNoteTags(ctx context.Context, noteID uint64, tagIDs []uint64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("note_id = ?", noteID).Delete(&model.NoteTag{}).Error; err != nil {
			return err
		}
		if len(tagIDs) == 0 {
			return nil
		}
		now := time.Now()
		rows := make([]model.NoteTag, 0, len(tagIDs))
		seen := map[uint64]struct{}{}
		for _, id := range tagIDs {
			if id == 0 {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			rows = append(rows, model.NoteTag{NoteID: noteID, TagID: id, CreatedAt: now})
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

// DeleteNoteTagBindings 清理一批便签的标签绑定。
func (r *NoteRepository) DeleteNoteTagBindings(ctx context.Context, noteIDs []uint64) error {
	if len(noteIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("note_id IN ?", noteIDs).Delete(&model.NoteTag{}).Error
}
