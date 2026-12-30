package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

const (
	// maxNoteContentBytes 单条便签 Markdown 内容上限（数据库列为 LONGTEXT，可保存长文本）。
	maxNoteContentBytes = 2 << 20 // 2 MiB
	// maxNotePlainRunes 用于搜索 / 摘要的纯文本保留上限。
	maxNotePlainRunes = 200000
	// maxNoteTitleRunes 标题长度上限（与 VARCHAR(255) 对应）。
	maxNoteTitleRunes = 255
	// noteExcerptRunes 列表摘要长度。
	noteExcerptRunes = 160
	// maxNoteAttachmentBytes 单个便签附件大小上限。
	maxNoteAttachmentBytes = 50 << 20 // 50 MiB
	// noteAttachmentDirName 便签附件在用户根目录下的系统文件夹名称。
	noteAttachmentDirName = "便签附件"
	// maxNoteFileRefs 单次插入便签的网盘文件数量上限。
	maxNoteFileRefs = 50
	// maxNoteFileRefQuery 附件栏元数据查询的文件数量上限。
	maxNoteFileRefQuery = 100
)

var (
	reNoteImage     = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reNoteLink      = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reNoteHTML      = regexp.MustCompile(`<[^>]*>`)
	reNoteFenceLine = regexp.MustCompile("(?m)^\\s*```.*$")
	reNotePrefix    = regexp.MustCompile(`(?m)^\s{0,3}(#{1,6}\s+|>\s*|[-*+]\s+|\d+\.\s+)`)
	reNoteMarks     = regexp.MustCompile("[`*_~|]+")
	reNoteSpaces    = regexp.MustCompile(`\s+`)
	noteColorRe     = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// NoteDTO 是便签的展示结构（列表不返回 content 全文）。
type NoteDTO struct {
	ID          uint64     `json:"id"`
	Title       string     `json:"title"`
	Content     string     `json:"content"`
	Excerpt     string     `json:"excerpt"`
	ContentSize int        `json:"content_size"`
	Pinned      bool       `json:"pinned"`
	Color       string     `json:"color"`
	Tags        []TagDTO   `json:"tags"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// CreateNoteInput 是 POST /notes 的输入。
type CreateNoteInput struct {
	Title   string
	Content string
	Color   string
	Pinned  bool
	TagIDs  []uint64
}

// UpdateNoteInput 是 PUT /notes/:id 的输入（nil 表示不修改）。
type UpdateNoteInput struct {
	Title   *string
	Content *string
	Color   *string
	Pinned  *bool
	TagIDs  *[]uint64
}

// NoteExportResult 是 POST /notes/:id/export 的返回结构。
type NoteExportResult struct {
	Format   string `json:"format"`
	Filename string `json:"filename"`
	MimeType string `json:"mime_type"`
	Content  string `json:"content"`
}

// NoteAttachmentDTO 是便签附件上传后的返回结构。
type NoteAttachmentDTO struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
	IsImage  bool   `json:"is_image"`
}

// NoteFileRefDTO 是便签引用网盘文件（Markdown 内嵌链接 / 编辑区附件栏）的展示结构。
type NoteFileRefDTO struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
	IsImage  bool   `json:"is_image"`
}

// NoteService 负责 Markdown 便签的增删改查、置顶、颜色、标签、回收站、附件与导出（docs/04 §3.8）。
type NoteService struct {
	cfg    *configLike
	store  *repository.Store
	files  *FileService
	signer *auth.ResourceSigner
	logger *slog.Logger
}

// configLike 收敛 NoteService 需要的配置字段，避免与具体配置结构耦合。
type configLike struct {
	tempDir string
}

// NewNoteService 创建便签服务。
func NewNoteService(store *repository.Store, files *FileService, logger *slog.Logger, tempDir string) *NoteService {
	if logger == nil {
		logger = slog.Default()
	}
	return &NoteService{cfg: &configLike{tempDir: tempDir}, store: store, files: files, logger: logger}
}

// SetResourceSigner 注入便签附件签名器。
func (s *NoteService) SetResourceSigner(signer *auth.ResourceSigner) {
	s.signer = signer
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func truncateRunes(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// ExtractNotePlain 将 Markdown 粗转换为纯文本（用于搜索与列表摘要）。
func ExtractNotePlain(md string) string {
	text := md
	text = reNoteFenceLine.ReplaceAllString(text, " ")
	text = reNoteImage.ReplaceAllString(text, "$1")
	text = reNoteLink.ReplaceAllString(text, "$1")
	text = reNoteHTML.ReplaceAllString(text, " ")
	text = reNotePrefix.ReplaceAllString(text, "")
	text = reNoteMarks.ReplaceAllString(text, " ")
	text = strings.ReplaceAll(text, "&nbsp;", " ")
	text = reNoteSpaces.ReplaceAllString(text, " ")
	text = strings.TrimSpace(text)
	return truncateRunes(text, maxNotePlainRunes)
}

func noteExcerpt(plain string) string {
	return truncateRunes(strings.TrimSpace(plain), noteExcerptRunes)
}

func normalizeNoteColor(raw string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" {
		return "", nil
	}
	if !noteColorRe.MatchString(c) {
		return "", validationError("便签颜色需为 #RRGGBB 格式或留空")
	}
	return c, nil
}

func normalizeNoteTitle(raw string) (string, error) {
	title := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
	title = strings.Join(strings.Fields(title), " ")
	if runeLen(title) > maxNoteTitleRunes {
		return "", validationError("便签标题不能超过 255 个字符")
	}
	return title, nil
}

func validateNoteContent(content string) error {
	if len(content) > maxNoteContentBytes {
		return errs.WithMessage(errs.ErrNoteContentTooBig, "便签内容过大（上限 2 MiB）")
	}
	return nil
}

func (s *NoteService) validateTagIDs(ctx context.Context, userID uint64, raw []uint64) ([]uint64, error) {
	out := make([]uint64, 0, len(raw))
	seen := map[uint64]struct{}{}
	for _, id := range raw {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		if _, err := s.store.Tags.FindByIDForUser(ctx, userID, id); err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrTagNotFound
			}
			return nil, err
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func (s *NoteService) noteDTOTags(ctx context.Context, userID uint64, notes []model.Note) (map[uint64][]TagDTO, error) {
	ids := make([]uint64, 0, len(notes))
	for i := range notes {
		ids = append(ids, notes[i].ID)
	}
	rows, err := s.store.Tags.ListTagsForNotes(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64][]TagDTO, len(rows))
	for noteID, list := range rows {
		tags := make([]TagDTO, 0, len(list))
		for _, t := range list {
			tags = append(tags, TagDTO{ID: t.ID, Name: t.Name, Color: t.Color})
		}
		out[noteID] = tags
	}
	return out, nil
}

func toNoteSummaryDTO(n *model.Note, tags []TagDTO) NoteDTO {
	if tags == nil {
		tags = []TagDTO{}
	}
	dto := NoteDTO{
		ID:          n.ID,
		Title:       n.Title,
		Excerpt:     noteExcerpt(n.ContentPlain),
		ContentSize: len(n.ContentPlain),
		Pinned:      n.Pinned,
		Color:       n.Color,
		Tags:        tags,
		CreatedAt:   n.CreatedAt,
		UpdatedAt:   n.UpdatedAt,
	}
	if n.DeletedAt.Valid {
		t := n.DeletedAt.Time
		dto.DeletedAt = &t
	}
	return dto
}

// List 分页查询便签（GET /notes，支持 keyword / tag_id / pinned）。
func (s *NoteService) List(ctx context.Context, userID uint64, keyword string, tagID uint64, pinned *bool, page, pageSize int) (*PageResult[NoteDTO], error) {
	page, pageSize = normalizePage(page, pageSize)
	if tagID > 0 {
		if _, err := s.store.Tags.FindByIDForUser(ctx, userID, tagID); err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrTagNotFound
			}
			return nil, err
		}
	}
	notes, total, err := s.store.Notes.List(ctx, repository.NoteListQuery{
		UserID: userID, Keyword: strings.TrimSpace(keyword), TagID: tagID, Pinned: pinned, Page: page, PageSize: pageSize,
	})
	if err != nil {
		return nil, err
	}
	tagsMap, err := s.noteDTOTags(ctx, userID, notes)
	if err != nil {
		return nil, err
	}
	items := make([]NoteDTO, 0, len(notes))
	for i := range notes {
		items = append(items, toNoteSummaryDTO(&notes[i], tagsMap[notes[i].ID]))
	}
	return &PageResult[NoteDTO]{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// Create 新建便签（POST /notes）。
func (s *NoteService) Create(ctx context.Context, userID uint64, meta RequestMeta, in CreateNoteInput) (*NoteDTO, error) {
	title, err := normalizeNoteTitle(in.Title)
	if err != nil {
		return nil, err
	}
	if err := validateNoteContent(in.Content); err != nil {
		return nil, err
	}
	color, err := normalizeNoteColor(in.Color)
	if err != nil {
		return nil, err
	}
	tagIDs, err := s.validateTagIDs(ctx, userID, in.TagIDs)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	note := &model.Note{
		UserID:       userID,
		Title:        title,
		Content:      in.Content,
		ContentPlain: ExtractNotePlain(in.Content),
		Pinned:       in.Pinned,
		Color:        color,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Notes.Create(ctx, note); err != nil {
			return err
		}
		if len(tagIDs) > 0 {
			if err := tx.Notes.ReplaceNoteTags(ctx, note.ID, tagIDs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.create", "note", note.ID, map[string]any{"title": title})
	return s.Get(ctx, userID, note.ID)
}

// Get 获取便签详情（含完整 Markdown 内容与标签）。
func (s *NoteService) Get(ctx context.Context, userID, id uint64) (*NoteDTO, error) {
	note, err := s.store.Notes.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrNoteNotFound
		}
		return nil, err
	}
	tagsMap, err := s.noteDTOTags(ctx, userID, []model.Note{*note})
	if err != nil {
		return nil, err
	}
	tags := tagsMap[note.ID]
	if tags == nil {
		tags = []TagDTO{}
	}
	return &NoteDTO{
		ID:          note.ID,
		Title:       note.Title,
		Content:     note.Content,
		Excerpt:     noteExcerpt(note.ContentPlain),
		ContentSize: len(note.Content),
		Pinned:      note.Pinned,
		Color:       note.Color,
		Tags:        tags,
		CreatedAt:   note.CreatedAt,
		UpdatedAt:   note.UpdatedAt,
	}, nil
}

// Update 更新便签（PUT /notes/:id）；自动保存场景只传 content 即可。
func (s *NoteService) Update(ctx context.Context, userID, id uint64, meta RequestMeta, in UpdateNoteInput) (*NoteDTO, error) {
	if _, err := s.store.Notes.FindByIDForUser(ctx, userID, id); err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrNoteNotFound
		}
		return nil, err
	}
	fields := map[string]any{}
	if in.Title != nil {
		title, err := normalizeNoteTitle(*in.Title)
		if err != nil {
			return nil, err
		}
		fields["title"] = title
	}
	if in.Content != nil {
		if err := validateNoteContent(*in.Content); err != nil {
			return nil, err
		}
		fields["content"] = *in.Content
		fields["content_plain"] = ExtractNotePlain(*in.Content)
	}
	if in.Color != nil {
		color, err := normalizeNoteColor(*in.Color)
		if err != nil {
			return nil, err
		}
		fields["color"] = color
	}
	if in.Pinned != nil {
		fields["pinned"] = *in.Pinned
	}
	var tagIDs []uint64
	if in.TagIDs != nil {
		var err error
		tagIDs, err = s.validateTagIDs(ctx, userID, *in.TagIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(fields) == 0 && in.TagIDs == nil {
		return s.Get(ctx, userID, id)
	}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		if len(fields) > 0 {
			if err := tx.Notes.UpdateFields(ctx, id, fields); err != nil {
				return err
			}
		}
		if in.TagIDs != nil {
			if err := tx.Notes.ReplaceNoteTags(ctx, id, tagIDs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.update", "note", id, map[string]any{"fields": mapKeys(fields), "tags_updated": in.TagIDs != nil})
	return s.Get(ctx, userID, id)
}

// SetTags 覆盖设置便签标签（POST /notes/:id/tags）。
func (s *NoteService) SetTags(ctx context.Context, userID, id uint64, meta RequestMeta, tagIDs []uint64) ([]TagDTO, error) {
	if _, err := s.store.Notes.FindByIDForUser(ctx, userID, id); err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrNoteNotFound
		}
		return nil, err
	}
	clean, err := s.validateTagIDs(ctx, userID, tagIDs)
	if err != nil {
		return nil, err
	}
	if err := s.store.Notes.ReplaceNoteTags(ctx, id, clean); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.tags", "note", id, map[string]any{"tag_ids": clean})
	tagsMap, err := s.noteDTOTags(ctx, userID, []model.Note{{ID: id}})
	if err != nil {
		return nil, err
	}
	if tags := tagsMap[id]; tags != nil {
		return tags, nil
	}
	return []TagDTO{}, nil
}

// SetPinned 设置或切换置顶（POST /notes/:id/pin；pinned 为空表示切换）。
func (s *NoteService) SetPinned(ctx context.Context, userID, id uint64, meta RequestMeta, pinned *bool) (*NoteDTO, error) {
	note, err := s.store.Notes.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrNoteNotFound
		}
		return nil, err
	}
	target := !note.Pinned
	if pinned != nil {
		target = *pinned
	}
	if err := s.store.Notes.UpdateFields(ctx, id, map[string]any{"pinned": target}); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.pin", "note", id, map[string]any{"pinned": target})
	return s.Get(ctx, userID, id)
}

// SoftDelete 将一批便签移入回收站（DELETE /notes/:id 或 DELETE /notes）。
func (s *NoteService) SoftDelete(ctx context.Context, userID uint64, ids []uint64, meta RequestMeta) (int64, error) {
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		return 0, validationError("请选择要删除的便签")
	}
	n, err := s.store.Notes.SoftDelete(ctx, userID, ids, time.Now())
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, errs.ErrNoteNotFound
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.delete", "note", ids[0], map[string]any{"ids": ids, "count": n})
	return n, nil
}

// ListTrash 列出回收站中的便签（GET /notes/trash）。
func (s *NoteService) ListTrash(ctx context.Context, userID uint64, page, pageSize int) (*PageResult[NoteDTO], error) {
	page, pageSize = normalizePage(page, pageSize)
	notes, total, err := s.store.Notes.ListTrash(ctx, userID, page, pageSize)
	if err != nil {
		return nil, err
	}
	tagsMap, err := s.noteDTOTags(ctx, userID, notes)
	if err != nil {
		return nil, err
	}
	items := make([]NoteDTO, 0, len(notes))
	for i := range notes {
		items = append(items, toNoteSummaryDTO(&notes[i], tagsMap[notes[i].ID]))
	}
	return &PageResult[NoteDTO]{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// Restore 从回收站恢复便签（POST /notes/trash/restore）。
func (s *NoteService) Restore(ctx context.Context, userID uint64, ids []uint64, meta RequestMeta) (int64, error) {
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		return 0, validationError("请选择要恢复的便签")
	}
	n, err := s.store.Notes.Restore(ctx, userID, ids)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, errs.ErrNoteNotFound
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.restore", "note", ids[0], map[string]any{"ids": ids, "count": n})
	return n, nil
}

// Purge 彻底删除回收站中的便签（DELETE /notes/trash；ids 为空时清空回收站）。
func (s *NoteService) Purge(ctx context.Context, userID uint64, ids []uint64, meta RequestMeta) (int64, error) {
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		all, err := s.store.Notes.ListTrashedIDsForUser(ctx, userID)
		if err != nil {
			return 0, err
		}
		ids = all
	}
	if len(ids) == 0 {
		return 0, nil
	}
	var deleted int64
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		n, err := tx.Notes.HardDelete(ctx, userID, ids)
		if err != nil {
			return err
		}
		deleted = n
		if err := tx.Tags.DeleteNoteBindingsByIDs(ctx, ids); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.purge", "note", 0, map[string]any{"ids": ids, "count": deleted})
	return deleted, nil
}

// Export 导出便签为 Markdown / HTML / 打印用 HTML（PDF 由前端调用浏览器打印）。
func (s *NoteService) Export(ctx context.Context, userID, id uint64, format string) (*NoteExportResult, error) {
	note, err := s.store.Notes.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrNoteNotFound
		}
		return nil, err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "md"
	}
	title := strings.TrimSpace(note.Title)
	if title == "" {
		title = "无标题便签"
	}
	safeName := sanitizeExportFileName(title)
	switch format {
	case "md", "markdown":
		body := note.Content
		if strings.TrimSpace(note.Title) != "" {
			heading := "# " + note.Title
			if strings.HasPrefix(strings.TrimLeft(body, " \t\r\n"), "# ") || strings.HasPrefix(strings.TrimLeft(body, " \t\r\n"), "#\n") {
				body = note.Content
			} else {
				body = heading + "\n\n" + note.Content
			}
		}
		return &NoteExportResult{Format: "md", Filename: safeName + ".md", MimeType: "text/markdown; charset=utf-8", Content: body}, nil
	case "html":
		return &NoteExportResult{Format: "html", Filename: safeName + ".html", MimeType: "text/html; charset=utf-8", Content: renderNoteHTML(title, note.Content, false)}, nil
	case "pdf":
		return &NoteExportResult{Format: "pdf", Filename: safeName + ".pdf", MimeType: "text/html; charset=utf-8", Content: renderNoteHTML(title, note.Content, true)}, nil
	default:
		return nil, validationError("导出格式仅支持 md / html / pdf")
	}
}

func sanitizeExportFileName(name string) string {
	name = strings.TrimSpace(name)
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", "\n", " ", "\r", " ", "\t", " ")
	name = replacer.Replace(name)
	name = truncateRunes(strings.Trim(name, ". "), 80)
	if name == "" {
		name = "便签"
	}
	return name
}

// ---------- 便签附件 ----------

// attachmentURL 生成便签附件的稳定签名访问地址。
func (s *NoteService) attachmentURL(userID, fileID uint64) string {
	if s.signer == nil {
		return fmt.Sprintf("/api/v1/notes/attachments/%d", fileID)
	}
	sig := s.signer.SignNoteAttachment(userID, fileID)
	return fmt.Sprintf("/api/v1/notes/attachments/%d?uid=%d&sig=%s", fileID, userID, sig)
}

// VerifyAttachmentSignature 校验便签附件访问签名。
func (s *NoteService) VerifyAttachmentSignature(userID, fileID uint64, sig string) bool {
	if s.signer == nil {
		return false
	}
	return s.signer.VerifyNoteAttachment(userID, fileID, sig)
}

func cleanAttachmentName(raw string) (string, error) {
	name := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		name = name[idx+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" || name == "." || name == ".." {
		return "", validationError("附件文件名非法")
	}
	if runeLen(name) > 200 {
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		name = truncateRunes(base, 180) + truncateRunes(ext, 20)
	}
	return name, nil
}

func (s *NoteService) ensureAttachmentDir(ctx context.Context, tx *repository.Store, userID uint64, policyID uint64) (*model.File, error) {
	dir, err := tx.Files.FindSystemFolder(ctx, userID, noteAttachmentDirName)
	if err == nil {
		return dir, nil
	}
	if !repository.IsNotFound(err) {
		return nil, err
	}
	now := time.Now()
	dir = &model.File{
		UserID:    userID,
		PolicyID:  policyID,
		ParentID:  0,
		Name:      noteAttachmentDirName,
		Kind:      model.FileKindDir,
		IsSystem:  true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := tx.Files.Create(ctx, dir); err != nil {
		return nil, err
	}
	return dir, nil
}

// SaveAttachment 保存便签附件到用户根目录下的系统文件夹「便签附件」，并返回稳定签名 URL。
// 附件计入用户存储配额，与普通文件共用去重对象存储。
func (s *NoteService) SaveAttachment(ctx context.Context, userID uint64, meta RequestMeta, rawName string, declaredSize int64, r io.Reader) (*NoteAttachmentDTO, error) {
	name, err := cleanAttachmentName(rawName)
	if err != nil {
		return nil, err
	}
	if declaredSize > maxNoteAttachmentBytes {
		return nil, errs.WithMessage(errs.ErrFileTooLarge, "便签附件不能超过 50 MiB")
	}
	user, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	if declaredSize < 0 {
		declaredSize = 0
	}
	policy, err := s.files.resolveUploadPolicy(ctx, user, 0, nil, declaredSize)
	if err != nil {
		return nil, err
	}
	driver, _, err := s.files.driverForPolicy(ctx, s.store, policy.ID)
	if err != nil {
		return nil, err
	}
	// 流式写入临时文件并计算 sha256（避免大附件占满内存）
	tmpDir := filepath.Join(s.cfg.tempDir, "note-attachments")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建便签附件临时目录: %w", err)
	}
	tmp, err := os.CreateTemp(tmpDir, "att-*")
	if err != nil {
		return nil, fmt.Errorf("创建便签附件临时文件: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, maxNoteAttachmentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取上传附件: %w", err)
	}
	if written > maxNoteAttachmentBytes {
		return nil, errs.WithMessage(errs.ErrFileTooLarge, "便签附件不能超过 50 MiB")
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	hashHex := hex.EncodeToString(hasher.Sum(nil))
	if err := requireQuota(ctx, s.store, userID, policy.ID, written); err != nil {
		return nil, err
	}
	// 采样文件头识别 MIME
	head := make([]byte, 512)
	n, _ := io.ReadFull(tmp, head)
	head = head[:n]
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	mimeType := detectMimeType(name, head)
	if mimeType == "" || mimeType == "application/octet-stream" {
		if byExt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); byExt != "" {
			mimeType = byExt
		}
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if i := strings.Index(mimeType, ";"); i >= 0 {
		mimeType = strings.TrimSpace(mimeType[:i])
	}

	newObject := false
	objectKey := ""
	if ref, refErr := s.store.Files.FindObjectRef(ctx, policy.ID, hashHex, written); refErr == nil && ref.ObjectKey != "" {
		if info, statErr := driver.Stat(ctx, ref.ObjectKey); statErr == nil && info.Size == written {
			objectKey = ref.ObjectKey
		}
	}
	if objectKey == "" {
		objectKey = storage.ObjectKeyWithExt(policy.ID, hashHex, storage.ExtFromFileName(name))
		if err := driver.Put(ctx, objectKey, tmp, written); err != nil {
			return nil, fmt.Errorf("写入便签附件对象: %w", err)
		}
		newObject = true
	}

	var fileID uint64
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		dir, err := s.ensureAttachmentDir(ctx, tx, userID, policy.ID)
		if err != nil {
			return err
		}
		finalName, err := resolveAvailableName(ctx, tx, userID, dir.ID, name, model.FileKindFile, nil)
		if err != nil {
			return err
		}
		if err := consumeQuota(ctx, tx, userID, policy.ID, written); err != nil {
			return err
		}
		now := time.Now()
		hashCopy := hashHex
		f := &model.File{
			UserID:         userID,
			PolicyID:       policy.ID,
			ParentID:       dir.ID,
			Name:           finalName,
			Kind:           model.FileKindFile,
			Size:           written,
			SHA256:         &hashCopy,
			ObjectKey:      objectKey,
			MimeType:       mimeType,
			Extension:      fileExtension(finalName),
			CreatedAt:      now,
			UpdatedAt:      now,
			LastAccessedAt: &now,
		}
		if err := tx.Files.Create(ctx, f); err != nil {
			return err
		}
		fileID = f.ID
		// 回填最终文件名供 URL 使用
		name = finalName
		return nil
	})
	if err != nil {
		if newObject {
			_ = driver.Delete(ctx, []string{objectKey})
		}
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "note.attachment", "file", fileID, map[string]any{"name": name, "size": written})
	url := s.attachmentURL(userID, fileID)
	previewKind := PreviewKindFor(name, mimeType)
	isImage := previewKind == PreviewKindImage
	md := fmt.Sprintf("[%s](%s)", name, url)
	if isImage {
		md = fmt.Sprintf("![%s](%s)", name, url)
	}
	return &NoteAttachmentDTO{
		ID: fileID, Name: name, Size: written, MimeType: mimeType, URL: url, Markdown: md, IsImage: isImage,
	}, nil
}

// PrepareAttachment 校验附件归属（必须位于当前用户的「便签附件」系统目录），返回下载信息与预览类型。
func (s *NoteService) PrepareAttachment(ctx context.Context, userID, fileID uint64) (*DownloadInfo, string, error) {
	f, err := s.store.Files.FindByIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, "", errs.ErrFileNotFound
		}
		return nil, "", err
	}
	if f.Kind != model.FileKindFile || f.ObjectKey == "" {
		return nil, "", errs.ErrFileNotFound
	}
	parent, err := s.store.Files.FindByIDForUser(ctx, userID, f.ParentID)
	if err != nil || parent.Kind != model.FileKindDir || !parent.IsSystem || parent.Name != noteAttachmentDirName || parent.ParentID != 0 {
		return nil, "", errs.ErrFileNotFound
	}
	driver, policy, err := s.files.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, "", err
	}
	kind := PreviewKindFor(f.Name, f.MimeType)
	return &DownloadInfo{File: f, Driver: driver, Policy: policy}, kind, nil
}

// ---------- 便签引用网盘文件（参考 Nextcloud：从网盘选择文件插入便签） ----------

// noteFileURL 生成便签引用网盘文件的稳定签名访问地址。
func (s *NoteService) noteFileURL(userID, fileID uint64) string {
	if s.signer == nil {
		return fmt.Sprintf("/api/v1/notes/files/%d", fileID)
	}
	sig := s.signer.SignNoteFile(userID, fileID)
	return fmt.Sprintf("/api/v1/notes/files/%d?uid=%d&sig=%s", fileID, userID, sig)
}

// VerifyNoteFileSignature 校验便签引用网盘文件的访问签名。
func (s *NoteService) VerifyNoteFileSignature(userID, fileID uint64, sig string) bool {
	if s.signer == nil {
		return false
	}
	return s.signer.VerifyNoteFile(userID, fileID, sig)
}

// escapeMarkdownLabel 转义 Markdown 链接文本中的方括号与反斜杠，避免文件名破坏链接语法。
func escapeMarkdownLabel(name string) string {
	name = strings.NewReplacer("\r", " ", "\n", " ").Replace(name)
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(name)
}

func (s *NoteService) noteFileRefDTO(userID uint64, f *model.File) NoteFileRefDTO {
	kind := PreviewKindFor(f.Name, f.MimeType)
	isImage := kind == PreviewKindImage
	url := s.noteFileURL(userID, f.ID)
	label := escapeMarkdownLabel(f.Name)
	md := fmt.Sprintf("[%s](%s)", label, url)
	if isImage {
		md = fmt.Sprintf("![%s](%s)", label, url)
	}
	return NoteFileRefDTO{
		ID: f.ID, Name: f.Name, Size: f.Size, MimeType: f.MimeType, Kind: kind,
		URL: url, Markdown: md, IsImage: isImage,
	}
}

// InsertFileRefs 为选中的网盘文件生成可插入便签的 Markdown 片段（图片内联 / 其他文件为下载链接）。
// 仅允许引入当前用户拥有的普通文件；文件夹与隐私空间内的文件（含已解锁时）不允许引入，
// 避免稳定签名 URL 绕过隐私门禁。
func (s *NoteService) InsertFileRefs(ctx context.Context, userID uint64, rawIDs []uint64) ([]NoteFileRefDTO, error) {
	ids := dedupeIDs(rawIDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要插入的文件")
	}
	if len(ids) > maxNoteFileRefs {
		return nil, validationError(fmt.Sprintf("一次最多插入 %d 个文件", maxNoteFileRefs))
	}
	var checker *PrivacyChecker
	if s.files != nil {
		var cerr error
		if checker, cerr = s.files.privacyChecker(ctx, userID); cerr != nil {
			return nil, cerr
		}
	}
	files, err := s.store.Files.ListByIDsForUser(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint64]model.File, len(files))
	for _, f := range files {
		byID[f.ID] = f
	}
	items := make([]NoteFileRefDTO, 0, len(ids))
	for _, id := range ids {
		f, ok := byID[id]
		if !ok {
			return nil, errs.ErrFileNotFound
		}
		if f.Kind != model.FileKindFile || f.ObjectKey == "" {
			return nil, validationError("文件夹不支持插入便签，请选择文件")
		}
		if checker != nil && checker.InSubtree(ctx, id) {
			return nil, validationError("隐私空间中的文件不支持插入便签")
		}
		items = append(items, s.noteFileRefDTO(userID, &f))
	}
	return items, nil
}

// ListFileRefs 返回便签中已引用网盘文件的元数据（用于编辑区附件栏）。
// 已删除、非文件或位于隐私空间内的文件会被静默跳过，不因个别失效引用影响整条便签展示。
func (s *NoteService) ListFileRefs(ctx context.Context, userID uint64, rawIDs []uint64) ([]NoteFileRefDTO, error) {
	ids := dedupeIDs(rawIDs)
	items := make([]NoteFileRefDTO, 0, len(ids))
	if len(ids) == 0 {
		return items, nil
	}
	if len(ids) > maxNoteFileRefQuery {
		ids = ids[:maxNoteFileRefQuery]
	}
	var checker *PrivacyChecker
	if s.files != nil {
		var cerr error
		if checker, cerr = s.files.privacyChecker(ctx, userID); cerr != nil {
			return nil, cerr
		}
	}
	files, err := s.store.Files.ListByIDsForUser(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint64]model.File, len(files))
	for _, f := range files {
		byID[f.ID] = f
	}
	for _, id := range ids {
		f, ok := byID[id]
		if !ok || f.Kind != model.FileKindFile || f.ObjectKey == "" {
			continue
		}
		if checker != nil && checker.InSubtree(ctx, id) {
			continue
		}
		items = append(items, s.noteFileRefDTO(userID, &f))
	}
	return items, nil
}

// PrepareNoteFile 校验便签引用网盘文件的访问权限（归属、隐私空间门禁）并返回下载信息与预览类型。
func (s *NoteService) PrepareNoteFile(ctx context.Context, userID, fileID uint64) (*DownloadInfo, string, error) {
	info, err := s.files.PrepareDownload(ctx, userID, fileID)
	if err != nil {
		return nil, "", err
	}
	kind := PreviewKindFor(info.File.Name, info.File.MimeType)
	return info, kind, nil
}

// ---------- 简易 Markdown → HTML（导出用，输出前做 HTML 转义） ----------

var (
	reInlineCode = regexp.MustCompile("`([^`]+)`")
	reInlineImg  = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)\)`)
	reInlineLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	reInlineBold = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reInlineEm   = regexp.MustCompile(`\*([^*]+)\*`)
	reInlineDel  = regexp.MustCompile(`~~([^~]+)~~`)
)

func safeHref(raw string) string {
	u := html.UnescapeString(raw)
	lower := strings.ToLower(strings.TrimSpace(u))
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "/") || strings.HasPrefix(lower, "#") {
		return html.EscapeString(strings.TrimSpace(u))
	}
	return "#"
}

func renderInlineMarkdown(line string) string {
	// 先保护行内代码，避免其中的符号被当作强调语法处理
	codes := make([]string, 0, 4)
	line = reInlineCode.ReplaceAllStringFunc(line, func(m string) string {
		inner := strings.Trim(m, "`")
		codes = append(codes, "<code>"+html.EscapeString(inner)+"</code>")
		return fmt.Sprintf("\x00CODE%d\x00", len(codes)-1)
	})
	escaped := html.EscapeString(line)
	escaped = reInlineImg.ReplaceAllString(escaped, `<img src="$2" alt="$1" loading="lazy">`)
	escaped = reInlineLink.ReplaceAllStringFunc(escaped, func(m string) string {
		parts := reInlineLink.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		return fmt.Sprintf(`<a href="%s" target="_blank" rel="noopener noreferrer">%s</a>`, safeHref(parts[2]), parts[1])
	})
	escaped = reInlineBold.ReplaceAllString(escaped, "<strong>$1</strong>")
	escaped = reInlineEm.ReplaceAllString(escaped, "<em>$1</em>")
	escaped = reInlineDel.ReplaceAllString(escaped, "<del>$1</del>")
	for i, code := range codes {
		escaped = strings.ReplaceAll(escaped, fmt.Sprintf("\x00CODE%d\x00", i), code)
	}
	return escaped
}

