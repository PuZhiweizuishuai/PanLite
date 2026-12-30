package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// AdminService 负责管理后台的用户与角色基础能力（/admin/users、/admin/roles）。
type AdminService struct {
	cfg    *config.Config
	store  *repository.Store
	rbac   *auth.RBAC
	hasher *auth.PasswordHasher
	tokens *auth.TokenManager
	users  *UserService
	logger *slog.Logger
}

// NewAdminService 创建管理后台服务。
func NewAdminService(cfg *config.Config, store *repository.Store, rbac *auth.RBAC, hasher *auth.PasswordHasher, tokens *auth.TokenManager, users *UserService, logger *slog.Logger) *AdminService {
	return &AdminService{cfg: cfg, store: store, rbac: rbac, hasher: hasher, tokens: tokens, users: users, logger: logger}
}

// ListUsersQuery 是用户列表查询参数。
type ListUsersQuery struct {
	Page     int
	PageSize int
	Keyword  string
	Status   string
}

// ListUsers 分页查询用户（含角色）。
func (s *AdminService) ListUsers(ctx context.Context, q ListUsersQuery) (*PageResult[AdminUserDTO], error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
	if q.Status != "" && q.Status != model.UserStatusActive && q.Status != model.UserStatusDisabled {
		return nil, validationError("状态仅支持 active / disabled")
	}
	users, total, err := s.store.Users.List(ctx, repository.ListParams{
		Keyword: q.Keyword, Status: q.Status, Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		return nil, err
	}
	items := make([]AdminUserDTO, 0, len(users))
	for i := range users {
		items = append(items, s.toAdminUserDTO(ctx, &users[i]))
	}
	return &PageResult[AdminUserDTO]{Items: items, Total: total, Page: q.Page, PageSize: q.PageSize}, nil
}

// GetUser 返回单个用户详情（含角色）。
func (s *AdminService) GetUser(ctx context.Context, id uint64) (*AdminUserDTO, error) {
	u, err := s.findUser(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := s.toAdminUserDTO(ctx, u)
	return &dto, nil
}

func (s *AdminService) toAdminUserDTO(ctx context.Context, u *model.User) AdminUserDTO {
	roles, _ := s.store.Users.GetRolesForUser(ctx, u.ID)
	briefs := make([]RoleBrief, 0, len(roles))
	for _, r := range roles {
		briefs = append(briefs, RoleBrief{ID: r.ID, Name: r.Name, DisplayName: r.DisplayName})
	}
	return AdminUserDTO{UserDTO: toUserDTO(u), Roles: briefs}
}

func (s *AdminService) findUser(ctx context.Context, id uint64) (*model.User, error) {
	u, err := s.store.Users.FindByID(ctx, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	return u, nil
}

func (s *AdminService) actorIsSuper(ctx context.Context, actorID uint64) (bool, error) {
	return s.rbac.HasRole(actorID, model.RoleSuperAdmin)
}

func (s *AdminService) userIsSuper(ctx context.Context, userID uint64) (bool, error) {
	names, err := s.store.Users.GetRoleNamesForUser(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, n := range names {
		if n == model.RoleSuperAdmin {
			return true, nil
		}
	}
	return false, nil
}

// ensureCanManage 保证非超级管理员不能操作超级管理员账号（防越权）。
func (s *AdminService) ensureCanManage(ctx context.Context, actorID, targetID uint64) error {
	targetSuper, err := s.userIsSuper(ctx, targetID)
	if err != nil {
		return err
	}
	if !targetSuper {
		return nil
	}
	actorSuper, err := s.actorIsSuper(ctx, actorID)
	if err != nil {
		return err
	}
	if !actorSuper {
		return forbiddenError("仅超级管理员可操作超级管理员账号")
	}
	return nil
}

// CreateUserInput 是 POST /admin/users 的输入。
type CreateUserInput struct {
	Username           string
	Email              string
	Password           string
	Nickname           string
	Bio                string
	Roles              []string
	Status             string
	MustChangePassword bool
	QuotaBytes         *int64
}

// CreateUserResult 是创建用户结果；密码由系统生成时返回初始密码（仅本次可见）。
type CreateUserResult struct {
	User            AdminUserDTO `json:"user"`
	InitialPassword string       `json:"initial_password,omitempty"`
}

// CreateUser 由管理员创建用户（不受注册模式限制）。
func (s *AdminService) CreateUser(ctx context.Context, meta RequestMeta, actorID uint64, in CreateUserInput) (*CreateUserResult, error) {
	username := strings.TrimSpace(in.Username)
	if err := validateUsername(username); err != nil {
		return nil, err
	}
	email := normalizeEmail(in.Email)
	if email != nil {
		if err := validateEmail(*email); err != nil {
			return nil, err
		}
	}
	nickname := strings.TrimSpace(in.Nickname)
	if nickname == "" {
		nickname = username
	}
	if utf8.RuneCountInString(nickname) > maxNickname {
		return nil, validationError("昵称不能超过 64 个字符")
	}
	bio := strings.TrimSpace(in.Bio)
	if utf8.RuneCountInString(bio) > maxBioRunes {
		return nil, validationError("简介不能超过 500 个字符")
	}
	status := in.Status
	if status == "" {
		status = model.UserStatusActive
	}
	if status != model.UserStatusActive && status != model.UserStatusDisabled {
		return nil, validationError("状态仅支持 active / disabled")
	}
	roleNames := in.Roles
	if len(roleNames) == 0 {
		roleNames = []string{model.RoleUser}
	}
	roleNames = normalizeRoleNames(roleNames)
	if containsString(roleNames, model.RoleSuperAdmin) {
		actorSuper, err := s.actorIsSuper(ctx, actorID)
		if err != nil {
			return nil, err
		}
		if !actorSuper {
			return nil, forbiddenError("仅超级管理员可授予超级管理员角色")
		}
	}
	roles, err := s.store.Roles.FindByNames(ctx, roleNames)
	if err != nil {
		return nil, validationError(err.Error())
	}

	password := in.Password
	mustChange := in.MustChangePassword
	generated := false
	if password == "" {
		password, err = auth.RandomPassword(16)
		if err != nil {
			return nil, err
		}
		mustChange = true
		generated = true
	} else if err := s.users.validatePassword(ctx, password); err != nil {
		return nil, err
	}

	taken, err := s.store.Users.ExistsUsername(ctx, username, 0)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errs.ErrUsernameTaken
	}
	if email != nil {
		taken, err = s.store.Users.ExistsEmail(ctx, *email, 0)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, errs.ErrEmailTaken
		}
	}

	hash, err := s.hasher.Hash(password)
	if err != nil {
		return nil, err
	}
	if _, err := resolveDefaultPolicy(ctx, s.store); err != nil {
		if errors.Is(err, errNoStoragePolicy) {
			return nil, errs.ErrPolicyNotFound
		}
		return nil, err
	}
	quota := defaultQuotaBytes(ctx, s.store)
	if in.QuotaBytes != nil {
		if *in.QuotaBytes < 0 {
			return nil, validationError("配额不能为负数")
		}
		quota = *in.QuotaBytes
	}

	user := &model.User{
		Username:           username,
		Email:              email,
		PasswordHash:       hash,
		Nickname:           nickname,
		Bio:                bio,
		Status:             status,
		DefaultPolicyID:    0,
		Language:           model.LanguageZhCN,
		Theme:              model.ThemeSystem,
		DefaultView:        model.ViewList,
		MustChangePassword: mustChange,
	}
	roleIDs := make([]uint64, 0, len(roles))
	for _, r := range roles {
		roleIDs = append(roleIDs, r.ID)
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.Create(ctx, user); err != nil {
			return err
		}
		if err := tx.Users.SetUserRoles(ctx, user.ID, roleIDs); err != nil {
			return err
		}
		if err := tx.Quotas.UpsertQuota(ctx, user.ID, 0, quota); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, actorID, "admin.user_create", "user", user.ID, map[string]any{"username": username, "roles": roleNames})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := s.rbac.SetUserRoles(user.ID, roleNames); err != nil {
		return nil, err
	}
	res := &CreateUserResult{User: s.toAdminUserDTO(ctx, user)}
	if generated {
		res.InitialPassword = password
	}
	return res, nil
}

// UpdateUserInput 是 PUT /admin/users/:id 的输入（nil 表示不修改）。
type UpdateUserInput struct {
	Nickname *string
	Email    *string
	Bio      *string
}

// UpdateUser 修改用户基础资料（昵称 / 邮箱 / 简介）。
func (s *AdminService) UpdateUser(ctx context.Context, meta RequestMeta, actorID, targetID uint64, in UpdateUserInput) (*AdminUserDTO, error) {
	u, err := s.findUser(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureCanManage(ctx, actorID, targetID); err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if in.Nickname != nil {
		nickname := strings.TrimSpace(*in.Nickname)
		if nickname == "" || utf8.RuneCountInString(nickname) > maxNickname {
			return nil, validationError("昵称长度需为 1-64 个字符")
		}
		fields["nickname"] = nickname
	}
	if in.Bio != nil {
		bio := strings.TrimSpace(*in.Bio)
		if utf8.RuneCountInString(bio) > maxBioRunes {
			return nil, validationError("简介不能超过 500 个字符")
		}
		fields["bio"] = bio
	}
	if in.Email != nil {
		email := strings.ToLower(strings.TrimSpace(*in.Email))
		if email == "" {
			fields["email"] = nil
			fields["email_verified_at"] = nil
			// 邮箱被清空时自动关闭邮箱二次验证，避免登录时收不到验证码
			if u.Email2FAEnabled {
				fields["email_2fa_enabled"] = false
			}
		} else {
			if err := validateEmail(email); err != nil {
				return nil, err
			}
			taken, err := s.store.Users.ExistsEmail(ctx, email, targetID)
			if err != nil {
				return nil, err
			}
			if taken {
				return nil, errs.ErrEmailTaken
			}
			if u.Email == nil || *u.Email != email {
				fields["email_verified_at"] = nil
				if u.Email2FAEnabled {
					fields["email_2fa_enabled"] = false
				}
			}
			fields["email"] = email
		}
	}
	if len(fields) > 0 {
		if err := s.store.Users.UpdateFields(ctx, targetID, fields); err != nil {
			return nil, err
		}
		writeAudit(ctx, s.store, s.logger, meta, actorID, "admin.user_update", "user", targetID, map[string]any{"fields": mapKeys(fields)})
	}
	updated, err := s.findUser(ctx, targetID)
	if err != nil {
		return nil, err
	}
	dto := s.toAdminUserDTO(ctx, updated)
	return &dto, nil
}

// SetUserStatus 启用 / 禁用用户；禁用后立即吊销其全部会话。
func (s *AdminService) SetUserStatus(ctx context.Context, meta RequestMeta, actorID, targetID uint64, status string) (*AdminUserDTO, error) {
	if status != model.UserStatusActive && status != model.UserStatusDisabled {
		return nil, validationError("状态仅支持 active / disabled")
	}
	if _, err := s.findUser(ctx, targetID); err != nil {
		return nil, err
	}
	if err := s.ensureCanManage(ctx, actorID, targetID); err != nil {
		return nil, err
	}
	if status == model.UserStatusDisabled && actorID == targetID {
		return nil, validationError("不能禁用当前登录账号")
	}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.UpdateFields(ctx, targetID, map[string]any{"status": status}); err != nil {
			return err
		}
		if status == model.UserStatusDisabled {
			if err := tx.Tokens.RevokeAllForUser(ctx, targetID, time.Now()); err != nil {
				return err
			}
		}
		writeAudit(ctx, tx, s.logger, meta, actorID, "admin.user_status", "user", targetID, map[string]any{"status": status})
		return nil
	})
	if err != nil {
		return nil, err
	}
	u, err := s.findUser(ctx, targetID)
	if err != nil {
		return nil, err
	}
	dto := s.toAdminUserDTO(ctx, u)
	return &dto, nil
}

// SetUserRoles 覆盖用户角色（user_roles 表 + Casbin g 规则）。
func (s *AdminService) SetUserRoles(ctx context.Context, meta RequestMeta, actorID, targetID uint64, roleNames []string) (*AdminUserDTO, error) {
	roleNames = normalizeRoleNames(roleNames)
	if len(roleNames) == 0 {
		return nil, validationError("至少选择一个角色")
	}
	if _, err := s.findUser(ctx, targetID); err != nil {
		return nil, err
	}
	if err := s.ensureCanManage(ctx, actorID, targetID); err != nil {
		return nil, err
	}
	actorSuper, err := s.actorIsSuper(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if containsString(roleNames, model.RoleSuperAdmin) && !actorSuper {
		return nil, forbiddenError("仅超级管理员可授予超级管理员角色")
	}
	targetSuper, err := s.userIsSuper(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if targetSuper && !containsString(roleNames, model.RoleSuperAdmin) {
		others, err := s.store.Users.CountUsersWithRole(ctx, model.RoleSuperAdmin, targetID)
		if err != nil {
			return nil, err
		}
		if others == 0 {
			return nil, validationError("至少保留一个超级管理员")
		}
	}
	roles, err := s.store.Roles.FindByNames(ctx, roleNames)
	if err != nil {
		return nil, validationError(err.Error())
	}
	roleIDs := make([]uint64, 0, len(roles))
	for _, r := range roles {
		roleIDs = append(roleIDs, r.ID)
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.SetUserRoles(ctx, targetID, roleIDs); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, actorID, "admin.user_roles", "user", targetID, map[string]any{"roles": roleNames})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := s.rbac.SetUserRoles(targetID, roleNames); err != nil {
		return nil, err
	}
	u, err := s.findUser(ctx, targetID)
	if err != nil {
		return nil, err
	}
	dto := s.toAdminUserDTO(ctx, u)
	return &dto, nil
}

// ResetPasswordResult 是管理员重置密码结果。
type ResetPasswordResult struct {
	User            AdminUserDTO `json:"user"`
	InitialPassword string       `json:"initial_password"`
}

// ResetUserPassword 管理员重置用户密码：返回新的随机密码，强制首登改密，并吊销该用户全部会话。
func (s *AdminService) ResetUserPassword(ctx context.Context, meta RequestMeta, actorID, targetID uint64) (*ResetPasswordResult, error) {
	if _, err := s.findUser(ctx, targetID); err != nil {
		return nil, err
	}
	if err := s.ensureCanManage(ctx, actorID, targetID); err != nil {
		return nil, err
	}
	password, err := auth.RandomPassword(16)
	if err != nil {
		return nil, err
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return nil, err
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.UpdateFields(ctx, targetID, map[string]any{
			"password_hash":        hash,
			"must_change_password": true,
		}); err != nil {
			return err
		}
		if err := tx.Tokens.RevokeAllForUser(ctx, targetID, time.Now()); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, actorID, "admin.user_reset_password", "user", targetID, nil)
		return nil
	})
	if err != nil {
		return nil, err
	}
	u, err := s.findUser(ctx, targetID)
	if err != nil {
		return nil, err
	}
	return &ResetPasswordResult{User: s.toAdminUserDTO(ctx, u), InitialPassword: password}, nil
}

// DeleteUser 软删除用户并吊销其全部会话与角色绑定。
func (s *AdminService) DeleteUser(ctx context.Context, meta RequestMeta, actorID, targetID uint64) error {
	if actorID == targetID {
		return validationError("不能删除当前登录账号")
	}
	if _, err := s.findUser(ctx, targetID); err != nil {
		return err
	}
	if err := s.ensureCanManage(ctx, actorID, targetID); err != nil {
		return err
	}
	targetSuper, err := s.userIsSuper(ctx, targetID)
	if err != nil {
		return err
	}
	if targetSuper {
		others, err := s.store.Users.CountUsersWithRole(ctx, model.RoleSuperAdmin, targetID)
		if err != nil {
			return err
		}
		if others == 0 {
			return validationError("至少保留一个超级管理员")
		}
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Tokens.RevokeAllForUser(ctx, targetID, time.Now()); err != nil {
			return err
		}
		if err := tx.Users.SoftDelete(ctx, targetID); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, actorID, "admin.user_delete", "user", targetID, nil)
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.rbac.SetUserRoles(targetID, nil); err != nil {
		return err
	}
	return nil
}

// SetUserQuota 设置用户在某存储策略上的配额（quota_bytes=0 表示不限）。
func (s *AdminService) SetUserQuota(ctx context.Context, meta RequestMeta, actorID, targetID, policyID uint64, quotaBytes int64) (*QuotaSummary, error) {
	if quotaBytes < 0 {
		return nil, validationError("配额不能为负数")
	}
	if _, err := s.findUser(ctx, targetID); err != nil {
		return nil, err
	}
	if err := s.ensureCanManage(ctx, actorID, targetID); err != nil {
		return nil, err
	}
	// 配额记录键：policy_id=0 或全局存储池 → 系统分配空间（policy_id=0，合并记账）；
	// 个人存储 → 仅允许该用户自己的个人策略。
	var policy *model.StoragePolicy
	if policyID == 0 {
		policy = &model.StoragePolicy{ID: 0, OwnerID: 0}
	} else {
		p, err := s.store.Policies.FindByID(ctx, policyID)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrPolicyNotFound
			}
			return nil, err
		}
		if p.OwnerID != 0 && p.OwnerID != targetID {
			return nil, errs.ErrPolicyNotFound
		}
		policy = p
	}
	quotaKey := policy.ID
	if policy.OwnerID == 0 {
		quotaKey = 0
	}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Quotas.UpsertQuota(ctx, targetID, quotaKey, quotaBytes); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, actorID, "admin.user_quota", "user", targetID, map[string]any{"policy_id": quotaKey, "quota_bytes": quotaBytes})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.users.Quota(ctx, targetID)
}

