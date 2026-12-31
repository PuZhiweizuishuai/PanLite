package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	"panlite/internal/repository"
)

// BootstrapResult 记录初始化结果（初始密码仅在首次创建超级管理员时返回，用于日志输出一次）。
type BootstrapResult struct {
	SuperAdminUsername   string
	SuperAdminCreated    bool
	InitialAdminPassword string
	DefaultPolicyID      uint64
}

// runBootstrap 幂等初始化：内置角色、Casbin 默认策略、默认本地存储策略、默认系统设置、超级管理员。
func runBootstrap(ctx context.Context, cfg *config.Config, store *repository.Store, rbac *auth.RBAC, hasher *auth.PasswordHasher, logger *slog.Logger) (*BootstrapResult, error) {
	if logger == nil {
		logger = slog.Default()
	}
	result := &BootstrapResult{}

	// 1. 内置角色
	roleDefs := auth.BuiltinRoleDefinitions()
	roleByName := make(map[string]*model.Role, len(roleDefs))
	for _, def := range roleDefs {
		role, err := store.Roles.FindByName(ctx, def.Name)
		if err != nil {
			if !repository.IsNotFound(err) {
				return nil, fmt.Errorf("查询内置角色 %s: %w", def.Name, err)
			}
			role = &model.Role{
				Name:        def.Name,
				DisplayName: def.DisplayName,
				Description: def.Description,
				IsBuiltin:   true,
			}
			if err := store.Roles.Create(ctx, role); err != nil {
				return nil, fmt.Errorf("创建内置角色 %s: %w", def.Name, err)
			}
		} else if !role.IsBuiltin {
			role.IsBuiltin = true
			if err := store.Roles.Update(ctx, role); err != nil {
				return nil, fmt.Errorf("更新内置角色标记 %s: %w", def.Name, err)
			}
		}
		roleByName[role.Name] = role
	}

	// 2. Casbin 默认策略（幂等，不覆盖后续调整）
	if err := rbac.EnsureDefaults(); err != nil {
		return nil, err
	}

	// 3. 默认本地存储策略
	policyCount, err := store.Policies.Count(ctx)
	if err != nil {
		return nil, fmt.Errorf("统计存储策略: %w", err)
	}
	var policy *model.StoragePolicy
	if policyCount == 0 {
		rootPath := cfg.Storage.LocalRoot
		if rootPath == "" {
			rootPath = "./data/storage"
		}
		maxFileSize := int64(cfg.Upload.MaxFileSizeGB) * 1024 * 1024 * 1024
		if maxFileSize <= 0 {
			maxFileSize = 10 * 1024 * 1024 * 1024
		}
		chunkSize := int64(cfg.Upload.ChunkSizeMB) * 1024 * 1024
		if chunkSize <= 0 {
			chunkSize = 5 * 1024 * 1024
		}
		policy = &model.StoragePolicy{
			Name:         "本地存储",
			Driver:       "local",
			Config:       "{}",
			RootPath:     rootPath,
			TransferMode: "proxy",
			MaxFileSize:  maxFileSize,
			ChunkSize:    chunkSize,
			Status:       model.PolicyStatusActive,
			IsDefault:    true,
		}
		if err := store.Policies.Create(ctx, policy); err != nil {
			return nil, fmt.Errorf("创建默认存储策略: %w", err)
		}
		logger.Info("已创建默认本地存储策略", "policy_id", policy.ID, "root_path", rootPath)
	} else {
		p, err := resolveDefaultPolicy(ctx, store)
		if err != nil {
			return nil, fmt.Errorf("解析默认存储策略: %w", err)
		}
		policy = p
	}
	result.DefaultPolicyID = policy.ID

	// 4. 默认系统设置（仅缺失时写入；共享默认值键）
	defaultSettings := []struct {
		key   string
		group string
		value any
	}{
		{model.SettingSiteName, "site", "PanLite"},
		{model.SettingSiteLogo, "site", ""},
		{model.SettingVditorCDN, "site", DefaultVditorCDN},
		{model.SettingDefaultQuota, "quota", int64(0)},
		{model.SettingTrashRetention, "trash", cfg.Trash.RetentionDays},
		{model.SettingPasswordMinLen, "security", cfg.Auth.PasswordMinLength},
		{SettingRegisterMode, "security", cfg.Auth.RegisterMode},
		{SettingShareDefaultExpire, "share", cfg.Share.DefaultExpireDays},
		{SettingShareMaxDownloads, "share", cfg.Share.MaxDownloads},
		{SettingShareDirectEnabled, "share", false},
		{model.SettingStorageAllocation, "storage", model.AllocationFillFirst},
		{model.SettingChatEnabled, "chat", cfg.Chat.Enabled},
		{SettingOfflineEnabled, SettingOfflineGroup, false},
		{SettingOfflineDownloader, SettingOfflineGroup, "aria2"},
	}
	for _, item := range defaultSettings {
		exists, err := store.Settings.Exists(ctx, item.key)
		if err != nil {
			return nil, fmt.Errorf("检查默认设置 %s: %w", item.key, err)
		}
		if exists {
			continue
		}
		switch v := item.value.(type) {
		case string:
			err = store.Settings.SetString(ctx, item.key, item.group, v)
		case int:
			err = store.Settings.SetInt64(ctx, item.key, item.group, int64(v))
		case int64:
			err = store.Settings.SetInt64(ctx, item.key, item.group, v)
		case bool:
			n := int64(0)
			if v {
				n = 1
			}
			err = store.Settings.SetInt64(ctx, item.key, item.group, n)
		case []string:
			// 列表值（如 auth.invite_codes）以 JSON 字符串落库
			b, marshalErr := json.Marshal(v)
			if marshalErr != nil {
				err = marshalErr
			} else {
				err = store.Settings.SetRaw(ctx, item.key, item.group, string(b))
			}
		default:
			err = fmt.Errorf("不支持的默认设置类型 %T", item.value)
		}
		if err != nil {
			return nil, fmt.Errorf("写入默认设置 %s: %w", item.key, err)
		}
	}

	// 5. 旧版邀请码迁移：settings.auth.invite_codes / config.yml auth.invite_codes → invite_codes 表
	if err := migrateLegacyInviteCodes(ctx, cfg, store, logger); err != nil {
		return nil, fmt.Errorf("迁移旧版邀请码: %w", err)
	}

	// 6. 超级管理员（首次创建，初始密码仅打印一次并强制首登改密）
	const superAdminUsername = "admin"
	user, err := store.Users.FindByUsername(ctx, superAdminUsername)
	if err != nil && !repository.IsNotFound(err) {
		return nil, fmt.Errorf("查询超级管理员: %w", err)
	}
	superRole := roleByName[model.RoleSuperAdmin]
	if user == nil {
		password, err := auth.RandomPassword(20)
		if err != nil {
			return nil, err
		}
		hash, err := hasher.Hash(password)
		if err != nil {
			return nil, err
		}
		user = &model.User{
			Username:           superAdminUsername,
			PasswordHash:       hash,
			Nickname:           "超级管理员",
			Status:             model.UserStatusActive,
			DefaultPolicyID:    0,
			Language:           model.LanguageZhCN,
			Theme:              model.ThemeSystem,
			DefaultView:        model.ViewList,
			MustChangePassword: true,
		}
		err = store.Transaction(ctx, func(tx *repository.Store) error {
			if err := tx.Users.Create(ctx, user); err != nil {
				return err
			}
			if err := tx.Users.AddUserRole(ctx, user.ID, superRole.ID); err != nil {
				return err
			}
			if err := tx.Quotas.UpsertQuota(ctx, user.ID, 0, defaultQuotaBytes(ctx, tx)); err != nil {
				return err
			}
			writeAudit(ctx, tx, logger, RequestMeta{IP: "system"}, 0, "system.bootstrap", "user", user.ID, map[string]any{"username": superAdminUsername})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("创建超级管理员: %w", err)
		}
		result.SuperAdminCreated = true
		result.SuperAdminUsername = superAdminUsername
		result.InitialAdminPassword = password
		logger.Warn("已创建初始超级管理员账号，初始密码仅本次输出，请登录后立即修改",
			"username", superAdminUsername, "initial_password", password)
	} else {
		result.SuperAdminUsername = superAdminUsername
	}

	// 7. 同步 user_roles → Casbin g 规则（保证两者一致，并修复缺失的超级管理员角色绑定）
	allRoles, err := store.Roles.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取角色列表: %w", err)
	}
	roleNameByID := make(map[uint64]string, len(allRoles))
	for _, r := range allRoles {
		roleNameByID[r.ID] = r.Name
	}
	hasSuperBinding := false
	links, err := store.Users.ListAllUserRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取用户角色关联: %w", err)
	}
	for _, link := range links {
		name, ok := roleNameByID[link.RoleID]
		if !ok {
			continue
		}
		if link.UserID == user.ID && name == model.RoleSuperAdmin {
			hasSuperBinding = true
		}
		if err := rbac.AddRoleForUser(link.UserID, name); err != nil {
			return nil, fmt.Errorf("同步 Casbin 角色绑定: %w", err)
		}
	}
	if !hasSuperBinding {
		if err := store.Users.AddUserRole(ctx, user.ID, superRole.ID); err != nil {
			return nil, fmt.Errorf("补齐超级管理员角色关联: %w", err)
		}
		if err := rbac.AddRoleForUser(user.ID, model.RoleSuperAdmin); err != nil {
			return nil, fmt.Errorf("补齐超级管理员 Casbin 绑定: %w", err)
		}
	}

	return result, nil
}