func renderNoteHTML(title, markdown string, forPrint bool) string {
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	inCode := false
	codeLang := ""
	codeBuf := []string{}
	listType := "" // "ul" | "ol"
	closeList := func() {
		if listType != "" {
			b.WriteString("</" + listType + ">\n")
			listType = ""
		}
	}
	flushCode := func() {
		if !inCode {
			return
		}
		cls := ""
		if codeLang != "" {
			cls = ` class="language-` + html.EscapeString(codeLang) + `"`
		}
		b.WriteString("<pre><code" + cls + ">" + html.EscapeString(strings.Join(codeBuf, "\n")) + "</code></pre>\n")
		inCode = false
		codeBuf = codeBuf[:0]
		codeLang = ""
	}
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") {
			if inCode {
				flushCode()
			} else {
				closeList()
				inCode = true
				codeLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			}
			continue
		}
		if inCode {
			codeBuf = append(codeBuf, raw)
			continue
		}
		if trimmed == "" {
			closeList()
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			level := 0
			for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
				level++
			}
			if level > 0 && (level == len(trimmed) || trimmed[level] == ' ') {
				closeList()
				content := strings.TrimSpace(trimmed[level:])
				b.WriteString(fmt.Sprintf("<h%d>%s</h%d>\n", level, renderInlineMarkdown(content), level))
				continue
			}
		}
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			closeList()
			b.WriteString("<hr>\n")
			continue
		}
		if strings.HasPrefix(trimmed, "> ") || trimmed == ">" {
			closeList()
			content := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			b.WriteString("<blockquote><p>" + renderInlineMarkdown(content) + "</p></blockquote>\n")
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			if listType != "ul" {
				closeList()
				b.WriteString("<ul>\n")
				listType = "ul"
			}
			item := strings.TrimSpace(trimmed[2:])
			if strings.HasPrefix(item, "[ ] ") {
				item = "☐ " + item[4:]
			} else if strings.HasPrefix(strings.ToLower(item), "[x] ") {
				item = "☑ " + item[4:]
			}
			b.WriteString("<li>" + renderInlineMarkdown(item) + "</li>\n")
			continue
		}
		if idx := strings.Index(trimmed, ". "); idx > 0 && idx <= 3 {
			numPart := trimmed[:idx]
			isNum := true
			for _, r := range numPart {
				if r < '0' || r > '9' {
					isNum = false
					break
				}
			}
			if isNum {
				if listType != "ol" {
					closeList()
					b.WriteString("<ol>\n")
					listType = "ol"
				}
				b.WriteString("<li>" + renderInlineMarkdown(strings.TrimSpace(trimmed[idx+2:])) + "</li>\n")
				continue
			}
		}
		closeList()
		b.WriteString("<p>" + renderInlineMarkdown(trimmed) + "</p>\n")
	}
	flushCode()
	closeList()

	body := b.String()
	titleEsc := html.EscapeString(title)
	printCSS := ""
	if forPrint {
		printCSS = `
@media print {
  body { margin: 0; }
  .note-doc { max-width: none; padding: 0; }
}
body { background: #fff; }`
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
* { box-sizing: border-box; }
body { margin: 0; padding: 32px 24px; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif; color: #1f2328; line-height: 1.75; background: #f6f8fa; }
.note-doc { max-width: 820px; margin: 0 auto; padding: 40px 48px; background: #fff; border-radius: 12px; box-shadow: 0 2px 12px rgba(15,23,42,.08); }
h1, h2, h3, h4, h5, h6 { margin: 1.4em 0 .6em; line-height: 1.35; font-weight: 600; }
h1 { font-size: 2em; border-bottom: 1px solid #eaecef; padding-bottom: .3em; }
h2 { font-size: 1.5em; border-bottom: 1px solid #eaecef; padding-bottom: .3em; }
p { margin: .8em 0; }
a { color: #0969da; text-decoration: none; }
a:hover { text-decoration: underline; }
code { padding: .15em .4em; background: rgba(175,184,193,.2); border-radius: 4px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .9em; }
pre { padding: 16px; overflow: auto; background: #f6f8fa; border-radius: 8px; }
pre code { padding: 0; background: none; }
blockquote { margin: .8em 0; padding: .4em 1em; color: #57606a; border-left: 4px solid #d0d7de; background: #f6f8fa; border-radius: 0 6px 6px 0; }
img { max-width: 100%%; border-radius: 6px; }
ul, ol { padding-left: 2em; }
hr { border: 0; border-top: 1px solid #d0d7de; margin: 1.5em 0; }
.note-title { margin-top: 0; padding-bottom: .4em; border-bottom: 1px solid #eaecef; }
%s
</style>
</head>
<body>
<article class="note-doc">
<h1 class="note-title">%s</h1>
%s
</article>
</body>
</html>
`, titleEsc, printCSS, titleEsc, body)
}
