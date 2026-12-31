package auth

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/casbin/casbin/v2"
	casbinmodel "github.com/casbin/casbin/v2/model"
	gormadapter "github.com/casbin/gorm-adapter/v3"
	"gorm.io/gorm"

	"panlite/internal/model"
)

// casbinModel 为功能权限模型（docs/07 §3.1）。
// 在文档模型基础上追加 `|| g(r.sub, "super_admin")`，实现超级管理员通配；
// 多角色权限由 Casbin 自动取并集。
const casbinModel = `
[request_definition]
r = sub, obj, act

[policy_definition]
p = sub, obj, act

[role_definition]
g = _, _

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = (g(r.sub, p.sub) && r.obj == p.obj && r.act == p.act) || g(r.sub, "super_admin")
`

// Permission 是一个功能权限点（资源:操作）。
type Permission struct {
	Resource string `json:"resource"`
	Action   string `json:"action"`
	Name     string `json:"name"`
	Group    string `json:"group"`
}

// Key 返回权限点的标准字符串形式 resource:action。
func (p Permission) Key() string { return p.Resource + ":" + p.Action }

// PermissionCatalog 是系统全部功能权限点（资源:操作，docs/01 FR-02、docs/07 §3.1）。
var PermissionCatalog = []Permission{
	{Resource: "dashboard", Action: "view", Name: "查看仪表盘", Group: "管理"},
	{Resource: "user", Action: "manage", Name: "用户管理", Group: "管理"},
	{Resource: "role", Action: "manage", Name: "角色与权限管理", Group: "管理"},
	{Resource: "quota", Action: "manage", Name: "配额管理", Group: "管理"},
	{Resource: "storage", Action: "manage", Name: "存储策略管理", Group: "管理"},
	{Resource: "setting", Action: "manage", Name: "系统设置", Group: "管理"},
	{Resource: "audit", Action: "view", Name: "查看审计日志", Group: "管理"},
	{Resource: "task", Action: "view", Name: "查看任务中心", Group: "管理"},
	{Resource: "file", Action: "read", Name: "读取 / 下载文件", Group: "文件与协作"},
	{Resource: "file", Action: "write", Name: "上传 / 编辑 / 删除文件", Group: "文件与协作"},
	{Resource: "note", Action: "read", Name: "读取便签", Group: "文件与协作"},
	{Resource: "note", Action: "write", Name: "创建 / 编辑便签", Group: "文件与协作"},
	{Resource: "share", Action: "create", Name: "创建分享", Group: "文件与协作"},
	{Resource: "share", Action: "read", Name: "查看与管理分享", Group: "文件与协作"},
	// share:direct 为直链分享（对象存储风格）的独立权限：普通用户默认没有，仅内置 admin / super_admin 自动拥有，或由管理员在角色权限矩阵中显式授予。
	{Resource: "share", Action: "direct", Name: "创建直链分享", Group: "文件与协作"},
	{Resource: "chat", Action: "read", Name: "查看聊天会话与消息", Group: "文件与协作"},
	{Resource: "chat", Action: "create", Name: "发起会话 / 群聊", Group: "文件与协作"},
	{Resource: "chat", Action: "write", Name: "发送消息 / 管理会话", Group: "文件与协作"},
	{Resource: "offline", Action: "use", Name: "使用离线下载", Group: "文件与协作"},
}

// RoleDefinition 是内置角色定义与默认权限集。
type RoleDefinition struct {
	Name        string
	DisplayName string
	Description string
	// Wildcard 为 true 表示超级管理员（Casbin 通配，不受策略表限制）。
	Wildcard    bool
	Permissions []Permission
}

var permissionIndex = func() map[string]int {
	idx := make(map[string]int, len(PermissionCatalog))
	for i, p := range PermissionCatalog {
		idx[p.Key()] = i
	}
	return idx
}()

// LookupPermission 按 resource/action 查找权限点定义。
func LookupPermission(resource, action string) (Permission, bool) {
	i, ok := permissionIndex[resource+":"+action]
	if !ok {
		return Permission{}, false
	}
	return PermissionCatalog[i], true
}

// ParsePermission 解析 "resource:action" 形式的权限点字符串。
func ParsePermission(key string) (Permission, error) {
	parts := strings.Split(strings.TrimSpace(key), ":")
	if len(parts) != 2 {
		return Permission{}, fmt.Errorf("权限点格式非法: %q", key)
	}
	p, ok := LookupPermission(parts[0], parts[1])
	if !ok {
		return Permission{}, fmt.Errorf("未知权限点: %q", key)
	}
	return p, nil
}

// AllPermissions 返回权限点目录副本（按目录顺序）。
func AllPermissions() []Permission {
	out := make([]Permission, len(PermissionCatalog))
	copy(out, PermissionCatalog)
	return out
}

func permissionsByKeys(keys ...string) []Permission {
	out := make([]Permission, 0, len(keys))
	for _, k := range keys {
		if p, err := ParsePermission(k); err == nil {
			out = append(out, p)
		}
	}
	return out
}

