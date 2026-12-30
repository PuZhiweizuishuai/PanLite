package service

import (
	"context"
	"strings"
	"time"

	"panlite/internal/model"
	"panlite/internal/repository"
)

// hydrateTags 为单个文件 DTO 填充标签列表。
func (s *FileService) hydrateTags(ctx context.Context, store *repository.Store, userID uint64, dto *FileDTO) error {
	if dto == nil {
		return nil
	}
	dto.Tags = []TagDTO{}
	rows, err := store.Tags.ListTagsForFiles(ctx, userID, []uint64{dto.ID})
	if err != nil {
		return err
	}
	for _, row := range rows[dto.ID] {
		dto.Tags = append(dto.Tags, TagDTO{ID: row.ID, Name: row.Name, Color: row.Color})
	}
	return nil
}

// hydrateItems 批量填充列表条目的标签；withBreadcrumbs=true 时同时计算每个条目所在父目录的面包屑。
func (s *FileService) hydrateItems(ctx context.Context, store *repository.Store, userID uint64, items []FileItem, withBreadcrumbs bool) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uint64, 0, len(items))
	for i := range items {
		items[i].Tags = []TagDTO{}
		ids = append(ids, items[i].ID)
	}
	tagMap, err := store.Tags.ListTagsForFiles(ctx, userID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		for _, row := range tagMap[items[i].ID] {
			items[i].Tags = append(items[i].Tags, TagDTO{ID: row.ID, Name: row.Name, Color: row.Color})
		}
		if withBreadcrumbs {
			crumbs, err := s.breadcrumbsFor(ctx, store, &model.File{UserID: userID, ParentID: items[i].ParentID})
			if err != nil {
				return err
			}
			items[i].Breadcrumbs = crumbs
		}
	}
	return nil
}

// touchAccessed 更新节点最近访问时间。
func (s *FileService) touchAccessed(ctx context.Context, id uint64) (time.Time, error) {
	now := time.Now()
	if err := s.store.Files.SetLastAccessed(ctx, id, now); err != nil {
		return now, err
	}
	return now, nil
}

func (s *FileService) listGlobalResult(ctx context.Context, userID uint64, q repository.GlobalFileQuery) (*FileListResult, error) {
	page, pageSize := normalizePage(q.Page, q.PageSize)
	q.Page, q.PageSize = page, pageSize
	list, total, err := s.store.Files.ListGlobal(ctx, q)
	if err != nil {
		return nil, err
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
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
		Keyword:     q.Keyword,
	}, nil
}

func normalizeKindFilter(kind string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k != "" && k != model.FileKindDir && k != model.FileKindFile {
		return "", validationError("kind 仅支持 dir / file")
	}
	return k, nil
}

// Recent 最近使用：按最近访问时间倒序（跨目录），附带每个文件所在位置的面包屑。
func (s *FileService) Recent(ctx context.Context, userID uint64, kind string, page, pageSize int) (*FileListResult, error) {
	k, err := normalizeKindFilter(kind)
	if err != nil {
		return nil, err
	}
	return s.listGlobalResult(ctx, userID, repository.GlobalFileQuery{
		UserID: userID, Kind: k, RecentOnly: true, Page: page, PageSize: pageSize,
	})
}

// Starred 收藏：列出全部已星标节点（跨目录），默认按更新时间倒序。
func (s *FileService) Starred(ctx context.Context, userID uint64, kind, sortField, order string, page, pageSize int) (*FileListResult, error) {
	k, err := normalizeKindFilter(kind)
	if err != nil {
		return nil, err
	}
	sortField = strings.ToLower(strings.TrimSpace(sortField))
	if sortField == "" {
		sortField = "updated_at"
	}
	if _, ok := allowedSortFields[sortField]; !ok {
		return nil, validationError("sort 仅支持 name / size / updated_at / created_at / last_accessed_at")
	}
	order = strings.ToLower(strings.TrimSpace(order))
	if order == "" {
		order = "desc"
	}
	if order != "asc" && order != "desc" {
		return nil, validationError("order 仅支持 asc / desc")
	}
	return s.listGlobalResult(ctx, userID, repository.GlobalFileQuery{
		UserID: userID, Kind: k, StarredOnly: true, Sort: sortField, Order: order, Page: page, PageSize: pageSize,
	})
}

// Search 全局搜索：匹配文件名、备注与标签名（跨目录，不区分大小写），返回带位置面包屑的结果。
func (s *FileService) Search(ctx context.Context, userID uint64, keyword, kind, sortField, order string, page, pageSize int) (*FileListResult, error) {
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return nil, validationError("请输入搜索关键字")
	}
	if len([]rune(kw)) > 100 {
		return nil, validationError("搜索关键字不能超过 100 个字符")
	}
	k, err := normalizeKindFilter(kind)
	if err != nil {
		return nil, err
	}
	sortField = strings.ToLower(strings.TrimSpace(sortField))
	if sortField == "" {
		sortField = "updated_at"
	}
	if _, ok := allowedSortFields[sortField]; !ok {
		return nil, validationError("sort 仅支持 name / size / updated_at / created_at / last_accessed_at")
	}
	order = strings.ToLower(strings.TrimSpace(order))
	if order == "" {
		order = "desc"
	}
	if order != "asc" && order != "desc" {
		return nil, validationError("order 仅支持 asc / desc")
	}
	return s.listGlobalResult(ctx, userID, repository.GlobalFileQuery{
		UserID: userID, Kind: k, Keyword: kw, Sort: sortField, Order: order, Page: page, PageSize: pageSize,
	})
}
