package repository

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// TagRepository 是标签（tags / file_tags）的数据访问层（docs/03 §3.7）。
type TagRepository struct {
	db *gorm.DB
}

// TagCountRow 是单个标签绑定的未删除节点数量。
type TagCountRow struct {
	TagID uint64 `gorm:"column:tag_id"`
	Count int64  `gorm:"column:count"`
}

// FileTagRow 是带文件 ID 的标签行（批量加载文件标签用）。
type FileTagRow struct {
	FileID uint64 `gorm:"column:file_id"`
	ID     uint64 `gorm:"column:id"`
	Name   string `gorm:"column:name"`
	Color  string `gorm:"column:color"`
}

// NoteTagRow 是带便签 ID 的标签行（批量加载便签标签用）。
type NoteTagRow struct {
	NoteID uint64 `gorm:"column:note_id"`
	ID     uint64 `gorm:"column:id"`
	Name   string `gorm:"column:name"`
	Color  string `gorm:"column:color"`
}

// ListByUser 返回用户全部标签（按名称排序）。
func (r *TagRepository) ListByUser(ctx context.Context, userID uint64) ([]model.Tag, error) {
	var tags []model.Tag
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("name ASC, id ASC").Find(&tags).Error; err != nil {
		return nil, err
	}
	return tags, nil
}

// CountFilesByUser 统计用户各标签绑定的未删除文件 / 文件夹数量。
func (r *TagRepository) CountFilesByUser(ctx context.Context, userID uint64) (map[uint64]int64, error) {
	var rows []TagCountRow
	err := r.db.WithContext(ctx).Table("file_tags AS ft").
		Select("ft.tag_id AS tag_id, COUNT(*) AS count").
		Joins("JOIN tags t ON t.id = ft.tag_id").
		Joins("JOIN files f ON f.id = ft.file_id AND f.deleted_at IS NULL").
		Where("t.user_id = ?", userID).
		Group("ft.tag_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]int64, len(rows))
	for _, row := range rows {
		out[row.TagID] = row.Count
	}
	return out, nil
}

// CountNotesByUser 统计用户各标签绑定的未删除便签数量（回收站中不计）。
func (r *TagRepository) CountNotesByUser(ctx context.Context, userID uint64) (map[uint64]int64, error) {
	var rows []TagCountRow
	err := r.db.WithContext(ctx).Table("note_tags AS nt").
		Select("nt.tag_id AS tag_id, COUNT(*) AS count").
		Joins("JOIN tags t ON t.id = nt.tag_id").
		Joins("JOIN notes n ON n.id = nt.note_id AND n.deleted_at IS NULL").
		Where("t.user_id = ?", userID).
		Group("nt.tag_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]int64, len(rows))
	for _, row := range rows {
		out[row.TagID] = row.Count
	}
	return out, nil
}

// FindByIDForUser 按主键查询属于指定用户的标签。
func (r *TagRepository) FindByIDForUser(ctx context.Context, userID, id uint64) (*model.Tag, error) {
	var tag model.Tag
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&tag).Error; err != nil {
		return nil, err
	}
	return &tag, nil
}

// FindByNameForUser 按名称（忽略大小写）查询用户标签，excludeID 用于更新时排除自身；未找到返回 gorm.ErrRecordNotFound。
func (r *TagRepository) FindByNameForUser(ctx context.Context, userID uint64, name string, excludeID uint64) (*model.Tag, error) {
	var tag model.Tag
	q := r.db.WithContext(ctx).Where("user_id = ? AND LOWER(name) = LOWER(?)", userID, strings.TrimSpace(name))
	if excludeID > 0 {
		q = q.Where("id <> ?", excludeID)
	}
	if err := q.First(&tag).Error; err != nil {
		return nil, err
	}
	return &tag, nil
}

// Create 新增标签。
func (r *TagRepository) Create(ctx context.Context, tag *model.Tag) error {
	return r.db.WithContext(ctx).Create(tag).Error
}

// UpdateFields 局部更新标签（自动维护 updated_at）。
func (r *TagRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.Tag{}).Where("id = ?", id).Updates(fields).Error
}

