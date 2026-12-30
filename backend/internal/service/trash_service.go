package service

import (
	"context"
	"encoding/json"
	"time"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// PurgeResult 是彻底删除 / 清空回收站的结果摘要。
type PurgeResult struct {
	Files          int   `json:"files"`
	FreedBytes     int64 `json:"freed_bytes"`
	ObjectsRemoved int   `json:"objects_removed"`
}

// ListTrash 分页返回回收站顶层条目（超期由 purge_trash 任务自动清理）。
func (s *FileService) ListTrash(ctx context.Context, userID uint64, page, pageSize int) (*PageResult[FileDTO], error) {
	page, pageSize = normalizePage(page, pageSize)
	rows, total, err := s.store.Files.ListTrashRoots(ctx, userID, page, pageSize)
	if err != nil {
		return nil, err
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		before := len(rows)
		rows = checker.FilterGlobal(ctx, rows)
		total -= int64(before - len(rows))
		if total < 0 {
			total = 0
		}
	}
	return &PageResult[FileDTO]{Items: toFileDTOs(rows), Total: total, Page: page, PageSize: pageSize}, nil
}

// Restore 从回收站恢复（整棵子树一并恢复）；原父目录不存在时恢复到根目录；同名冲突自动重命名。
func (s *FileService) Restore(ctx context.Context, userID uint64, meta RequestMeta, rawIDs []uint64) (*FileBatchResult, error) {
	ids := dedupeIDs(rawIDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要恢复的文件或文件夹")
	}
	// 隐私空间：恢复前校验节点及其原父目录门禁（在事务外检查，避免 SQLite 读写锁冲突）
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		preRows, err := s.store.Files.FindTrashedByIDsForUser(ctx, userID, ids)
		if err != nil {
			return nil, err
		}
		if len(preRows) != len(ids) {
			return nil, errs.ErrFileNotFound
		}
		for i := range preRows {
			if preRows[i].TrashedParentID == nil {
				return nil, validationError("仅支持恢复回收站顶层的文件或文件夹")
			}
			if err := checker.EnsureSubtreeUnlocked(ctx, preRows[i].ID); err != nil {
				return nil, err
			}
			if p := *preRows[i].TrashedParentID; p != 0 {
				if err := checker.EnsureParent(ctx, p); err != nil {
					return nil, err
				}
			}
		}
	}
	result := &FileBatchResult{Items: []FileDTO{}}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		rows, err := tx.Files.FindTrashedByIDsForUser(ctx, userID, ids)
		if err != nil {
			return err
		}
		if len(rows) != len(ids) {
			return errs.ErrFileNotFound
		}
		now := time.Now()
		for i := range rows {
			row := &rows[i]
			if row.TrashedParentID == nil {
				return validationError("仅支持恢复回收站顶层的文件或文件夹")
			}
			targetParentID := *row.TrashedParentID
			if targetParentID != 0 {
				parent, err := tx.Files.FindByIDForUser(ctx, userID, targetParentID)
				if err != nil {
					if !repository.IsNotFound(err) {
						return err
					}
					targetParentID = 0
				} else if parent.Kind != model.FileKindDir {
					targetParentID = 0
				}
			}
			finalName, err := resolveAvailableName(ctx, tx, userID, targetParentID, row.Name, row.Kind, nil)
			if err != nil {
				return err
			}
			desc, err := tx.Files.CollectDescendants(ctx, userID, []uint64{row.ID}, true)
			if err != nil {
				return err
			}
			descIDs := make([]uint64, 0, len(desc))
			usage := map[uint64]int64{}
			if row.Kind == model.FileKindFile {
				usage[row.PolicyID] += row.Size
			}
			for j := range desc {
				d := &desc[j]
				// 仅恢复随本次删除一并进入回收站的子树节点；先前单独删除的子节点仍保留在回收站
				if !d.DeletedAt.Valid || d.TrashedParentID != nil {
					continue
				}
				descIDs = append(descIDs, d.ID)
				if d.Kind == model.FileKindFile {
					usage[d.PolicyID] += d.Size
				}
			}
			if !s.cfg.Trash.CountInQuota {
				for policyID, size := range usage {
					if err := consumeQuota(ctx, tx, userID, policyID, size); err != nil {
						return err
					}
				}
			}
			if err := tx.Files.RestoreRoot(ctx, row.ID, targetParentID, finalName, now); err != nil {
				return err
			}
			if err := tx.Files.RestoreRows(ctx, descIDs, now); err != nil {
				return err
			}
			row.ParentID = targetParentID
			row.Name = finalName
			dto := toFileDTO(row)
			dto.DeletedAt = nil
			dto.TrashedParentID = nil
			dto.ParentID = targetParentID
			dto.Name = finalName
			result.Items = append(result.Items, dto)
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "trash.restore", "file", 0, map[string]any{"ids": ids, "count": len(rows)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Purge 彻底删除回收站条目（ids 为空表示清空回收站）：
// 删除元数据子树 → 释放逻辑配额 → 引用计数归零时移除物理对象（docs/06 §10）。
func (s *FileService) Purge(ctx context.Context, userID uint64, meta RequestMeta, rawIDs []uint64) (*PurgeResult, error) {
	ids := dedupeIDs(rawIDs)
	var roots []model.File
	if len(ids) == 0 {
		var err error
		roots, err = s.store.Files.ListAllTrashRoots(ctx, userID)
		if err != nil {
			return nil, err
		}
	} else {
		rows, err := s.store.Files.FindTrashedByIDsForUser(ctx, userID, ids)
		if err != nil {
			return nil, err
		}
		if len(rows) != len(ids) {
			return nil, errs.ErrFileNotFound
		}
		for i := range rows {
			if rows[i].TrashedParentID == nil {
				return nil, validationError("仅支持彻底删除回收站顶层的文件或文件夹")
			}
		}
		roots = rows
	}
	if len(roots) == 0 {
		return &PurgeResult{}, nil
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		filtered := make([]model.File, 0, len(roots))
		for i := range roots {
			if len(ids) == 0 {
				// 清空回收站：跳过未解锁的隐私空间条目（需解锁后显式彻底删除）
				if _, _, unlocked := checker.StateFor(ctx, roots[i].ID); checker.InSubtree(ctx, roots[i].ID) && !unlocked {
					continue
				}
				filtered = append(filtered, roots[i])
				continue
			}
			if err := checker.EnsureSubtreeUnlocked(ctx, roots[i].ID); err != nil {
				return nil, err
			}
			filtered = append(filtered, roots[i])
		}
		roots = filtered
		if len(roots) == 0 {
			return &PurgeResult{}, nil
		}
	}
	return s.purgeRoots(ctx, roots, meta)
}

type objectRef struct {
	policyID uint64
	sha256   string
	key      string
	thumbKey string
}

// purgeRoots 执行彻底删除：先删元数据并计算引用计数，事务提交后再删除归零的物理对象。
func (s *FileService) purgeRoots(ctx context.Context, roots []model.File, meta RequestMeta) (*PurgeResult, error) {
	type rootPlan struct {
		root  model.File
		nodes []model.File
	}
	plans := make([]rootPlan, 0, len(roots))
	candidates := map[string]objectRef{}
	for i := range roots {
		root := roots[i]
		desc, err := s.store.Files.CollectDescendants(ctx, root.UserID, []uint64{root.ID}, true)
		if err != nil {
			return nil, err
		}
		nodes := make([]model.File, 0, 1+len(desc))
		nodes = append(nodes, root)
		for j := range desc {
			// 仅清理处于回收站中的节点，避免误删同子树内被恢复的节点
			if desc[j].DeletedAt.Valid {
				nodes = append(nodes, desc[j])
			}
		}
		for j := range nodes {
			n := &nodes[j]
			if n.Kind == model.FileKindFile && n.SHA256 != nil && *n.SHA256 != "" && n.ObjectKey != "" {
				c := candidates[n.ObjectKey]
				c.policyID = n.PolicyID
				c.sha256 = *n.SHA256
				c.key = n.ObjectKey
				if c.thumbKey == "" && n.ThumbnailKey != "" {
					c.thumbKey = n.ThumbnailKey
				}
				candidates[n.ObjectKey] = c
			}
		}
		plans = append(plans, rootPlan{root: root, nodes: nodes})
	}

	result := &PurgeResult{}
	deleteByPolicy := map[uint64][]string{}
	objectCountByPolicy := map[uint64]int{}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		for _, plan := range plans {
			ids := make([]uint64, 0, len(plan.nodes))
			usage := map[uint64]int64{}
			for i := range plan.nodes {
				n := &plan.nodes[i]
				ids = append(ids, n.ID)
				if n.Kind == model.FileKindFile {
					result.Files++
					result.FreedBytes += n.Size
					usage[n.PolicyID] += n.Size
				}
			}
			if err := tx.Files.HardDelete(ctx, ids); err != nil {
				return err
			}
			// 彻底删除文件元数据时同步清理其标签绑定（file_tags）
			if err := tx.Tags.DeleteBindingsByFileIDs(ctx, ids); err != nil {
				return err
			}
			if s.cfg.Trash.CountInQuota {
				for policyID, size := range usage {
					if err := releaseQuota(ctx, tx, plan.root.UserID, policyID, size); err != nil {
						return err
					}
				}
			}
			writeAudit(ctx, tx, s.logger, meta, plan.root.UserID, "trash.purge", "file", plan.root.ID, map[string]any{"name": plan.root.Name, "nodes": len(ids)})
		}
		for _, c := range candidates {
			refs, err := tx.Files.CountObjectRefs(ctx, c.policyID, c.sha256)
			if err != nil {
				return err
			}
			if refs == 0 {
				deleteByPolicy[c.policyID] = append(deleteByPolicy[c.policyID], c.key)
				objectCountByPolicy[c.policyID]++
				// 缩略图与对象同目录保存，引用计数归零时一并清理
				thumbKey := c.thumbKey
				if thumbKey == "" {
					thumbKey = storage.ThumbnailKey(c.key)
				}
				if thumbKey != "" {
					deleteByPolicy[c.policyID] = append(deleteByPolicy[c.policyID], thumbKey)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 事务提交后再删除物理对象：即使物理删除失败也只是产生孤儿对象，不会破坏仍被引用的数据
	for policyID, keys := range deleteByPolicy {
		if len(keys) == 0 {
			continue
		}
		driver, _, err := s.driverForPolicy(ctx, s.store, policyID)
		if err != nil {
			s.logger.Warn("彻底删除：解析存储驱动失败", "policy_id", policyID, "error", err)
			continue
		}
		if err := driver.Delete(ctx, keys); err != nil {
			s.logger.Warn("彻底删除：移除物理对象失败", "policy_id", policyID, "error", err)
			continue
		}
		result.ObjectsRemoved += objectCountByPolicy[policyID]
	}
	return result, nil
}

// handlePurgeTrashTask 是 purge_trash 周期任务：清理超过保留天数的回收站内容。
// 保留天数为系统设置（trash.retention_days），管理后台修改后即时生效。
func (s *FileService) handlePurgeTrashTask(ctx context.Context, _ json.RawMessage) (any, error) {
	days := 0
	if s.settings != nil {
		days = s.settings.TrashRetentionDays(ctx)
	} else {
		days = s.cfg.Trash.RetentionDays
	}
	if days <= 0 {
		days = 30
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	purged := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		roots, err := s.store.Files.ListTrashRootsBefore(ctx, cutoff, 100)
		if err != nil {
			return nil, err
		}
		if len(roots) == 0 {
			break
		}
		if _, err := s.purgeRoots(ctx, roots, RequestMeta{IP: "system", UserAgent: "task:purge_trash"}); err != nil {
			return nil, err
		}
		purged += len(roots)
		if len(roots) < 100 {
			break
		}
	}
	return map[string]any{"purged": purged}, nil
}

// handleRecomputeQuotaTask 是 recompute_quota 任务：按 files 表重算用户各配额键 used_bytes，修正漂移。
// 全局存储池的文件用量统一归集到系统配额键 policy_id=0，个人存储按自身策略 id 记录。
func (s *FileService) handleRecomputeQuotaTask(ctx context.Context, _ json.RawMessage) (any, error) {
	rows, err := s.store.Files.SumUsageByUserPolicy(ctx, s.cfg.Trash.CountInQuota)
	if err != nil {
		return nil, err
	}
	globalPolicies := map[uint64]bool{}
	if policies, perr := s.store.Policies.List(ctx); perr == nil {
		for _, p := range policies {
			if p.OwnerID == 0 {
				globalPolicies[p.ID] = true
			}
		}
	}
	actual := map[uint64]map[uint64]int64{}
	for _, r := range rows {
		key := r.PolicyID
		if globalPolicies[r.PolicyID] {
			key = 0
		}
		if actual[r.UserID] == nil {
			actual[r.UserID] = map[uint64]int64{}
		}
		actual[r.UserID][key] += r.UsedBytes
	}
	existing, err := s.store.Quotas.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	defQuota := defaultQuotaBytes(ctx, s.store)
	corrected := 0
	seen := map[uint64]map[uint64]bool{}
	for _, q := range existing {
		key := q.PolicyID
		if globalPolicies[q.PolicyID] {
			key = 0
		}
		want := int64(0)
		if m, ok := actual[q.UserID]; ok {
			want = m[key]
		}
		if seen[q.UserID] == nil {
			seen[q.UserID] = map[uint64]bool{}
		}
		seen[q.UserID][key] = true
		if q.PolicyID != key || q.UsedBytes != want {
			if err := s.store.Quotas.UpsertUsed(ctx, q.UserID, key, want, defQuota); err != nil {
				return nil, err
			}
			if q.PolicyID != key && q.UserID > 0 {
				// 兼容迁移前遗留的全局池配额行：清理旧键避免重复统计
				_ = s.store.Quotas.UpsertUsed(ctx, q.UserID, q.PolicyID, 0, defQuota)
			}
			corrected++
		}
	}
	// files 中存在用量但配额记录缺失的（用户 × 配额键）
	for userID, byPolicy := range actual {
		for key, used := range byPolicy {
			if seen[userID][key] {
				continue
			}
			if err := s.store.Quotas.UpsertUsed(ctx, userID, key, used, defQuota); err != nil {
				return nil, err
			}
			corrected++
		}
	}
	return map[string]any{"corrected": corrected}, nil
}
