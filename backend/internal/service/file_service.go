package service

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	"panlite/internal/pkg/cryptoutil"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
	"panlite/internal/task"
)

const (
	defaultPageSize     = 50
	maxPageSize         = 200
	maxRemarkRunes      = 2000
	maxFolderDepthGuard = 500
)

// FileDTO 是文件 / 文件夹对外展示结构。
type FileDTO struct {
	ID        uint64 `json:"id"`
	ParentID  uint64 `json:"parent_id"`
	PolicyID  uint64 `json:"policy_id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	MimeType  string `json:"mime_type"`
	Extension string `json:"extension"`
	// HasThumbnail 表示该文件是否已有可用缩略图 / 封面（图片缩略图；后续视频封面也复用此标记）。
	HasThumbnail bool `json:"has_thumbnail"`
	// ThumbnailStatus 缩略图 / 封面生成状态：空串无 / pending 生成中 / ready 就绪 / failed 失败。
	ThumbnailStatus string `json:"thumbnail_status"`
	// ThumbnailKind 缩略图 / 封面类别：image 图片、video 视频（预留后期视频封面），其余为空。
	ThumbnailKind   string     `json:"thumbnail_kind"`
	Remark          string     `json:"remark"`
	CoverFileID     *uint64    `json:"cover_file_id"`
	IsStarred       bool       `json:"is_starred"`
	IsSystem        bool       `json:"is_system"`
	DeletedAt       *time.Time `json:"deleted_at"`
	TrashedParentID *uint64    `json:"trashed_parent_id"`
	LastAccessedAt  *time.Time `json:"last_accessed_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	// Tags 为文件绑定的用户标签（始终为数组，未绑定为空数组）。
	Tags []TagDTO `json:"tags"`
	// IsPrivacy 表示该文件夹自身是隐私空间门禁；PrivacyLocked 表示当前处于锁定状态。
	IsPrivacy     bool `json:"is_privacy"`
	PrivacyLocked bool `json:"privacy_locked"`
}

// FileItem 是列表 / 最近 / 收藏 / 标签筛选 / 搜索结果的条目：
// 在文件 DTO 基础上可附带所在位置的父级面包屑（跨目录视图使用）。
type FileItem struct {
	FileDTO
	Breadcrumbs []BreadcrumbDTO `json:"breadcrumbs,omitempty"`
}

// BreadcrumbDTO 是路径面包屑节点。
type BreadcrumbDTO struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
}

// FileListResult 是文件列表 / 跨目录视图响应：统一分页结构 + 当前目录面包屑。
type FileListResult struct {
	PageResult[FileItem]
	Breadcrumbs []BreadcrumbDTO `json:"breadcrumbs"`
	Parent      *FileDTO        `json:"parent"`
	Keyword     string          `json:"keyword,omitempty"`
	// PrivacyRootID 当前目录位于已解锁隐私空间子树内时返回该隐私空间根目录 id（供前端「手动上锁」），否则为 0。
	PrivacyRootID uint64 `json:"privacy_root_id,omitempty"`
}

// FileDetail 是文件详情响应。
type FileDetail struct {
	FileDTO
	Breadcrumbs []BreadcrumbDTO `json:"breadcrumbs"`
}

// FileBatchResult 是批量操作（移动 / 复制 / 恢复）返回的顶层节点。
type FileBatchResult struct {
	Items []FileDTO `json:"items"`
}

// DeleteResult 是批量软删除结果。
type DeleteResult struct {
	Deleted int `json:"deleted"`
}

// CreateFolderInput 是 POST /files/folder 输入。
type CreateFolderInput struct {
	ParentID uint64
	Name     string
}

// UpdateFileInput 是 PATCH /files/:id 输入（nil 表示不修改）。
type UpdateFileInput struct {
	Name        *string
	Remark      *string
	CoverFileID *uint64
	IsStarred   *bool
}

// BatchTargetInput 是批量移动 / 复制输入。
type BatchTargetInput struct {
	IDs            []uint64
	TargetParentID uint64
}

