package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// ShareRepository 是分享（shares / share_targets / share_access_logs）的数据访问层（docs/03 §3.9）。
type ShareRepository struct {
	db *gorm.DB
}

// ShareReceivedRow 是「共享给我」的目标匹配行（share_id + 命中的权限）。
type ShareReceivedRow struct {
	ShareID    uint64 `gorm:"column:share_id"`
	Permission string `gorm:"column:permission"`
}

// Create 新增分享。
func (r *ShareRepository) Create(ctx context.Context, s *model.Share) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// FindByID 按主键查询分享。
func (r *ShareRepository) FindByID(ctx context.Context, id uint64) (*model.Share, error) {
	var s model.Share
	if err := r.db.WithContext(ctx).First(&s, id).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// FindByIDForUser 按主键查询属于指定用户的分享（所有权校验）。
func (r *ShareRepository) FindByIDForUser(ctx context.Context, userID, id uint64) (*model.Share, error) {
	var s model.Share
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// FindByToken 按 token 查询分享。
func (r *ShareRepository) FindByToken(ctx context.Context, token string) (*model.Share, error) {
	var s model.Share
	if err := r.db.WithContext(ctx).Where("token = ?", token).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// FindByIDs 批量按主键查询分享。
func (r *ShareRepository) FindByIDs(ctx context.Context, ids []uint64) ([]model.Share, error) {
	if len(ids) == 0 {
		return []model.Share{}, nil
	}
	var list []model.Share
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Order("created_at DESC, id DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// UpdateFields 局部更新分享设置（自动维护 updated_at）。
func (r *ShareRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.Share{}).Where("id = ?", id).Updates(fields).Error
}

// CountActive 统计有效（未取消）的分享总数（仪表盘用）。
func (r *ShareRepository) CountActive(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.Share{}).
		Where("status <> ?", model.ShareStatusRevoked).
		Count(&count).Error
	return count, err
}

// ListByUser 分页列出用户创建的分享（可按 kind / status 过滤）。
func (r *ShareRepository) ListByUser(ctx context.Context, userID uint64, kind, status string, page, pageSize int) ([]model.Share, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.Share{}).Where("user_id = ?", userID)
	if kind != "" {
		q = q.Where("kind = ?", kind)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Share
	if err := q.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// ReplaceTargets 覆盖设置内部分享的目标（先清空再写入）。
func (r *ShareRepository) ReplaceTargets(ctx context.Context, shareID uint64, targets []model.ShareTarget) error {
	if err := r.db.WithContext(ctx).Where("share_id = ?", shareID).Delete(&model.ShareTarget{}).Error; err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	now := time.Now()
	rows := make([]model.ShareTarget, 0, len(targets))
	for _, t := range targets {
		t.ID = 0
		t.ShareID = shareID
		if t.CreatedAt.IsZero() {
			t.CreatedAt = now
		}
		rows = append(rows, t)
	}
	return r.db.WithContext(ctx).Create(&rows).Error
}

// ListTargetsByShareIDs 批量查询分享目标，返回 shareID → 目标列表。
func (r *ShareRepository) ListTargetsByShareIDs(ctx context.Context, shareIDs []uint64) (map[uint64][]model.ShareTarget, error) {
	out := make(map[uint64][]model.ShareTarget)
	if len(shareIDs) == 0 {
		return out, nil
	}
	var rows []model.ShareTarget
	if err := r.db.WithContext(ctx).Where("share_id IN ?", shareIDs).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ShareID] = append(out[row.ShareID], row)
	}
	return out, nil
}

// ListReceivedRows 查询命中当前用户（直接指定用户或通过角色）的内部分享目标。
func (r *ShareRepository) ListReceivedRows(ctx context.Context, userID uint64, roleIDs []uint64) ([]ShareReceivedRow, error) {
	q := r.db.WithContext(ctx).Table("share_targets AS st").
		Select("st.share_id AS share_id, st.permission AS permission").
		Joins("JOIN shares s ON s.id = st.share_id").
		Where("s.kind = ? AND s.status = ? AND s.user_id <> ?", model.ShareKindInternal, model.ShareStatusActive, userID)
	if len(roleIDs) > 0 {
		q = q.Where("(st.target_type = ? AND st.target_id = ?) OR (st.target_type = ? AND st.target_id IN ?)",
			model.ShareTargetUser, userID, model.ShareTargetRole, roleIDs)
	} else {
		q = q.Where("st.target_type = ? AND st.target_id = ?", model.ShareTargetUser, userID)
	}
	var rows []ShareReceivedRow
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// HasTarget 判断分享是否对给定用户（或其角色）开放及对应权限。
func (r *ShareRepository) HasTarget(ctx context.Context, shareID, userID uint64, roleIDs []uint64) (string, bool, error) {
	q := r.db.WithContext(ctx).Model(&model.ShareTarget{}).Where("share_id = ?", shareID)
	if len(roleIDs) > 0 {
		q = q.Where("(target_type = ? AND target_id = ?) OR (target_type = ? AND target_id IN ?)",
			model.ShareTargetUser, userID, model.ShareTargetRole, roleIDs)
	} else {
		q = q.Where("target_type = ? AND target_id = ?", model.ShareTargetUser, userID)
	}
	var rows []model.ShareTarget
	if err := q.Order("id ASC").Find(&rows).Error; err != nil {
		return "", false, err
	}
	if len(rows) == 0 {
		return "", false, nil
	}
	perm := model.SharePermissionView
	for _, row := range rows {
		if row.Permission == model.SharePermissionEdit {
			perm = model.SharePermissionEdit
			break
		}
	}
	return perm, true, nil
}

// IncrementView 访问量 +1。
func (r *ShareRepository) IncrementView(ctx context.Context, shareID uint64) error {
	return r.db.WithContext(ctx).Model(&model.Share{}).Where("id = ?", shareID).
		UpdateColumn("view_count", gorm.Expr("view_count + 1")).Error
}

// TryIncrementDownload 尝试占用一次下载次数：未超过 max_downloads（0 = 不限）时 download_count +1 并返回 true。
func (r *ShareRepository) TryIncrementDownload(ctx context.Context, shareID uint64) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.Share{}).
		Where("id = ? AND (max_downloads = 0 OR download_count < max_downloads)", shareID).
		UpdateColumn("download_count", gorm.Expr("download_count + 1"))
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// AddLog 写入分享访问日志。
func (r *ShareRepository) AddLog(ctx context.Context, log *model.ShareAccessLog) error {
	return r.db.WithContext(ctx).Create(log).Error
}

// RevokeActiveByFileIDs 软撤销指向指定文件 / 文件夹的进行中分享（设为隐私空间时强制取消）。
func (r *ShareRepository) RevokeActiveByFileIDs(ctx context.Context, fileIDs []uint64, now time.Time) (int64, error) {
	if len(fileIDs) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Model(&model.Share{}).
		Where("file_id IN ? AND status = ?", fileIDs, model.ShareStatusActive).
		Updates(map[string]any{"status": model.ShareStatusRevoked, "updated_at": now})
	return res.RowsAffected, res.Error
}

// ListLogs 分页查询分享访问日志（按时间倒序）。
func (r *ShareRepository) ListLogs(ctx context.Context, shareID uint64, page, pageSize int) ([]model.ShareAccessLog, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.ShareAccessLog{}).Where("share_id = ?", shareID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.ShareAccessLog
	if err := q.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}