// DeleteWithBindings 删除标签及其全部文件 / 便签绑定。
func (r *TagRepository) DeleteWithBindings(ctx context.Context, tagID uint64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tag_id = ?", tagID).Delete(&model.FileTag{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tag_id = ?", tagID).Delete(&model.NoteTag{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", tagID).Delete(&model.Tag{}).Error
	})
}

// ListTagsForNotes 批量查询一批便签的标签，返回 noteID → 标签列表。
func (r *TagRepository) ListTagsForNotes(ctx context.Context, userID uint64, noteIDs []uint64) (map[uint64][]NoteTagRow, error) {
	out := make(map[uint64][]NoteTagRow)
	if len(noteIDs) == 0 {
		return out, nil
	}
	var rows []NoteTagRow
	err := r.db.WithContext(ctx).Table("note_tags AS nt").
		Select("nt.note_id AS note_id, t.id AS id, t.name AS name, t.color AS color").
		Joins("JOIN tags t ON t.id = nt.tag_id").
		Where("t.user_id = ? AND nt.note_id IN ?", userID, noteIDs).
		Order("t.name ASC, t.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.NoteID] = append(out[row.NoteID], row)
	}
	return out, nil
}

// DeleteNoteBindingsByIDs 彻底删除便签时清理其标签绑定。
func (r *TagRepository) DeleteNoteBindingsByIDs(ctx context.Context, noteIDs []uint64) error {
	if len(noteIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("note_id IN ?", noteIDs).Delete(&model.NoteTag{}).Error
}

// ReplaceFileTags 覆盖设置某文件的标签绑定（先清空旧绑定，再写入去重后的 tagIDs）。
func (r *TagRepository) ReplaceFileTags(ctx context.Context, fileID uint64, tagIDs []uint64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("file_id = ?", fileID).Delete(&model.FileTag{}).Error; err != nil {
			return err
		}
		if len(tagIDs) == 0 {
			return nil
		}
		now := time.Now()
		rows := make([]model.FileTag, 0, len(tagIDs))
		seen := make(map[uint64]struct{}, len(tagIDs))
		for _, id := range tagIDs {
			if id == 0 {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			rows = append(rows, model.FileTag{FileID: fileID, TagID: id, CreatedAt: now})
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

// ListTagsForFiles 批量查询一批文件的标签，返回 fileID → 标签列表。
func (r *TagRepository) ListTagsForFiles(ctx context.Context, userID uint64, fileIDs []uint64) (map[uint64][]FileTagRow, error) {
	out := make(map[uint64][]FileTagRow)
	if len(fileIDs) == 0 {
		return out, nil
	}
	var rows []FileTagRow
	err := r.db.WithContext(ctx).Table("file_tags AS ft").
		Select("ft.file_id AS file_id, t.id AS id, t.name AS name, t.color AS color").
		Joins("JOIN tags t ON t.id = ft.tag_id").
		Where("t.user_id = ? AND ft.file_id IN ?", userID, fileIDs).
		Order("t.name ASC, t.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.FileID] = append(out[row.FileID], row)
	}
	return out, nil
}

// DeleteBindingsByFileIDs 彻底删除文件元数据时清理其标签绑定。
func (r *TagRepository) DeleteBindingsByFileIDs(ctx context.Context, fileIDs []uint64) error {
	if len(fileIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("file_id IN ?", fileIDs).Delete(&model.FileTag{}).Error
}

// CountByTag 统计某标签绑定的未删除节点数。
func (r *TagRepository) CountByTag(ctx context.Context, userID, tagID uint64) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Table("file_tags AS ft").
		Joins("JOIN tags t ON t.id = ft.tag_id").
		Joins("JOIN files f ON f.id = ft.file_id AND f.deleted_at IS NULL").
		Where("t.user_id = ? AND ft.tag_id = ?", userID, tagID).
		Count(&count).Error
	if err != nil {
		return 0, err
	}
	return count, nil
}