// FileListInput 是 GET /files 查询参数。
type FileListInput struct {
	ParentID uint64
	TagID    uint64
	Kind     string
	Keyword  string
	Sort     string
	Order    string
	Page     int
	PageSize int
}

// FileService 负责 VFS 元数据、目录 CRUD、列表 / 树、移动 / 复制（纯元数据）、
// 回收站（引用计数释放物理对象）、下载 / ZIP 与后台清理任务（docs/06）。
type FileService struct {
	cfg      *config.Config
	store    *repository.Store
	settings *SettingService
	cipher   *cryptoutil.Cipher // 存储策略敏感字段解密（未配置 master_key 时为 nil）
	logger   *slog.Logger
	drivers  *driverManager
	pool     *task.Pool
	signer   *auth.ResourceSigner
	privacy  *PrivacyService

	// thumbRefreshMu 串行化后台「刷新缺失缩略图」操作，避免并发点击重复入队任务。
	thumbRefreshMu sync.Mutex
}

// SetPrivacyService 注入隐私空间服务（门禁校验与列表过滤）。
func (s *FileService) SetPrivacyService(p *PrivacyService) {
	s.privacy = p
}

// privacyChecker 返回当前请求上下文的隐私检查器；未启用时返回 nil。
func (s *FileService) privacyChecker(ctx context.Context, userID uint64) (*PrivacyChecker, error) {
	if s.privacy == nil {
		return nil, nil
	}
	return s.privacy.Checker(ctx, userID)
}

// SetResourceSigner 注入浏览器原生预览资源的签名器（预览）。
func (s *FileService) SetResourceSigner(signer *auth.ResourceSigner) {
	s.signer = signer
}

// SetTaskPool 注入后台任务池（异步打包 / 周期任务入队使用）。
func (s *FileService) SetTaskPool(p *task.Pool) {
	s.pool = p
}

// NewFileService 创建文件服务。
func NewFileService(cfg *config.Config, store *repository.Store, settings *SettingService, cipher *cryptoutil.Cipher, logger *slog.Logger) *FileService {
	if logger == nil {
		logger = slog.Default()
	}
	return &FileService{
		cfg:      cfg,
		store:    store,
		settings: settings,
		cipher:   cipher,
		logger:   logger,
		drivers:  newDriverManager(store),
	}
}

func (s *FileService) uploadCfg() *configForUpload {
	return &configForUpload{ChunkSizeMB: s.cfg.Upload.ChunkSizeMB, MaxFileSizeGB: s.cfg.Upload.MaxFileSizeGB}
}

// toFileDTO 将模型转换为 DTO。
// fileThumbnailStatus 返回对外展示的缩略图状态（兼容旧数据：有对象键即视为就绪）。
func fileThumbnailStatus(f *model.File) string {
	if f.ThumbnailKey != "" {
		return model.ThumbnailStatusReady
	}
	if f.ThumbnailStatus == model.ThumbnailStatusPending || f.ThumbnailStatus == model.ThumbnailStatusFailed {
		return f.ThumbnailStatus
	}
	return model.ThumbnailStatusNone
}

func toFileDTO(f *model.File) FileDTO {
	dto := FileDTO{
		ID:              f.ID,
		ParentID:        f.ParentID,
		PolicyID:        f.PolicyID,
		Name:            f.Name,
		Kind:            f.Kind,
		Size:            f.Size,
		MimeType:        f.MimeType,
		Extension:       f.Extension,
		HasThumbnail:    f.ThumbnailKey != "",
		ThumbnailStatus: fileThumbnailStatus(f),
		ThumbnailKind:   ThumbnailKindFor(f.Name, f.MimeType),
		CoverFileID:     f.CoverFileID,
		IsStarred:       f.IsStarred,
		IsSystem:        f.IsSystem,
		TrashedParentID: f.TrashedParentID,
		LastAccessedAt:  f.LastAccessedAt,
		CreatedAt:       f.CreatedAt,
		UpdatedAt:       f.UpdatedAt,
	}
	if f.SHA256 != nil {
		dto.SHA256 = *f.SHA256
	}
	if f.Remark != nil {
		dto.Remark = *f.Remark
	}
	if f.DeletedAt.Valid {
		t := f.DeletedAt.Time
		dto.DeletedAt = &t
	}
	dto.Tags = []TagDTO{}
	return dto
}