var userDefaultPermissions = permissionsByKeys(
	"file:read", "file:write", "note:read", "note:write", "share:create", "share:read",
	"chat:read", "chat:create", "chat:write",
)

// BuiltinRoleDefinitions 返回内置角色（docs/01 §3）：super_admin / admin / user / guest。
// admin 具备全部管理权限与用户侧权限（数据仍受 service 层所有权约束，默认不可查看他人隐私空间）。
func BuiltinRoleDefinitions() []RoleDefinition {
	return []RoleDefinition{
		{
			Name:        model.RoleSuperAdmin,
			DisplayName: "超级管理员",
			Description: "系统拥有者，内置不可删除，拥有全部权限",
			Wildcard:    true,
			Permissions: AllPermissions(),
		},
		{
			Name:        model.RoleAdmin,
			DisplayName: "管理员",
			Description: "运营管理者，可管理用户、配额、存储与系统设置；默认不可查看他人隐私内容",
			Permissions: AllPermissions(),
		},
		{
			Name:        model.RoleUser,
			DisplayName: "普通用户",
			Description: "默认注册角色，管理自己的文件、便签与分享",
			Permissions: userDefaultPermissions,
		},
		{
			Name:        model.RoleGuest,
			DisplayName: "访客",
			Description: "受限账号，仅可访问被公开分享的内容",
			Permissions: []Permission{},
		},
	}
}

// RBAC 封装 Casbin SyncedEnforcer（策略持久化到 casbin_rule 表）。
type RBAC struct {
	enforcer *casbin.SyncedEnforcer
	mu       sync.Mutex // 保护复合变更操作（多条策略增删需原子完成）
}

// NewRBAC 基于业务数据库创建 Casbin 执行器（gorm-adapter 复用同一 *gorm.DB）。
func NewRBAC(db *gorm.DB) (*RBAC, error) {
	adapter, err := gormadapter.NewAdapterByDB(db)
	if err != nil {
		return nil, fmt.Errorf("初始化 Casbin 适配器: %w", err)
	}
	m, err := casbinmodel.NewModelFromString(casbinModel)
	if err != nil {
		return nil, fmt.Errorf("解析 Casbin 模型: %w", err)
	}
	enforcer, err := casbin.NewSyncedEnforcer(m, adapter)
	if err != nil {
		return nil, fmt.Errorf("初始化 Casbin 执行器: %w", err)
	}
	return &RBAC{enforcer: enforcer}, nil
}

// EnsureDefaults 幂等写入内置角色的默认策略（不覆盖管理员后续调整）。
func (r *RBAC) EnsureDefaults() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, role := range BuiltinRoleDefinitions() {
		if role.Wildcard {
			continue // super_admin 由模型通配，不落具体策略
		}
		for _, perm := range role.Permissions {
			has, err := r.enforcer.HasPolicy(role.Name, perm.Resource, perm.Action)
			if err != nil {
				return fmt.Errorf("检查默认策略: %w", err)
			}
			if has {
				continue
			}
			if _, err := r.enforcer.AddPolicy(role.Name, perm.Resource, perm.Action); err != nil {
				return fmt.Errorf("写入默认策略 %s %s:%s: %w", role.Name, perm.Resource, perm.Action, err)
			}
		}
	}
	return nil
}

// Enforce 判断用户是否拥有指定功能权限。
func (r *RBAC) Enforce(userID uint64, resource, action string) (bool, error) {
	ok, err := r.enforcer.Enforce(strconv.FormatUint(userID, 10), resource, action)
	if err != nil {
		return false, fmt.Errorf("权限判定: %w", err)
	}
	return ok, nil
}

// HasRole 判断用户是否拥有指定角色（含继承）。
func (r *RBAC) HasRole(userID uint64, role string) (bool, error) {
	ok, err := r.enforcer.HasRoleForUser(strconv.FormatUint(userID, 10), role)
	if err != nil {
		return false, fmt.Errorf("角色判定: %w", err)
	}
	return ok, nil
}

// GetRolesForUser 返回用户的角色名列表。
func (r *RBAC) GetRolesForUser(userID uint64) ([]string, error) {
	roles, err := r.enforcer.GetRolesForUser(strconv.FormatUint(userID, 10))
	if err != nil {
		return nil, fmt.Errorf("读取用户角色: %w", err)
	}
	sort.Strings(roles)
	return roles, nil
}

// SetUserRoles 覆盖用户角色（先清空旧 g 规则再写入新规则）。
func (r *RBAC) SetUserRoles(userID uint64, roles []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	uid := strconv.FormatUint(userID, 10)
	if _, err := r.enforcer.DeleteRolesForUser(uid); err != nil {
		return fmt.Errorf("清空用户角色: %w", err)
	}
	for _, role := range roles {
		if _, err := r.enforcer.AddRoleForUser(uid, role); err != nil {
			return fmt.Errorf("授予用户角色 %s: %w", role, err)
		}
	}
	return nil
}

