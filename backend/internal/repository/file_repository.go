package repository

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// FileRepository 是虚拟文件系统（files 表）的数据访问层。
// 注意：model.File 带 gorm.DeletedAt 软删除，默认查询自动追加 deleted_at IS NULL；
// 回收站 / 彻底删除 / 去重引用计数相关查询使用 Unscoped() 并显式限定条件。
type FileRepository struct {
	db *gorm.DB
}

// FileListQuery 文件列表查询条件（排序字段与方向由 service 校验后传入）。
type FileListQuery struct {
	UserID   uint64
	ParentID uint64
	Kind     string
	Keyword  string
	Sort     string
	Order    string
	Page     int
	PageSize int
}

var fileSortColumns = map[string]string{
	"name":             "name",
	"size":             "size",
	"updated_at":       "updated_at",
	"created_at":       "created_at",
	"last_accessed_at": "last_accessed_at",
	"deleted_at":       "deleted_at",
}

// Create 新增文件 / 文件夹节点。
func (r *FileRepository) Create(ctx context.Context, f *model.File) error {
	return r.db.WithContext(ctx).Create(f).Error
}

// FindByID 按主键查询未删除节点。
func (r *FileRepository) FindByID(ctx context.Context, id uint64) (*model.File, error) {
	var f model.File
	if err := r.db.WithContext(ctx).First(&f, id).Error; err != nil {
		return nil, err
	}
	return &f, nil
}

// SetThumbnail 更新文件的缩略图对象键与状态，不改变 updated_at（缩略图异步生成不应影响文件排序 / 最近时间）。
func (r *FileRepository) SetThumbnail(ctx context.Context, id uint64, key, status string) error {
	return r.db.WithContext(ctx).Model(&model.File{}).
		Where("id = ? AND deleted_at IS NULL", id).
		UpdateColumns(map[string]any{
			"thumbnail_key":    key,
			"thumbnail_status": status,
		}).Error
}

// ListThumbnailCandidates 返回系统内未删除、无缩略图、且属于图片的文件（按 id 升序）。
// 用于管理后台开启缩略图后补生成存量文件缩略图；pending 记录也会返回，由服务层负责跳过，避免重复入队。
func (r *FileRepository) ListThumbnailCandidates(ctx context.Context) ([]model.File, error) {
	imageExts := []string{"jpg", "jpeg", "png", "gif", "webp", "bmp", "ico", "avif"}
	var files []model.File
	err := r.db.WithContext(ctx).
		Select("id", "name", "mime_type", "thumbnail_status").
		Where("kind = ? AND object_key <> '' AND (thumbnail_key IS NULL OR thumbnail_key = '')", model.FileKindFile).
		Where("(LOWER(extension) IN ? OR LOWER(mime_type) LIKE ?)", imageExts, "image/%").
		Order("id ASC").
		Find(&files).Error
	return files, err
}

// FindByIDUnscoped 按主键查询节点（含回收站中的节点）。
func (r *FileRepository) FindByIDUnscoped(ctx context.Context, id uint64) (*model.File, error) {
	var f model.File
	if err := r.db.WithContext(ctx).Unscoped().First(&f, id).Error; err != nil {
		return nil, err
	}
	return &f, nil
}

// FindByIDForUser 按主键查询属于指定用户的未删除节点（数据权限：所有权）。
func (r *FileRepository) FindByIDForUser(ctx context.Context, userID, id uint64) (*model.File, error) {
	var f model.File
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&f).Error; err != nil {
		return nil, err
	}
	return &f, nil
}