func toFileDTOs(list []model.File) []FileDTO {
	out := make([]FileDTO, 0, len(list))
	for i := range list {
		out = append(out, toFileDTO(&list[i]))
	}
	return out
}

func toFileItems(list []model.File) []FileItem {
	out := make([]FileItem, 0, len(list))
	for i := range list {
		out = append(out, FileItem{FileDTO: toFileDTO(&list[i])})
	}
	return out
}

// resolveParent 校验父目录：0 表示根；否则必须是属于该用户的未删除文件夹。
func (s *FileService) resolveParent(ctx context.Context, store *repository.Store, userID, parentID uint64) (*model.File, error) {
	if parentID == 0 {
		return nil, nil
	}
	parent, err := store.Files.FindByIDForUser(ctx, userID, parentID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if parent.Kind != model.FileKindDir {
		return nil, errInvalidParent
	}
	return parent, nil
}

var errInvalidParent = errs.New(errs.CodeInvalidTarget, 400, "父目录不是文件夹")

// buildBreadcrumbs 从 parent 向上回溯，返回自顶向下（不含 root）的面包屑。
func (s *FileService) buildBreadcrumbs(ctx context.Context, store *repository.Store, userID uint64, parent *model.File) ([]BreadcrumbDTO, error) {
	out := []BreadcrumbDTO{}
	cur := parent
	for depth := 0; cur != nil && depth < maxFolderDepthGuard; depth++ {
		out = append(out, BreadcrumbDTO{ID: cur.ID, Name: cur.Name})
		if cur.ParentID == 0 {
			break
		}
		next, err := store.Files.FindByIDForUser(ctx, userID, cur.ParentID)
		if err != nil {
			if repository.IsNotFound(err) {
				break
			}
			return nil, err
		}
		cur = next
	}
	// 反转
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (s *FileService) breadcrumbsFor(ctx context.Context, store *repository.Store, f *model.File) ([]BreadcrumbDTO, error) {
	if f.ParentID == 0 {
		return []BreadcrumbDTO{}, nil
	}
	parent, err := store.Files.FindByIDForUser(ctx, f.UserID, f.ParentID)
	if err != nil {
		if repository.IsNotFound(err) {
			return []BreadcrumbDTO{}, nil
		}
		return nil, err
	}
	return s.buildBreadcrumbs(ctx, store, f.UserID, parent)
}

func normalizePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

var allowedSortFields = map[string]struct{}{
	"name": {}, "size": {}, "updated_at": {}, "created_at": {}, "last_accessed_at": {},
}

// List 分页列出目录内容（目录优先排序），并返回面包屑与当前父目录信息。
// 传入 tag_id 时切换为跨目录的标签筛选视图（不区分目录，返回全部已绑定该标签的节点）。
func (s *FileService) List(ctx context.Context, userID uint64, in FileListInput) (*FileListResult, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "" && kind != model.FileKindDir && kind != model.FileKindFile {
		return nil, validationError("kind 仅支持 dir / file")
	}
	sortField := strings.ToLower(strings.TrimSpace(in.Sort))
	if sortField == "" {
		sortField = "name"
	}
	if in.TagID > 0 {
		// 标签筛选视图默认按更新时间倒序
		if strings.TrimSpace(in.Sort) == "" {
			sortField = "updated_at"
		}
	}
	if _, ok := allowedSortFields[sortField]; !ok {
		return nil, validationError("sort 仅支持 name / size / updated_at / created_at / last_accessed_at")
	}
	order := strings.ToLower(strings.TrimSpace(in.Order))
	if order == "" {
		if in.TagID > 0 {
			order = "desc"
		} else {
			order = "asc"
		}
	}
	if order != "asc" && order != "desc" {
		return nil, validationError("order 仅支持 asc / desc")
	}
	page, pageSize := normalizePage(in.Page, in.PageSize)
	checker, err := s.privacyChecker(ctx, userID)
	if err != nil {
		return nil, err
	}

	if in.TagID > 0 {
		if _, err := s.store.Tags.FindByIDForUser(ctx, userID, in.TagID); err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrTagNotFound
			}
			return nil, err
		}
		list, total, err := s.store.Files.ListGlobal(ctx, repository.GlobalFileQuery{
			UserID: userID, TagID: in.TagID, Kind: kind, Keyword: in.Keyword,
			Sort: sortField, Order: order, Page: page, PageSize: pageSize,
		})
		if err != nil {
			return nil, err
		}
		if checker != nil {
			before := len(list)
			list = checker.FilterGlobal(ctx, list)
			total -= int64(before - len(list))
			if total < 0 {
				total = 0
			}
		}
		items := toFileItems(list)
		if err := s.hydrateItems(ctx, s.store, userID, items, true); err != nil {
			return nil, err
		}
		return &FileListResult{
			PageResult:  PageResult[FileItem]{Items: items, Total: total, Page: page, PageSize: pageSize},
			Breadcrumbs: []BreadcrumbDTO{},
		}, nil
	}

	if checker != nil {
		if err := checker.EnsureParent(ctx, in.ParentID); err != nil {
			return nil, err
		}
	}
	parent, err := s.resolveParent(ctx, s.store, userID, in.ParentID)
	if err != nil {
		return nil, err
	}
	list, total, err := s.store.Files.ListChildren(ctx, repository.FileListQuery{
		UserID: userID, ParentID: in.ParentID, Kind: kind, Keyword: in.Keyword,
		Sort: sortField, Order: order, Page: page, PageSize: pageSize,
	})
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := s.buildBreadcrumbs(ctx, s.store, userID, parent)
	if err != nil {
		return nil, err
	}
	lockedRoots := map[uint64]bool{}
	if checker != nil {
		before := len(list)
		filtered, locked := checker.FilterChildren(ctx, list, in.Keyword)
		lockedRoots = locked
		list = filtered
		total -= int64(before - len(filtered))
		if total < 0 {
			total = 0
		}
	}
	items := toFileItems(list)
	if checker != nil {
		for i := range items {
			if _, ok := checker.recs[items[i].ID]; ok {
				items[i].IsPrivacy = true
				items[i].PrivacyLocked = lockedRoots[items[i].ID]
			}
		}
	}
	if err := s.hydrateItems(ctx, s.store, userID, items, false); err != nil {
		return nil, err
	}
	// 打开子目录时更新该目录最近访问时间（供「最近使用」）
	if parent != nil {
		if at, err := s.touchAccessed(ctx, parent.ID); err == nil {
			parent.LastAccessedAt = &at
		}
	}
	result := &FileListResult{
		PageResult:  PageResult[FileItem]{Items: items, Total: total, Page: page, PageSize: pageSize},
		Breadcrumbs: breadcrumbs,
	}
	if parent != nil {
		dto := toFileDTO(parent)
		if checker != nil {
			if _, ok := checker.recs[parent.ID]; ok {
				dto.IsPrivacy = true
				dto.PrivacyLocked = false
			}
		}
		if err := s.hydrateTags(ctx, s.store, userID, &dto); err != nil {
			return nil, err
		}
		result.Parent = &dto
		if checker != nil {
			if st, err := checker.stateFor(ctx, parent.ID); err == nil && st.InSubtree {
				result.PrivacyRootID = st.RootID
			}
		}
	}
	return result, nil
}

