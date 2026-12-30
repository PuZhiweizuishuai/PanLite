package auth_test

import (
	"path/filepath"
	"testing"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	"panlite/internal/repository"
)

func newTestRBAC(t *testing.T) *auth.RBAC {
	t.Helper()
	cfg := config.Default().Database
	cfg.SQLite.Path = filepath.Join(t.TempDir(), "rbac.db")
	db, err := repository.Open(cfg)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := repository.Migrate(db, cfg); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rbac, err := auth.NewRBAC(db)
	if err != nil {
		t.Fatalf("NewRBAC() error = %v", err)
	}
	if err := rbac.EnsureDefaults(); err != nil {
		t.Fatalf("EnsureDefaults() error = %v", err)
	}
	return rbac
}

func TestRBACBuiltinRoles(t *testing.T) {
	rbac := newTestRBAC(t)
	if err := rbac.SetUserRoles(10, []string{model.RoleUser}); err != nil {
		t.Fatal(err)
	}
	if err := rbac.SetUserRoles(11, []string{model.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if err := rbac.SetUserRoles(12, []string{model.RoleGuest}); err != nil {
		t.Fatal(err)
	}
	if err := rbac.SetUserRoles(13, []string{model.RoleSuperAdmin}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		userID   uint64
		resource string
		action   string
		want     bool
	}{
		{10, "file", "write", true},
		{10, "file", "read", true},
		{10, "share", "create", true},
		{10, "user", "manage", false},
		{10, "setting", "manage", false},
		{11, "user", "manage", true},
		{11, "role", "manage", true},
		{11, "setting", "manage", true},
		{11, "audit", "view", true},
		{11, "file", "write", true},
		{12, "file", "read", false},
		{12, "user", "manage", false},
		// super_admin 通配：即使未落任何 p 规则也全部通过
		{13, "anything", "whatever", true},
		{999, "file", "read", false},
	}
	for _, tc := range cases {
		got, err := rbac.Enforce(tc.userID, tc.resource, tc.action)
		if err != nil {
			t.Fatalf("Enforce(%d,%s,%s) error = %v", tc.userID, tc.resource, tc.action, err)
		}
		if got != tc.want {
			t.Fatalf("Enforce(%d,%s,%s) = %v, want %v", tc.userID, tc.resource, tc.action, got, tc.want)
		}
	}
}

func TestRBACMultiRoleUnionAndCustomRole(t *testing.T) {
	rbac := newTestRBAC(t)

	// 多角色权限取并集：guest + 自定义角色（仅 file:read）
	perms, err := auth.ParsePermission("file:read")
	if err != nil {
		t.Fatal(err)
	}
	if err := rbac.SetRolePermissions("auditor", []auth.Permission{perms}); err != nil {
		t.Fatalf("SetRolePermissions() error = %v", err)
	}
	if err := rbac.SetUserRoles(20, []string{model.RoleGuest, "auditor"}); err != nil {
		t.Fatal(err)
	}
	got, _ := rbac.GetUserPermissions(20)
	if len(got) != 1 || got[0].Key() != "file:read" {
		t.Fatalf("unexpected union permissions: %+v", got)
	}
	ok, _ := rbac.Enforce(20, "file", "read")
	if !ok {
		t.Fatal("多角色并集应允许 file:read")
	}
	ok, _ = rbac.Enforce(20, "file", "write")
	if ok {
		t.Fatal("多角色并集不应允许 file:write")
	}

	// 角色改名后权限与用户绑定应保留
	if err := rbac.RenameRole("auditor", "reviewer"); err != nil {
		t.Fatalf("RenameRole() error = %v", err)
	}
	ok, _ = rbac.Enforce(20, "file", "read")
	if !ok {
		t.Fatal("改名后原有用户应继承新角色权限")
	}
	if rolePerms, _ := rbac.GetRolePermissions("auditor"); len(rolePerms) != 0 {
		t.Fatalf("旧角色权限应已清理: %+v", rolePerms)
	}

	// 删除角色后绑定与权限一并清除
	if err := rbac.DeleteRole("reviewer"); err != nil {
		t.Fatalf("DeleteRole() error = %v", err)
	}
	ok, _ = rbac.Enforce(20, "file", "read")
	if ok {
		t.Fatal("删除角色后不应再拥有权限")
	}
}

func TestRBACRolePermissionUpdates(t *testing.T) {
	rbac := newTestRBAC(t)
	if err := rbac.SetUserRoles(30, []string{model.RoleUser}); err != nil {
		t.Fatal(err)
	}
	// 收窄 user 角色默认权限：移除 file:write 后立即生效
	var narrowed []auth.Permission
	for _, key := range []string{"file:read", "note:read", "note:write", "share:create", "share:read"} {
		p, _ := auth.ParsePermission(key)
		narrowed = append(narrowed, p)
	}
	if err := rbac.SetRolePermissions(model.RoleUser, narrowed); err != nil {
		t.Fatalf("SetRolePermissions() error = %v", err)
	}
	if ok, _ := rbac.Enforce(30, "file", "write"); ok {
		t.Fatal("收窄后应拒绝 file:write")
	}
	if ok, _ := rbac.Enforce(30, "file", "read"); !ok {
		t.Fatal("收窄后应保留 file:read")
	}
	if err := rbac.SetRolePermissions(model.RoleSuperAdmin, nil); err == nil {
		t.Fatal("super_admin 权限修改应被拒绝")
	}
	if err := rbac.DeleteRole(model.RoleSuperAdmin); err == nil {
		t.Fatal("super_admin 删除应被拒绝")
	}
}

func TestRBACRolePermissionsCatalog(t *testing.T) {
	rbac := newTestRBAC(t)
	adminPerms, err := rbac.GetRolePermissions(model.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if len(adminPerms) != len(auth.AllPermissions()) {
		t.Fatalf("admin 默认应拥有全部权限目录，got %d want %d", len(adminPerms), len(auth.AllPermissions()))
	}
	superPerms, err := rbac.GetRolePermissions(model.RoleSuperAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if len(superPerms) != len(auth.AllPermissions()) {
		t.Fatalf("super_admin 应返回全部权限目录")
	}
	userPerms, err := rbac.GetRolePermissions(model.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(userPerms) != 9 {
		t.Fatalf("user 默认权限数 = %d, want 9", len(userPerms))
	}
	var hasChat bool
	for _, p := range userPerms {
		if p.Key() == "chat:read" {
			hasChat = true
		}
	}
	if !hasChat {
		t.Fatal("user 默认权限应包含 chat:read")
	}
	guestPerms, err := rbac.GetRolePermissions(model.RoleGuest)
	if err != nil {
		t.Fatal(err)
	}
	if len(guestPerms) != 0 {
		t.Fatalf("guest 默认权限数 = %d, want 0", len(guestPerms))
	}
}