// AddRoleForUser 为用户追加一个角色（幂等）。
func (r *RBAC) AddRoleForUser(userID uint64, role string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	uid := strconv.FormatUint(userID, 10)
	has, err := r.enforcer.HasRoleForUser(uid, role)
	if err != nil {
		return fmt.Errorf("检查用户角色: %w", err)
	}
	if has {
		return nil
	}
	if _, err := r.enforcer.AddRoleForUser(uid, role); err != nil {
		return fmt.Errorf("授予用户角色 %s: %w", role, err)
	}
	return nil
}

// GetUsersForRole 返回拥有指定角色的用户 ID 字符串列表。
func (r *RBAC) GetUsersForRole(role string) ([]string, error) {
	users, err := r.enforcer.GetUsersForRole(role)
	if err != nil {
		return nil, fmt.Errorf("读取角色用户: %w", err)
	}
	return users, nil
}

// GetUserPermissions 返回用户的有效权限点（多角色取并集；super_admin 为全部权限）。
func (r *RBAC) GetUserPermissions(userID uint64) ([]Permission, error) {
	isSuper, err := r.HasRole(userID, model.RoleSuperAdmin)
	if err != nil {
		return nil, err
	}
	if isSuper {
		return AllPermissions(), nil
	}
	rules, err := r.enforcer.GetImplicitPermissionsForUser(strconv.FormatUint(userID, 10))
	if err != nil {
		return nil, fmt.Errorf("读取用户权限: %w", err)
	}
	return permissionsFromRules(rules), nil
}

// GetRolePermissions 返回角色的权限点（super_admin 返回全部权限目录）。
func (r *RBAC) GetRolePermissions(role string) ([]Permission, error) {
	if role == model.RoleSuperAdmin {
		return AllPermissions(), nil
	}
	rules, err := r.enforcer.GetPermissionsForUser(role)
	if err != nil {
		return nil, fmt.Errorf("读取角色权限: %w", err)
	}
	return permissionsFromRules(rules), nil
}

// SetRolePermissions 覆盖角色的功能权限（super_admin 由通配实现，禁止修改）。
func (r *RBAC) SetRolePermissions(role string, perms []Permission) error {
	if role == model.RoleSuperAdmin {
		return errors.New("super_admin 权限不可修改")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.enforcer.DeletePermissionsForUser(role); err != nil {
		return fmt.Errorf("清空角色权限: %w", err)
	}
	for _, p := range perms {
		if _, err := r.enforcer.AddPolicy(role, p.Resource, p.Action); err != nil {
			return fmt.Errorf("写入角色权限 %s:%s: %w", p.Resource, p.Action, err)
		}
	}
	return nil
}

// RenameRole 将自定义角色改名，并同步其权限策略与用户角色绑定。
func (r *RBAC) RenameRole(oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	if oldName == model.RoleSuperAdmin || newName == model.RoleSuperAdmin {
		return errors.New("super_admin 角色不可重命名")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	perms, err := r.enforcer.GetPermissionsForUser(oldName)
	if err != nil {
		return fmt.Errorf("读取待改名角色权限: %w", err)
	}
	users, err := r.enforcer.GetUsersForRole(oldName)
	if err != nil {
		return fmt.Errorf("读取待改名角色用户: %w", err)
	}
	if _, err := r.enforcer.DeleteRole(oldName); err != nil {
		return fmt.Errorf("清理旧角色策略: %w", err)
	}
	for _, rule := range perms {
		if len(rule) < 3 {
			continue
		}
		if _, err := r.enforcer.AddPolicy(newName, rule[1], rule[2]); err != nil {
			return fmt.Errorf("迁移角色权限: %w", err)
		}
	}
	for _, uid := range users {
		if _, err := r.enforcer.AddRoleForUser(uid, newName); err != nil {
			return fmt.Errorf("迁移用户角色绑定: %w", err)
		}
	}
	return nil
}

// DeleteRole 删除角色及其全部权限策略与用户绑定。
func (r *RBAC) DeleteRole(role string) error {
	if role == model.RoleSuperAdmin {
		return errors.New("super_admin 角色不可删除")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.enforcer.DeleteRole(role); err != nil {
		return fmt.Errorf("删除角色策略: %w", err)
	}
	return nil
}

func permissionsFromRules(rules [][]string) []Permission {
	seen := make(map[string]struct{}, len(rules))
	out := make([]Permission, 0, len(rules))
	for _, rule := range rules {
		if len(rule) < 3 {
			continue
		}
		p, ok := LookupPermission(rule[1], rule[2])
		if !ok {
			continue
		}
		if _, dup := seen[p.Key()]; dup {
			continue
		}
		seen[p.Key()] = struct{}{}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return permissionIndex[out[i].Key()] < permissionIndex[out[j].Key()]
	})
	return out
}