// Tree 目录树懒加载：返回指定目录下的子文件夹列表。
func (s *FileService) Tree(ctx context.Context, userID, parentID uint64) ([]FileDTO, error) {
	if _, err := s.resolveParent(ctx, s.store, userID, parentID); err != nil {
		return nil, err
	}
	checker, err := s.privacyChecker(ctx, userID)
	if err != nil {
		return nil, err
	}
	if checker != nil {
		if err := checker.EnsureParent(ctx, parentID); err != nil {
			return nil, err
		}
	}
	dirs, err := s.store.Files.ListChildDirs(ctx, userID, parentID)
	if err != nil {
		return nil, err
	}
	dtos := toFileDTOs(dirs)
	if checker != nil {
		locked := map[uint64]bool{}
		for i := range dtos {
			st, err := checker.stateFor(ctx, dtos[i].ID)
			if err != nil {
				continue
			}
			if st.IsRoot {
				dtos[i].IsPrivacy = true
				dtos[i].PrivacyLocked = !st.Unlocked
				locked[dtos[i].ID] = true
			}
		}
		filtered := make([]FileDTO, 0, len(dtos))
		for i := range dtos {
			inSub, isRoot, unlocked := checker.StateFor(ctx, dtos[i].ID)
			if inSub && !isRoot && !unlocked {
				continue
			}
			filtered = append(filtered, dtos[i])
		}
		_ = locked
		dtos = filtered
	}
	return dtos, nil
}

