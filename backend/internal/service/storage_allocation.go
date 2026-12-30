package service

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// 系统级存储池分配（多全局存储策略）：
// - 管理员的全局存储策略（owner_id=0）构成系统级存储池序列，按 priority 升序、id 升序排列；
// - 默认策略 fill_first：按顺序写入，当前池剩余空间不足以容纳本次写入时自动切换到下一个池；
//   most_available：每次选择当前剩余可用空间最多的存储池；
// - 用户只能感知「系统分配空间」，不能指定/查看具体全局池；用户自己的默认存储（个人 S3/OpenList）
//   仍优先使用，个人存储不可用或已满时回退到系统级分配。

const policyCapacityConfigKey = "capacity_bytes"

// policyCapacityLimit 读取策略配置的容量上限（字节，0 或未配置表示不限）。
func policyCapacityLimit(policy *model.StoragePolicy) int64 {
	if policy == nil {
		return 0
	}
	cfg := storage.ParsePolicyConfig(policy.Config)
	return anyToInt64(cfg[policyCapacityConfigKey])
}

func anyToInt64(v any) int64 {
	switch t := v.(type) {
	case int:
		if t > 0 {
			return int64(t)
		}
	case int64:
		if t > 0 {
			return t
		}
	case float64:
		if t > 0 {
			return int64(t)
		}
	case json.Number:
		if n, err := t.Int64(); err == nil && n > 0 {
			return n
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// policyFreeBytes 返回策略当前可用于写入的剩余字节数：
// 非本地存储池且未配置容量上限时视为不限（math.MaxInt64）；本地存储池按磁盘可用空间扣除预留值，
// 若配置了 capacity_bytes 则同时受「上限 - 策略已用逻辑大小」约束。
func (s *FileService) policyFreeBytes(ctx context.Context, policy *model.StoragePolicy) (int64, error) {
	limit := policyCapacityLimit(policy)
	capFree := int64(-1)
	if limit > 0 {
		used, err := s.store.Policies.SumFileSizeByPolicy(ctx, policy.ID)
		if err != nil {
			return 0, err
		}
		capFree = limit - used
		if capFree < 0 {
			capFree = 0
		}
	}
	if policy.Driver == "local" {
		driver, err := s.drivers.ForPolicy(ctx, policy)
		if err != nil {
			return 0, err
		}
		reporter, ok := driver.(storage.CapacityReporter)
		if !ok {
			if capFree >= 0 {
				return capFree, nil
			}
			return math.MaxInt64, nil
		}
		info, err := reporter.Capacity(ctx)
		if err != nil {
			return 0, err
		}
		usable := info.FreeBytes
		if s.cfg != nil {
			usable -= s.cfg.Storage.MinFreeBytes
		}
		if usable < 0 {
			usable = 0
		}
		if capFree >= 0 && capFree < usable {
			usable = capFree
		}
		return usable, nil
	}
	if capFree >= 0 {
		return capFree, nil
	}
	return math.MaxInt64, nil
}

// policyHasRoom 判断策略是否有足够剩余空间容纳 size 字节。
func (s *FileService) policyHasRoom(ctx context.Context, policy *model.StoragePolicy, size int64) (bool, error) {
	if size < 0 {
		size = 0
	}
	free, err := s.policyFreeBytes(ctx, policy)
	if err != nil {
		return false, err
	}
	return free >= size, nil
}

// resolveSystemPolicy 从启用的全局存储池中按管理员分配策略选择可用存储池。
func (s *FileService) resolveSystemPolicy(ctx context.Context, size int64) (*model.StoragePolicy, error) {
	if size < 0 {
		size = 0
	}
	policies, err := s.store.Policies.ListActiveGlobal(ctx)
	if err != nil {
		return nil, err
	}
	if len(policies) == 0 {
		return nil, errNoStoragePolicy
	}
	strategy := model.AllocationFillFirst
	if s.settings != nil {
		strategy = s.settings.StorageAllocationStrategy(ctx)
	}
	var best *model.StoragePolicy
	bestFree := int64(-1)
	for i := range policies {
		p := &policies[i]
		free, freeErr := s.policyFreeBytes(ctx, p)
		if freeErr != nil {
			if s.logger != nil {
				s.logger.Warn("读取存储池可用空间失败，跳过该存储池", "policy_id", p.ID, "error", freeErr)
			}
			continue
		}
		if free < size {
			continue
		}
		if strategy != model.AllocationMostAvailable {
			// fill_first（默认）：按优先级顺序选择第一个装得下的存储池
			return p, nil
		}
		if best == nil || free > bestFree {
			best = p
			bestFree = free
		}
	}
	if best != nil {
		return best, nil
	}
	return nil, errs.ErrStorageFull
}

// resolveUploadPolicy 解析本次写入使用的存储策略：
// 1. 显式指定的个人策略（仅本人有效；个人池已满时回退系统分配）；
// 2. 父目录所在策略（个人策略或全局池，不可用/已满时回退系统分配）；
// 3. 用户默认的个人策略（不可用/已满时回退系统分配）；
// 4. 系统级存储池分配（管理员设置顺序与策略，默认一个池满后切换到下一个池）。
// 用户传入管理员全局池 ID 不会定向到具体池，而是按系统级分配处理，避免暴露/选择后台存储池。
func (s *FileService) resolveUploadPolicy(ctx context.Context, user *model.User, explicitPolicyID uint64, parent *model.File, size int64) (*model.StoragePolicy, error) {
	if size < 0 {
		size = 0
	}
	if explicitPolicyID > 0 {
		p, err := s.store.Policies.FindByID(ctx, explicitPolicyID)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrPolicyNotFound
			}
			return nil, err
		}
		if p.OwnerID != 0 {
			if user == nil || p.OwnerID != user.ID {
				return nil, errs.ErrPolicyNotFound
			}
			if p.Status != model.PolicyStatusActive {
				return nil, errs.ErrPolicyDisabled
			}
			if ok, roomErr := s.policyHasRoom(ctx, p, size); roomErr == nil && ok {
				return p, nil
			}
			return s.resolveSystemPolicy(ctx, size)
		}
		// 全局存储池 ID：忽略具体选择，走系统级分配
	}
	if explicitPolicyID == 0 && parent != nil && parent.PolicyID > 0 {
		p, err := s.store.Policies.FindByID(ctx, parent.PolicyID)
		if err != nil && !repository.IsNotFound(err) {
			return nil, err
		}
		if p != nil {
			if p.OwnerID == 0 || (user != nil && p.OwnerID == user.ID) {
				if p.Status == model.PolicyStatusActive {
					if ok, roomErr := s.policyHasRoom(ctx, p, size); roomErr == nil && ok {
						return p, nil
					}
				}
				// 所在存储池停用或已满：按系统级存储池顺序切换
				return s.resolveSystemPolicy(ctx, size)
			}
		}
	}
	if user != nil && user.DefaultPolicyID > 0 {
		p, err := s.store.Policies.FindByID(ctx, user.DefaultPolicyID)
		if err != nil && !repository.IsNotFound(err) {
			return nil, err
		}
		if p != nil && p.OwnerID == user.ID {
			if p.Status == model.PolicyStatusActive {
				if ok, roomErr := s.policyHasRoom(ctx, p, size); roomErr == nil && ok {
					return p, nil
				}
			}
			return s.resolveSystemPolicy(ctx, size)
		}
		// 历史数据 default_policy_id 指向全局池：视为系统级分配
	}
	return s.resolveSystemPolicy(ctx, size)
}