// migrateLegacyInviteCodes 将旧版存储的邀请码（settings.auth.invite_codes 与 config.yml auth.invite_codes）
// 一次性迁移到独立 invite_codes 表（作为未使用邀请码），迁移后清空旧设置键避免重复导入。
func migrateLegacyInviteCodes(ctx context.Context, cfg *config.Config, store *repository.Store, logger *slog.Logger) error {
	added := 0
	insertCode := func(code, note string) error {
		code = strings.TrimSpace(code)
		if code == "" || len(code) > 64 {
			return nil
		}
		now := time.Now()
		ok, err := store.InviteCodes.InsertIfAbsent(ctx, &model.InviteCode{
			Code:      code,
			Status:    model.InviteCodeStatusUnused,
			Note:      note,
			CreatedAt: now,
			UpdatedAt: now,
		})
		if err != nil {
			return err
		}
		if ok {
			added++
		}
		return nil
	}

	raw, ok, err := store.Settings.GetRaw(ctx, SettingInviteCodes)
	if err != nil {
		return err
	}
	legacyFromSettings := ok && raw != "" && raw != "[]"
	if legacyFromSettings {
		var codes []string
		if err := json.Unmarshal([]byte(raw), &codes); err != nil {
			if logger != nil {
				logger.Warn("旧版邀请码设置解析失败，跳过迁移", "key", SettingInviteCodes, "error", err)
			}
		} else {
			for _, code := range codes {
				if err := insertCode(code, "旧版设置迁移"); err != nil {
					return err
				}
			}
			// 清空旧设置键（写入空数组），标记已迁移
			if err := store.Settings.SetRaw(ctx, SettingInviteCodes, SettingSecurityGroup, "[]"); err != nil {
				return err
			}
		}
	}

	// 全新安装（未迁移过旧设置且表为空）时导入 config.yml 中的邀请码
	if !legacyFromSettings {
		count, err := store.InviteCodes.Count(ctx)
		if err != nil {
			return err
		}
		if count == 0 {
			for _, code := range cfg.Auth.InviteCodes {
				if err := insertCode(code, "配置文件迁移"); err != nil {
					return err
				}
			}
		}
	}
	if added > 0 && logger != nil {
		logger.Info("已将旧版邀请码迁移到 invite_codes 表", "count", added)
	}
	return nil
}