// Get 返回文件 / 文件夹详情与祖先面包屑。
func (s *FileService) Get(ctx context.Context, userID, id uint64) (*FileDetail, error) {
	checker, err := s.privacyChecker(ctx, userID)
	if err != nil {
		return nil, err
	}
	if checker != nil {
		if err := checker.EnsureNode(ctx, id); err != nil {
			return nil, err
		}
	}
	// Get 打开文件详情，同样需要门禁授权（隐私根自身在未解锁时也返回 70001）
	f, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	breadcrumbs, err := s.breadcrumbsFor(ctx, s.store, f)
	if err != nil {
		return nil, err
	}
	// 查看详情视为一次访问（供「最近使用」排序）
	if at, err := s.touchAccessed(ctx, f.ID); err == nil {
		f.LastAccessedAt = &at
	}
	dto := toFileDTO(f)
	if checker != nil {
		if _, ok := checker.recs[f.ID]; ok {
			dto.IsPrivacy = true
			dto.PrivacyLocked = false
		}
	}
	if err := s.hydrateTags(ctx, s.store, userID, &dto); err != nil {
		return nil, err
	}
	return &FileDetail{FileDTO: dto, Breadcrumbs: breadcrumbs}, nil
}

// CreateFolder 新建文件夹（纯元数据，不产生物理对象）。
func (s *FileService) CreateFolder(ctx context.Context, userID uint64, meta RequestMeta, in CreateFolderInput) (*FileDTO, error) {
	name, err := cleanEntryName(in.Name)
	if err != nil {
		return nil, err
	}
	parent, err := s.resolveParent(ctx, s.store, userID, in.ParentID)
	if err != nil {
		return nil, err
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, in.ParentID); err != nil {
			return nil, err
		}
	}
	user, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	policy, err := s.resolveUploadPolicy(ctx, user, 0, parent, 0)
	if err != nil {
		return nil, err
	}
	taken, err := isNameTaken(ctx, s.store, userID, in.ParentID, name, nil)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errs.ErrNameConflict
	}
	now := time.Now()
	folder := &model.File{
		UserID:    userID,
		PolicyID:  policy.ID,
		ParentID:  in.ParentID,
		Name:      name,
		Kind:      model.FileKindDir,
		Size:      0,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.Files.Create(ctx, folder); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "file.create_folder", "file", folder.ID, map[string]any{"name": name, "parent_id": in.ParentID})
	dto := toFileDTO(folder)
	return &dto, nil
}