// ListRoles 返回全部角色（含权限点与关联用户数）。
func (s *AdminService) ListRoles(ctx context.Context) ([]RoleDTO, error) {
	roles, err := s.store.Roles.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RoleDTO, 0, len(roles))
	for i := range roles {
		dto, err := s.toRoleDTO(ctx, &roles[i])
		if err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	return out, nil
}

func (s *AdminService) toRoleDTO(ctx context.Context, role *model.Role) (RoleDTO, error) {
	perms, err := s.rbac.GetRolePermissions(role.Name)
	if err != nil {
		return RoleDTO{}, err
	}
	keys := make([]string, 0, len(perms))
	for _, p := range perms {
		keys = append(keys, p.Key())
	}
	count, err := s.store.Roles.CountUsers(ctx, role.ID)
	if err != nil {
		return RoleDTO{}, err
	}
	return RoleDTO{
		ID:          role.ID,
		Name:        role.Name,
		DisplayName: role.DisplayName,
		Description: role.Description,
		IsBuiltin:   role.IsBuiltin,
		Wildcard:    role.Name == model.RoleSuperAdmin,
		Permissions: keys,
		UserCount:   count,
		CreatedAt:   role.CreatedAt,
	}, nil
}

// CreateRoleInput 是 POST /admin/roles 的输入。
type CreateRoleInput struct {
	Name        string
	DisplayName string
	Description string
	Permissions []string
}

