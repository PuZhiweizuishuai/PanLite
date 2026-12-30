package service

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

const maxTagNameRunes = 32

// TagDTO 是标签对外展示结构（含绑定的未删除节点数量）。
type TagDTO struct {
	ID        uint64    `json:"id"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	FileCount int64     `json:"file_count"`
	NoteCount int64     `json:"note_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TagInput 是创建 / 更新标签的输入（nil 表示不修改）。
type TagInput struct {
	Name  *string
	Color *string
}

// TagService 负责用户级标签的 CRUD 与文件标签绑定（docs/03 §3.7、docs/04 §3.5）。
type TagService struct {
	store  *repository.Store
	logger *slog.Logger
}

// NewTagService 创建标签服务。
func NewTagService(store *repository.Store, logger *slog.Logger) *TagService {
	if logger == nil {
		logger = slog.Default()
	}
	return &TagService{store: store, logger: logger}
}

var tagColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func cleanTagName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", validationError("标签名称不能为空")
	}
	if utf8.RuneCountInString(name) > maxTagNameRunes {
		return "", validationError("标签名称不能超过 32 个字符")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", validationError("标签名称包含非法字符")
		}
	}
	return name, nil
}

func cleanTagColor(raw string) (string, error) {
	color := strings.TrimSpace(raw)
	if color == "" {
		return "", nil
	}
	if !tagColorPattern.MatchString(color) {
		return "", validationError("标签颜色必须为 #RRGGBB 格式")
	}
	return strings.ToLower(color), nil
}

func toTagDTO(t *model.Tag, count int64) TagDTO {
	return TagDTO{ID: t.ID, Name: t.Name, Color: t.Color, FileCount: count, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

// List 返回当前用户的全部标签及绑定数量。
func (s *TagService) List(ctx context.Context, userID uint64) ([]TagDTO, error) {
	tags, err := s.store.Tags.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	counts, err := s.store.Tags.CountFilesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	noteCounts, err := s.store.Tags.CountNotesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]TagDTO, 0, len(tags))
	for i := range tags {
		dto := toTagDTO(&tags[i], counts[tags[i].ID])
		dto.NoteCount = noteCounts[tags[i].ID]
		out = append(out, dto)
	}
	return out, nil
}

// Create 新建标签（同一用户下名称唯一，忽略大小写）。
func (s *TagService) Create(ctx context.Context, userID uint64, meta RequestMeta, in TagInput) (*TagDTO, error) {
	rawName := ""
	if in.Name != nil {
		rawName = *in.Name
	}
	name, err := cleanTagName(rawName)
	if err != nil {
		return nil, err
	}
	rawColor := ""
	if in.Color != nil {
		rawColor = *in.Color
	}
	color, err := cleanTagColor(rawColor)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.Tags.FindByNameForUser(ctx, userID, name, 0); err == nil {
		return nil, errs.ErrTagNameExists
	} else if !repository.IsNotFound(err) {
		return nil, err
	}
	now := time.Now()
	tag := &model.Tag{UserID: userID, Name: name, Color: color, CreatedAt: now, UpdatedAt: now}
	if err := s.store.Tags.Create(ctx, tag); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "tag.create", "tag", tag.ID, map[string]any{"name": name, "color": color})
	dto := toTagDTO(tag, 0)
	return &dto, nil
}

// Update 修改标签名称 / 颜色。
func (s *TagService) Update(ctx context.Context, userID, id uint64, meta RequestMeta, in TagInput) (*TagDTO, error) {
	tag, err := s.store.Tags.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrTagNotFound
		}
		return nil, err
	}
	fields := map[string]any{}
	if in.Name != nil {
		name, err := cleanTagName(*in.Name)
		if err != nil {
			return nil, err
		}
		if name != tag.Name {
			if _, err := s.store.Tags.FindByNameForUser(ctx, userID, name, tag.ID); err == nil {
				return nil, errs.ErrTagNameExists
			} else if !repository.IsNotFound(err) {
				return nil, err
			}
			fields["name"] = name
			tag.Name = name
		}
	}
	if in.Color != nil {
		color, err := cleanTagColor(*in.Color)
		if err != nil {
			return nil, err
		}
		fields["color"] = color
		tag.Color = color
	}
	if len(fields) > 0 {
		if err := s.store.Tags.UpdateFields(ctx, id, fields); err != nil {
			return nil, err
		}
		writeAudit(ctx, s.store, s.logger, meta, userID, "tag.update", "tag", id, map[string]any{"fields": mapKeys(fields)})
	}
	updated, err := s.store.Tags.FindByIDForUser(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	count, err := s.store.Tags.CountByTag(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	noteCounts, err := s.store.Tags.CountNotesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	dto := toTagDTO(updated, count)
	dto.NoteCount = noteCounts[id]
	return &dto, nil
}

// Delete 删除标签及其全部文件绑定（不删除文件本身）。
func (s *TagService) Delete(ctx context.Context, userID, id uint64, meta RequestMeta) error {
	tag, err := s.store.Tags.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrTagNotFound
		}
		return err
	}
	if err := s.store.Tags.DeleteWithBindings(ctx, id); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "tag.delete", "tag", id, map[string]any{"name": tag.Name})
	return nil
}

// SetFileTags 覆盖设置某个文件 / 文件夹的标签集合（POST /files/:id/tags）。
func (s *TagService) SetFileTags(ctx context.Context, userID, fileID uint64, meta RequestMeta, rawTagIDs []uint64) ([]TagDTO, error) {
	tagIDs := dedupeIDs(rawTagIDs)
	f, err := s.store.Files.FindByIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		for _, tagID := range tagIDs {
			if _, err := tx.Tags.FindByIDForUser(ctx, userID, tagID); err != nil {
				if repository.IsNotFound(err) {
					return errs.ErrTagNotFound
				}
				return err
			}
		}
		return tx.Tags.ReplaceFileTags(ctx, fileID, tagIDs)
	})
	if err != nil {
		return nil, err
	}
	rows, err := s.store.Tags.ListTagsForFiles(ctx, userID, []uint64{fileID})
	if err != nil {
		return nil, err
	}
	out := make([]TagDTO, 0, len(rows[fileID]))
	for _, row := range rows[fileID] {
		out = append(out, TagDTO{ID: row.ID, Name: row.Name, Color: row.Color})
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "file.set_tags", "file", fileID, map[string]any{"name": f.Name, "tag_ids": tagIDs})
	return out, nil
}