// Update 修改文件 / 文件夹元数据：name / remark / cover_file_id / is_starred（纯元数据）。
func (s *FileService) Update(ctx context.Context, userID, id uint64, meta RequestMeta, in UpdateFileInput) (*FileDTO, error) {
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureNode(ctx, id); err != nil {
			return nil, err
		}
	}
	f, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	fields := map[string]any{}
	if in.Name != nil {
		name, err := cleanEntryName(*in.Name)
		if err != nil {
			return nil, err
		}
		if name != f.Name {
			taken, err := isNameTaken(ctx, s.store, userID, f.ParentID, name, []uint64{f.ID})
			if err != nil {
				return nil, err
			}
			if taken {
				return nil, errs.ErrNameConflict
			}
			fields["name"] = name
		}
	}
	if in.Remark != nil {
		remark := *in.Remark
		if utf8.RuneCountInString(remark) > maxRemarkRunes {
			return nil, validationError("备注不能超过 2000 个字符")
		}
		fields["remark"] = remark
	}
	if in.IsStarred != nil {
		fields["is_starred"] = *in.IsStarred
	}
	if in.CoverFileID != nil {
		if *in.CoverFileID == 0 {
			fields["cover_file_id"] = nil
		} else {
			if f.Kind != model.FileKindDir {
				return nil, validationError("只有文件夹可以设置封面")
			}
			cover, err := s.store.Files.FindByIDForUser(ctx, userID, *in.CoverFileID)
			if err != nil {
				if repository.IsNotFound(err) {
					return nil, validationError("封面文件不存在")
				}
				return nil, err
			}
			if cover.Kind != model.FileKindFile || cover.ParentID != f.ID || !isImageName(cover.Name) {
				return nil, validationError("封面必须为当前文件夹内的图片文件")
			}
			fields["cover_file_id"] = cover.ID
		}
	}
	if len(fields) > 0 {
		if err := s.store.Files.UpdateFields(ctx, id, fields); err != nil {
			return nil, err
		}
		writeAudit(ctx, s.store, s.logger, meta, userID, "file.update", "file", id, map[string]any{"fields": mapKeys(fields)})
	}
	updated, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	dto := toFileDTO(updated)
	return &dto, nil
}