// CreateRole 创建自定义角色并设置权限点。
func (s *AdminService) CreateRole(ctx context.Context, meta RequestMeta, actorID uint64, in CreateRoleInput) (*RoleDTO, error) {
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if !roleNamePattern.MatchString(name) {
		return nil, validationError("角色标识需为 2-32 位小写字母、数字或下划线，且以字母开头")
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > 64 {
		return nil, validationError("角色名称长度需为 1-64 个字符")
	}
	desc := strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(desc) > 255 {
		return nil, validationError("角色描述不能超过 255 个字符")
	}
	perms, err := parsePermissionKeys(in.Permissions)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.Roles.FindByName(ctx, name); err == nil {
		return nil, errs.ErrRoleNameExists
	} else if !repository.IsNotFound(err) {
		return nil, err
	}
	role := &model.Role{Name: name, DisplayName: displayName, Description: desc, IsBuiltin: false}
	if err := s.store.Roles.Create(ctx, role); err != nil {
		return nil, err
	}
	if err := s.rbac.SetRolePermissions(role.Name, perms); err != nil {
		_ = s.store.Roles.Delete(ctx, role.ID)
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "admin.role_create", "role", role.ID, map[string]any{"name": name, "permissions": permissionKeys(perms)})
	dto, err := s.toRoleDTO(ctx, role)
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// UpdateRoleInput 是 PUT /admin/roles/:id 的输入（nil 表示不修改）。
type UpdateRoleInput struct {
	Name        *string
	DisplayName *string
	Description *string
}

// UpdateRole 修改角色名称（仅自定义角色）/ 显示名 / 描述。
func (s *AdminService) UpdateRole(ctx context.Context, meta RequestMeta, actorID, roleID uint64, in UpdateRoleInput) (*RoleDTO, error) {
	role, err := s.store.Roles.FindByID(ctx, roleID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrRoleNotFound
		}
		return nil, err
	}
	oldName := role.Name
	newName := oldName
	if in.Name != nil {
		candidate := strings.ToLower(strings.TrimSpace(*in.Name))
		if candidate != oldName {
			if role.IsBuiltin {
				return nil, validationError("内置角色标识不可修改")
			}
			if !roleNamePattern.MatchString(candidate) {
				return nil, validationError("角色标识需为 2-32 位小写字母、数字或下划线，且以字母开头")
			}
			if _, err := s.store.Roles.FindByName(ctx, candidate); err == nil {
				return nil, errs.ErrRoleNameExists
			} else if !repository.IsNotFound(err) {
				return nil, err
			}
			newName = candidate
			role.Name = candidate
		}
	}
	if in.DisplayName != nil {
		displayName := strings.TrimSpace(*in.DisplayName)
		if displayName == "" || utf8.RuneCountInString(displayName) > 64 {
			return nil, validationError("角色名称长度需为 1-64 个字符")
		}
		role.DisplayName = displayName
	}
	if in.Description != nil {
		desc := strings.TrimSpace(*in.Description)
		if utf8.RuneCountInString(desc) > 255 {
			return nil, validationError("角色描述不能超过 255 个字符")
		}
		role.Description = desc
	}
	if err := s.store.Roles.Update(ctx, role); err != nil {
		return nil, err
	}
	if newName != oldName {
		if err := s.rbac.RenameRole(oldName, newName); err != nil {
			return nil, err
		}
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "admin.role_update", "role", role.ID, map[string]any{"name": newName})
	dto, err := s.toRoleDTO(ctx, role)
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// DeleteRole 删除自定义角色（内置角色与被用户使用的角色不可删）。
func (s *AdminService) DeleteRole(ctx context.Context, meta RequestMeta, actorID, roleID uint64) error {
	role, err := s.store.Roles.FindByID(ctx, roleID)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrRoleNotFound
		}
		return err
	}
	if role.IsBuiltin {
		return errs.ErrRoleBuiltin
	}
	count, err := s.store.Roles.CountUsers(ctx, role.ID)
	if err != nil {
		return err
	}
	if count > 0 {
		return errs.ErrRoleInUse
	}
	if err := s.rbac.DeleteRole(role.Name); err != nil {
		return err
	}
	if err := s.store.Roles.Delete(ctx, role.ID); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "admin.role_delete", "role", role.ID, map[string]any{"name": role.Name})
	return nil
}