// FindChildByName 查询某目录下同名的未删除节点。
func (r *FileRepository) FindChildByName(ctx context.Context, userID, parentID uint64, name string) (*model.File, error) {
	var f model.File
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND parent_id = ? AND name = ?", userID, parentID, name).
		Order("id ASC").First(&f).Error
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// FindSystemFolder 查询用户的系统目录（如「便签附件」）：根目录下 is_system=true 且同名。
func (r *FileRepository) FindSystemFolder(ctx context.Context, userID uint64, name string) (*model.File, error) {
	var f model.File
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND parent_id = 0 AND kind = ? AND is_system = ? AND name = ?", userID, model.FileKindDir, true, name).
		Order("id ASC").First(&f).Error
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// CountByNameExcluding 统计同目录同名节点数（可排除一批 ID，用于移动 / 复制时的冲突判定）。
func (r *FileRepository) CountByNameExcluding(ctx context.Context, userID, parentID uint64, name string, excludeIDs []uint64) (int64, error) {
	q := r.db.WithContext(ctx).Model(&model.File{}).
		Where("user_id = ? AND parent_id = ? AND name = ?", userID, parentID, name)
	if len(excludeIDs) > 0 {
		q = q.Where("id NOT IN ?", excludeIDs)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// NameExists 判断目录下是否存在同名未删除节点。
func (r *FileRepository) NameExists(ctx context.Context, userID, parentID uint64, name string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.File{}).
		Where("user_id = ? AND parent_id = ? AND name = ?", userID, parentID, name).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// ListChildren 分页查询某目录下的子节点（目录优先，再按指定字段排序）。
func (r *FileRepository) ListChildren(ctx context.Context, q FileListQuery) ([]model.File, int64, error) {
	base := r.db.WithContext(ctx).Model(&model.File{}).
		Where("user_id = ? AND parent_id = ?", q.UserID, q.ParentID)
	if q.Kind != "" {
		base = base.Where("kind = ?", q.Kind)
	}
	if kw := strings.ToLower(strings.TrimSpace(q.Keyword)); kw != "" {
		base = base.Where("LOWER(name) LIKE ?", "%"+kw+"%")
	}

	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	col, ok := fileSortColumns[q.Sort]
	if !ok {
		col = "name"
	}
	dir := strings.ToLower(strings.TrimSpace(q.Order))
	if dir != "desc" && dir != "asc" {
		dir = "asc"
	}
	orderExpr := fmt.Sprintf("kind ASC, %s %s, id ASC", col, strings.ToUpper(dir))

	page, pageSize := q.Page, q.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}

	var list []model.File
	if err := base.Session(&gorm.Session{}).
		Order(orderExpr).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// ListChildDirs 返回某目录下的全部未删除子文件夹（目录树懒加载）。
func (r *FileRepository) ListChildDirs(ctx context.Context, userID, parentID uint64) ([]model.File, error) {
	var list []model.File
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND parent_id = ? AND kind = ?", userID, parentID, model.FileKindDir).
		Order("name ASC, id ASC").
		Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// ListChildrenAll 返回某目录下的全部未删除直接子节点（复制 / 打包 / 删除等遍历用）。
func (r *FileRepository) ListChildrenAll(ctx context.Context, userID, parentID uint64) ([]model.File, error) {
	var list []model.File
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND parent_id = ?", userID, parentID).
		Order("name ASC, id ASC").
		Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// CollectDescendants 逐层广度优先收集 rootIDs 的全部后代节点（不含 rootIDs 本身）。
// includeTrashed=true 时包含回收站中的节点（恢复 / 彻底删除用）。
func (r *FileRepository) CollectDescendants(ctx context.Context, userID uint64, rootIDs []uint64, includeTrashed bool) ([]model.File, error) {
	if len(rootIDs) == 0 {
		return nil, nil
	}
	var all []model.File
	frontier := append([]uint64(nil), rootIDs...)
	visited := make(map[uint64]struct{}, len(rootIDs))
	for _, id := range rootIDs {
		visited[id] = struct{}{}
	}
	for depth := 0; depth < 200 && len(frontier) > 0; depth++ {
		var children []model.File
		q := r.db.WithContext(ctx).Where("user_id = ? AND parent_id IN ?", userID, frontier)
		if includeTrashed {
			q = q.Unscoped()
		}
		if err := q.Order("id ASC").Find(&children).Error; err != nil {
			return nil, err
		}
		next := make([]uint64, 0, len(children))
		for _, child := range children {
			if _, seen := visited[child.ID]; seen {
				continue
			}
			visited[child.ID] = struct{}{}
			all = append(all, child)
			if child.Kind == model.FileKindDir {
				next = append(next, child.ID)
			}
		}
		frontier = next
	}
	return all, nil
}

// UpdateFields 局部更新未删除节点字段（自动维护 updated_at）。
func (r *FileRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.File{}).Where("id = ?", id).Updates(fields).Error
}

// SetTrashedRoot 将回收站根节点标记为已删除并记录原父目录（trashed_parent_id）。
func (r *FileRepository) SetTrashedRoot(ctx context.Context, id uint64, at time.Time, originalParentID uint64) error {
	return r.db.WithContext(ctx).Unscoped().Model(&model.File{}).Where("id = ?", id).
		Updates(map[string]any{
			"deleted_at":        at,
			"trashed_parent_id": originalParentID,
			"updated_at":        at,
		}).Error
}

// SetTrashed 批量标记节点已删除（用于文件夹子树；不覆盖 trashed_parent_id）。
func (r *FileRepository) SetTrashed(ctx context.Context, ids []uint64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Unscoped().Model(&model.File{}).Where("id IN ?", ids).
		Updates(map[string]any{
			"deleted_at": at,
			"updated_at": at,
		}).Error
}

// RestoreRoot 恢复回收站根节点：清空 deleted_at / trashed_parent_id，落回目标父目录（必要时改名）。
func (r *FileRepository) RestoreRoot(ctx context.Context, id, newParentID uint64, newName string, at time.Time) error {
	return r.db.WithContext(ctx).Unscoped().Model(&model.File{}).Where("id = ?", id).
		Updates(map[string]any{
			"deleted_at":        nil,
			"trashed_parent_id": nil,
			"parent_id":         newParentID,
			"name":              newName,
			"updated_at":        at,
		}).Error
}

// RestoreRows 批量恢复回收站子树节点（清空 deleted_at）。
func (r *FileRepository) RestoreRows(ctx context.Context, ids []uint64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Unscoped().Model(&model.File{}).Where("id IN ?", ids).
		Updates(map[string]any{
			"deleted_at": nil,
			"updated_at": at,
		}).Error
}

// HardDelete 彻底删除文件节点（物理删除数据库记录；物理对象由 service 按引用计数清理）。
func (r *FileRepository) HardDelete(ctx context.Context, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Unscoped().Where("id IN ?", ids).Delete(&model.File{}).Error
}

// ListTrashRoots 分页查询用户回收站根节点（deleted_at 非空且 trashed_parent_id 非空）。
func (r *FileRepository) ListTrashRoots(ctx context.Context, userID uint64, page, pageSize int) ([]model.File, int64, error) {
	base := r.db.WithContext(ctx).Unscoped().Model(&model.File{}).
		Where("user_id = ? AND deleted_at IS NOT NULL AND trashed_parent_id IS NOT NULL", userID)
	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}
	var list []model.File
	if err := base.Session(&gorm.Session{}).
		Order("deleted_at DESC, id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// ListAllTrashRoots 返回用户全部回收站根节点（清空回收站用）。
func (r *FileRepository) ListAllTrashRoots(ctx context.Context, userID uint64) ([]model.File, error) {
	var list []model.File
	err := r.db.WithContext(ctx).Unscoped().
		Where("user_id = ? AND deleted_at IS NOT NULL AND trashed_parent_id IS NOT NULL", userID).
		Order("deleted_at DESC, id DESC").Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// ListTrashRootsBefore 返回全局到期应清理的回收站根节点（purge_trash 任务）。
func (r *FileRepository) ListTrashRootsBefore(ctx context.Context, cutoff time.Time, limit int) ([]model.File, error) {
	if limit <= 0 {
		limit = 100
	}
	var list []model.File
	err := r.db.WithContext(ctx).Unscoped().
		Where("deleted_at IS NOT NULL AND trashed_parent_id IS NOT NULL AND deleted_at < ?", cutoff).
		Order("deleted_at ASC, id ASC").Limit(limit).Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// FindTrashedByIDsForUser 查询属于用户、处于回收站中的节点（含回收站根节点）。
func (r *FileRepository) FindTrashedByIDsForUser(ctx context.Context, userID uint64, ids []uint64) ([]model.File, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var list []model.File
	err := r.db.WithContext(ctx).Unscoped().
		Where("user_id = ? AND id IN ? AND deleted_at IS NOT NULL", userID, ids).
		Order("id ASC").Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// ListByIDsForUser 查询属于用户的未删除节点。
func (r *FileRepository) ListByIDsForUser(ctx context.Context, userID uint64, ids []uint64) ([]model.File, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var list []model.File
	err := r.db.WithContext(ctx).Where("user_id = ? AND id IN ?", userID, ids).Order("id ASC").Find(&list).Error
	if err != nil {
		return nil, err
	}
	return list, nil
}

// FindObjectRef 查找同策略下已存在的同哈希同大小对象引用（含回收站中的记录，用于秒传 / 去重）。
func (r *FileRepository) FindObjectRef(ctx context.Context, policyID uint64, sha256Hex string, size int64) (*model.File, error) {
	var f model.File
	err := r.db.WithContext(ctx).Unscoped().
		Where("policy_id = ? AND sha256 = ? AND size = ? AND kind = ? AND sha256 IS NOT NULL", policyID, sha256Hex, size, model.FileKindFile).
		Order("id ASC").First(&f).Error
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// CountObjectRefs 统计仍引用某物理对象（策略 + SHA-256）的文件元数据条数（含回收站，彻底删除后调用）。
func (r *FileRepository) CountObjectRefs(ctx context.Context, policyID uint64, sha256Hex string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Unscoped().Model(&model.File{}).
		Where("policy_id = ? AND sha256 = ? AND kind = ?", policyID, sha256Hex, model.FileKindFile).
		Count(&count).Error
	if err != nil {
		return 0, err
	}
	return count, nil
}

// UsageRow 是按用户 × 策略聚合的逻辑用量。
type UsageRow struct {
	UserID    uint64 `gorm:"column:user_id"`
	PolicyID  uint64 `gorm:"column:policy_id"`
	UsedBytes int64  `gorm:"column:used_bytes"`
}

// SumUsageByUserPolicy 按用户 × 策略聚合文件逻辑大小（用量重算任务）。
// includeTrashed=false 时不统计回收站中的文件。
func (r *FileRepository) SumUsageByUserPolicy(ctx context.Context, includeTrashed bool) ([]UsageRow, error) {
	q := r.db.WithContext(ctx).Unscoped().Model(&model.File{}).
		Select("user_id, policy_id, COALESCE(SUM(size), 0) AS used_bytes").
		Where("kind = ?", model.FileKindFile)
	if !includeTrashed {
		q = q.Where("deleted_at IS NULL")
	}
	var rows []UsageRow
	if err := q.Group("user_id, policy_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// PolicyUsageRow 是按策略聚合的文件统计（仪表盘存储分布）。
type PolicyUsageRow struct {
	PolicyID  uint64 `gorm:"column:policy_id"`
	FileCount int64  `gorm:"column:file_count"`
	UsedBytes int64  `gorm:"column:used_bytes"`
}

// StatsByPolicy 按存储策略聚合未删除文件的数量与总大小（不含回收站）。
func (r *FileRepository) StatsByPolicy(ctx context.Context) ([]PolicyUsageRow, error) {
	var rows []PolicyUsageRow
	err := r.db.WithContext(ctx).Model(&model.File{}).
		Select("policy_id, COUNT(*) AS file_count, COALESCE(SUM(size), 0) AS used_bytes").
		Where("kind = ? AND deleted_at IS NULL", model.FileKindFile).
		Group("policy_id").Scan(&rows).Error
	return rows, err
}

// GlobalStats 返回未删除文件总数与总大小。
func (r *FileRepository) GlobalStats(ctx context.Context) (count int64, size int64, err error) {
	type row struct {
		Count int64
		Size  int64
	}
	var out row
	err = r.db.WithContext(ctx).Model(&model.File{}).
		Select("COUNT(*) AS count, COALESCE(SUM(size), 0) AS size").
		Where("kind = ? AND deleted_at IS NULL", model.FileKindFile).
		Scan(&out).Error
	return out.Count, out.Size, err
}

// TrashedTopLevelCount 统计回收站顶层条目数。
func (r *FileRepository) TrashedTopLevelCount(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.File{}).
		Where("deleted_at IS NOT NULL AND trashed_parent_id IS NOT NULL").
		Count(&count).Error
	return count, err
}

// GlobalFileQuery 是跨目录列表 / 最近 / 收藏 / 标签筛选 / 搜索的查询条件（docs/04 §3.3）。
type GlobalFileQuery struct {
	UserID      uint64
	TagID       uint64
	Keyword     string
	Kind        string
	StarredOnly bool
	RecentOnly  bool
	Sort        string
	Order       string
	Page        int
	PageSize    int
}

// ListGlobal 跨目录查询用户的未删除节点：支持标签筛选、收藏、最近使用、关键字（名称 / 备注 / 标签名）。
func (r *FileRepository) ListGlobal(ctx context.Context, q GlobalFileQuery) ([]model.File, int64, error) {
	base := r.db.WithContext(ctx).Model(&model.File{})
	if q.TagID > 0 {
		base = base.Joins("JOIN file_tags ON file_tags.file_id = files.id AND file_tags.tag_id = ?", q.TagID)
	}
	base = base.Where("files.user_id = ?", q.UserID)
	if q.Kind != "" {
		base = base.Where("files.kind = ?", q.Kind)
	}
	if q.StarredOnly {
		base = base.Where("files.is_starred = ?", true)
	}
	if q.RecentOnly {
		base = base.Where("files.last_accessed_at IS NOT NULL")
	}
	if kw := strings.ToLower(strings.TrimSpace(q.Keyword)); kw != "" {
		like := "%" + kw + "%"
		base = base.Where(
			"(LOWER(files.name) LIKE ? OR LOWER(COALESCE(files.remark, '')) LIKE ? OR EXISTS ("+
				"SELECT 1 FROM file_tags ft2 JOIN tags t2 ON t2.id = ft2.tag_id "+
				"WHERE ft2.file_id = files.id AND t2.user_id = ? AND LOWER(t2.name) LIKE ?))",
			like, like, q.UserID, like,
		)
	}

	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page, pageSize := q.Page, q.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}

	var orderExpr string
	if q.RecentOnly {
		orderExpr = "files.last_accessed_at DESC, files.id DESC"
	} else {
		col, ok := fileSortColumns[q.Sort]
		if !ok {
			if q.StarredOnly || q.TagID > 0 || q.Keyword != "" {
				col = "updated_at"
			} else {
				col = "name"
			}
		}
		dir := strings.ToLower(strings.TrimSpace(q.Order))
		if dir != "desc" && dir != "asc" {
			if q.StarredOnly || q.TagID > 0 || q.Keyword != "" {
				dir = "desc"
			} else {
				dir = "asc"
			}
		}
		orderExpr = fmt.Sprintf("files.kind ASC, files.%s %s, files.id DESC", col, strings.ToUpper(dir))
	}

	var list []model.File
	if err := base.Session(&gorm.Session{}).
		Select("files.*").
		Order(orderExpr).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// SetLastAccessed 更新最后访问时间（下载等访问行为，供「最近使用」使用）。
func (r *FileRepository) SetLastAccessed(ctx context.Context, id uint64, at time.Time) error {
	return r.db.WithContext(ctx).Unscoped().Model(&model.File{}).Where("id = ?", id).
		Updates(map[string]any{"last_accessed_at": at, "updated_at": at}).Error
}