// dedupeIDs 去重并保序。
func dedupeIDs(ids []uint64) []uint64 {
	seen := make(map[uint64]struct{}, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// isDescendantOrSelf 判断 nodeID 是否为 ancestorID 的后代（或自身）。
func (s *FileService) isDescendantOrSelf(ctx context.Context, store *repository.Store, userID, ancestorID, nodeID uint64) (bool, error) {
	cur := nodeID
	for depth := 0; cur != 0 && depth < maxFolderDepthGuard; depth++ {
		if cur == ancestorID {
			return true, nil
		}
		node, err := store.Files.FindByIDForUser(ctx, userID, cur)
		if err != nil {
			if repository.IsNotFound(err) {
				return false, nil
			}
			return false, err
		}
		cur = node.ParentID
	}
	return false, nil
}

// Move 批量移动（纯元数据：只改 parent_id / 必要时改名，不搬运物理对象；docs/06 §1）。
// 目标目录非法（移入自身或自身子树）返回 30004；同名冲突自动重命名。
func (s *FileService) Move(ctx context.Context, userID uint64, meta RequestMeta, in BatchTargetInput) (*FileBatchResult, error) {
	ids := dedupeIDs(in.IDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要移动的文件或文件夹")
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, in.TargetParentID); err != nil {
			return nil, err
		}
		for _, id := range ids {
			if err := checker.EnsureSubtreeUnlocked(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	result := &FileBatchResult{Items: []FileDTO{}}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		target, err := s.resolveParent(ctx, tx, userID, in.TargetParentID)
		if err != nil {
			return err
		}
		if target != nil {
			for _, id := range ids {
				if id == target.ID {
					return errs.ErrInvalidTarget
				}
			}
		}
		items, err := tx.Files.ListByIDsForUser(ctx, userID, ids)
		if err != nil {
			return err
		}
		if len(items) != len(ids) {
			return errs.ErrFileNotFound
		}
		remaining := make(map[uint64]struct{}, len(ids))
		for _, id := range ids {
			remaining[id] = struct{}{}
		}
		now := time.Now()
		for i := range items {
			item := &items[i]
			delete(remaining, item.ID)
			if item.Kind == model.FileKindDir && target != nil {
				inside, err := s.isDescendantOrSelf(ctx, tx, userID, item.ID, target.ID)
				if err != nil {
					return err
				}
				if inside {
					return errs.ErrInvalidTarget
				}
			}
			if item.ParentID == in.TargetParentID {
				result.Items = append(result.Items, toFileDTO(item))
				continue
			}
			exclude := make([]uint64, 0, len(remaining))
			for id := range remaining {
				exclude = append(exclude, id)
			}
			finalName, err := resolveAvailableName(ctx, tx, userID, in.TargetParentID, item.Name, item.Kind, exclude)
			if err != nil {
				return err
			}
			fields := map[string]any{"parent_id": in.TargetParentID, "updated_at": now}
			if finalName != item.Name {
				fields["name"] = finalName
			}
			if err := tx.Files.UpdateFields(ctx, item.ID, fields); err != nil {
				return err
			}
			item.ParentID = in.TargetParentID
			item.Name = finalName
			item.UpdatedAt = now
			result.Items = append(result.Items, toFileDTO(item))
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "file.move", "file", in.TargetParentID, map[string]any{"ids": ids, "target_parent_id": in.TargetParentID})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Copy 批量复制（纯元数据 + 复用同一物理对象；引用计数随元数据条数增加，校验配额）。
func (s *FileService) Copy(ctx context.Context, userID uint64, meta RequestMeta, in BatchTargetInput) (*FileBatchResult, error) {
	ids := dedupeIDs(in.IDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要复制的文件或文件夹")
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, in.TargetParentID); err != nil {
			return nil, err
		}
		for _, id := range ids {
			if err := checker.EnsureSubtreeUnlocked(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	// 预收集源节点及其子树（只读），用于配额计算
	sources, err := s.store.Files.ListByIDsForUser(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	if len(sources) != len(ids) {
		return nil, errs.ErrFileNotFound
	}
	usageByPolicy := map[uint64]int64{}
	for i := range sources {
		src := &sources[i]
		if src.Kind == model.FileKindFile {
			usageByPolicy[src.PolicyID] += src.Size
			continue
		}
		desc, err := s.store.Files.CollectDescendants(ctx, userID, []uint64{src.ID}, false)
		if err != nil {
			return nil, err
		}
		for j := range desc {
			if desc[j].Kind == model.FileKindFile {
				usageByPolicy[desc[j].PolicyID] += desc[j].Size
			}
		}
	}

	result := &FileBatchResult{Items: []FileDTO{}}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		target, err := s.resolveParent(ctx, tx, userID, in.TargetParentID)
		if err != nil {
			return err
		}
		// 先在事务内扣减配额（条件更新，超限返回 20003；失败回滚）
		for policyID, size := range usageByPolicy {
			if err := consumeQuota(ctx, tx, userID, policyID, size); err != nil {
				return err
			}
		}
		remaining := make(map[uint64]struct{}, len(ids))
		for _, id := range ids {
			remaining[id] = struct{}{}
		}
		now := time.Now()
		for i := range sources {
			src := &sources[i]
			delete(remaining, src.ID)
			if src.Kind == model.FileKindDir && target != nil {
				inside, err := s.isDescendantOrSelf(ctx, tx, userID, src.ID, target.ID)
				if err != nil {
					return err
				}
				if inside {
					return errs.ErrInvalidTarget
				}
			}
			exclude := make([]uint64, 0, len(remaining))
			for id := range remaining {
				exclude = append(exclude, id)
			}
			finalName, err := resolveAvailableName(ctx, tx, userID, in.TargetParentID, src.Name, src.Kind, exclude)
			if err != nil {
				return err
			}
			clone, err := s.copyNodeTree(ctx, tx, userID, src, in.TargetParentID, finalName, now)
			if err != nil {
				return err
			}
			result.Items = append(result.Items, toFileDTO(clone))
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "file.copy", "file", in.TargetParentID, map[string]any{"ids": ids, "target_parent_id": in.TargetParentID})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// copyNodeTree 递归复制节点子树：文件复用同一 object_key / sha256（不复制物理字节），目录纯元数据。
func (s *FileService) copyNodeTree(ctx context.Context, tx *repository.Store, userID uint64, src *model.File, newParentID uint64, newName string, now time.Time) (*model.File, error) {
	clone := &model.File{
		UserID:          userID,
		PolicyID:        src.PolicyID,
		ParentID:        newParentID,
		Name:            newName,
		Kind:            src.Kind,
		Size:            src.Size,
		SHA256:          src.SHA256,
		ObjectKey:       src.ObjectKey,
		ThumbnailKey:    src.ThumbnailKey,
		ThumbnailStatus: src.ThumbnailStatus,
		MimeType:        src.MimeType,
		Extension:       src.Extension,
		Remark:          src.Remark,
		IsStarred:       false,
		IsSystem:        false,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if src.Kind == model.FileKindFile {
		clone.CoverFileID = nil
	} else {
		// 目录不携带封面引用（封面指向原目录内文件，避免跨目录悬空引用）
		clone.CoverFileID = nil
		clone.SHA256 = nil
		clone.ObjectKey = ""
		clone.Size = 0
	}
	if err := tx.Files.Create(ctx, clone); err != nil {
		return nil, err
	}
	if src.Kind != model.FileKindDir {
		return clone, nil
	}
	children, err := tx.Files.ListChildrenAll(ctx, userID, src.ID)
	if err != nil {
		return nil, err
	}
	for i := range children {
		if _, err := s.copyNodeTree(ctx, tx, userID, &children[i], clone.ID, children[i].Name, now); err != nil {
			return nil, err
		}
	}
	return clone, nil
}

// Delete 批量软删除进回收站（递归标记子树；物理对象保留；docs/06 §10）。
func (s *FileService) Delete(ctx context.Context, userID uint64, meta RequestMeta, rawIDs []uint64) (*DeleteResult, error) {
	ids := dedupeIDs(rawIDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要删除的文件或文件夹")
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		for _, id := range ids {
			if err := checker.EnsureSubtreeUnlocked(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	deleted := 0
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		items, err := tx.Files.ListByIDsForUser(ctx, userID, ids)
		if err != nil {
			return err
		}
		if len(items) != len(ids) {
			return errs.ErrFileNotFound
		}
		now := time.Now()
		for i := range items {
			item := &items[i]
			desc, err := tx.Files.CollectDescendants(ctx, userID, []uint64{item.ID}, false)
			if err != nil {
				return err
			}
			descIDs := make([]uint64, 0, len(desc))
			for j := range desc {
				descIDs = append(descIDs, desc[j].ID)
			}
			if err := tx.Files.SetTrashedRoot(ctx, item.ID, now, item.ParentID); err != nil {
				return err
			}
			if err := tx.Files.SetTrashed(ctx, descIDs, now); err != nil {
				return err
			}
			// 回收站不计入配额时，软删除即释放逻辑配额
			if !s.cfg.Trash.CountInQuota {
				usage := map[uint64]int64{}
				if item.Kind == model.FileKindFile {
					usage[item.PolicyID] += item.Size
				}
				for j := range desc {
					if desc[j].Kind == model.FileKindFile {
						usage[desc[j].PolicyID] += desc[j].Size
					}
				}
				for policyID, size := range usage {
					if err := releaseQuota(ctx, tx, userID, policyID, size); err != nil {
						return err
					}
				}
			}
			deleted++
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "file.delete", "file", 0, map[string]any{"ids": ids, "count": deleted})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &DeleteResult{Deleted: deleted}, nil
}

// tempRoot 返回上传 / 打包临时文件根目录。
func (s *FileService) tempRoot() string {
	if s.cfg != nil && strings.TrimSpace(s.cfg.Upload.TempDir) != "" {
		return s.cfg.Upload.TempDir
	}
	return "./data/tmp"
}

// driverForPolicy 返回策略对应的存储驱动。
func (s *FileService) driverForPolicy(ctx context.Context, store *repository.Store, policyID uint64) (storage.Driver, *model.StoragePolicy, error) {
	policy, err := store.Policies.FindByID(ctx, policyID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, nil, errs.ErrPolicyNotFound
		}
		return nil, nil, err
	}
	driver, err := s.drivers.ForPolicy(ctx, policy)
	if err != nil {
		return nil, nil, err
	}
	return driver, policy, nil
}

// auditDetail 便于记录文件操作摘要。
func fileAuditDetail(f *model.File) map[string]any {
	return map[string]any{"name": f.Name, "size": f.Size, "kind": f.Kind}
}