// SetRolePermissions 覆盖角色权限点（super_admin 不可修改）。
func (s *AdminService) SetRolePermissions(ctx context.Context, meta RequestMeta, actorID, roleID uint64, keys []string) (*RoleDTO, error) {
	role, err := s.store.Roles.FindByID(ctx, roleID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrRoleNotFound
		}
		return nil, err
	}
	if role.Name == model.RoleSuperAdmin {
		return nil, validationError("超级管理员权限不可修改")
	}
	perms, err := parsePermissionKeys(keys)
	if err != nil {
		return nil, err
	}
	if err := s.rbac.SetRolePermissions(role.Name, perms); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "admin.role_permissions", "role", role.ID, map[string]any{"permissions": permissionKeys(perms)})
	dto, err := s.toRoleDTO(ctx, role)
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// ListPermissions 返回权限点目录（供角色权限矩阵使用）。
func (s *AdminService) ListPermissions() []auth.Permission {
	return auth.AllPermissions()
}

func parsePermissionKeys(keys []string) ([]auth.Permission, error) {
	seen := make(map[string]struct{}, len(keys))
	perms := make([]auth.Permission, 0, len(keys))
	for _, k := range keys {
		p, err := auth.ParsePermission(k)
		if err != nil {
			return nil, validationError(fmt.Sprintf("无效的权限点: %s", k))
		}
		if _, dup := seen[p.Key()]; dup {
			continue
		}
		seen[p.Key()] = struct{}{}
		perms = append(perms, p)
	}
	return perms, nil
}

func permissionKeys(perms []auth.Permission) []string {
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		out = append(out, p.Key())
	}
	return out
}

func normalizeRoleNames(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
