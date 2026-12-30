package server

import (
	"net/http"
	"strconv"
	"testing"
)

type testAdminUserPage struct {
	Items    []testAdminUser `json:"items"`
	Total    int64           `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
}

func TestAdminUserManagementAndQuota(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	superAdmin, admin := createAdminSession(t, srv, h)

	// 管理员创建用户（指定密码）
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "managed", "password": "InitPass!234", "nickname": "被管用户", "email": "managed@example.com",
	}, admin.AccessToken)
	expectOK(t, rec, env)
	created := mustData[testCreateUserResult](t, env)
	if created.User.ID == 0 || created.User.Username != "managed" || created.InitialPassword != "" {
		t.Fatalf("创建用户返回异常: %+v", created)
	}
	if len(created.User.Roles) != 1 || created.User.Roles[0].Name != "user" {
		t.Fatalf("默认角色应为 user: %+v", created.User.Roles)
	}
	managedID := created.User.ID
	managedIDStr := strconv.FormatUint(managedID, 10)

	// 不指定密码 → 生成初始密码并强制首登改密
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "generated", "roles": []string{"user"},
	}, admin.AccessToken)
	expectOK(t, rec, env)
	generated := mustData[testCreateUserResult](t, env)
	if len(generated.InitialPassword) != 16 || !generated.User.MustChangePassword {
		t.Fatalf("系统生成密码结果异常: %+v", generated)
	}

	// 列表 + 关键词搜索 + 分页
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/users?keyword=managed&page=1&page_size=10", nil, admin.AccessToken)
	expectOK(t, rec, env)
	page := mustData[testAdminUserPage](t, env)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Username != "managed" || page.Page != 1 || page.PageSize != 10 {
		t.Fatalf("用户列表异常: %+v", page)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/users?status=disabled", nil, admin.AccessToken)
	expectOK(t, rec, env)
	if p := mustData[testAdminUserPage](t, env); p.Total != 0 {
		t.Fatalf("禁用用户数应为 0: %+v", p)
	}

	// 被管用户登录并查看默认配额（不限）
	rec, env = loginUser(t, h, "managed", "InitPass!234")
	expectOK(t, rec, env)
	managed := mustData[testAuthResult](t, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/quota", nil, managed.AccessToken)
	expectOK(t, rec, env)
	quota := mustData[testQuotaSummary](t, env)
	if len(quota.Items) != 1 || !quota.Items[0].Unlimited || quota.TotalQuotaBytes != 0 {
		t.Fatalf("默认配额异常: %+v", quota)
	}

	// 管理员设置配额（1MiB，policy_id=0 使用默认策略）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/quota", map[string]any{
		"policy_id": 0, "quota_bytes": 1048576,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	updatedQuota := mustData[testQuotaSummary](t, env)
	if len(updatedQuota.Items) != 1 || updatedQuota.Items[0].QuotaBytes != 1048576 || updatedQuota.Items[0].Unlimited || updatedQuota.TotalQuotaBytes != 1048576 {
		t.Fatalf("设置配额结果异常: %+v", updatedQuota)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/quota", nil, managed.AccessToken)
	expectOK(t, rec, env)
	if q := mustData[testQuotaSummary](t, env); q.Items[0].QuotaBytes != 1048576 || q.Unlimited {
		t.Fatalf("用户侧配额未生效: %+v", q)
	}
	// 负数配额 / 不存在的策略
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/quota", map[string]any{"quota_bytes": -1}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/quota", map[string]any{"policy_id": 999, "quota_bytes": 1}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)
	// 恢复不限
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/quota", map[string]any{"quota_bytes": 0}, admin.AccessToken)
	expectOK(t, rec, env)

	// 调整角色：授予 admin 后立即可访问管理接口
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/roles", map[string]any{"roles": []string{"admin"}}, admin.AccessToken)
	expectOK(t, rec, env)
	if u := mustData[testAdminUser](t, env); len(u.Roles) != 1 || u.Roles[0].Name != "admin" {
		t.Fatalf("角色更新异常: %+v", u.Roles)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/users", nil, managed.AccessToken)
	expectOK(t, rec, env)
	// 降权为 user + guest 后立即 403（多角色取并集仍无管理权限）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/roles", map[string]any{"roles": []string{"user", "guest"}}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/users", nil, managed.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)
	// 空角色 / 不存在角色
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/roles", map[string]any{"roles": []string{}}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/roles", map[string]any{"roles": []string{"ghost"}}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 禁用用户：已有 access token 立即失效（403/10005），refresh 也被吊销
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/status", map[string]any{"status": "disabled"}, admin.AccessToken)
	expectOK(t, rec, env)
	if u := mustData[testAdminUser](t, env); u.Status != "disabled" {
		t.Fatalf("状态未更新: %+v", u)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, managed.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 10005)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": managed.RefreshToken}, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10003)
	rec, env = loginUser(t, h, "managed", "InitPass!234")
	expectErr(t, rec, env, http.StatusForbidden, 10005)

	// 恢复启用后可登录
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr+"/status", map[string]any{"status": "active"}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = loginUser(t, h, "managed", "InitPass!234")
	expectOK(t, rec, env)

	// 管理员重置密码：返回随机新密码、强制改密、旧密码与旧会话失效
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/users/"+managedIDStr+"/reset-password", nil, admin.AccessToken)
	expectOK(t, rec, env)
	reset := mustData[testResetResult](t, env)
	if len(reset.InitialPassword) != 16 || !reset.User.MustChangePassword {
		t.Fatalf("重置密码结果异常: %+v", reset)
	}
	rec, env = loginUser(t, h, "managed", "InitPass!234")
	expectErr(t, rec, env, http.StatusBadRequest, 10002)
	rec, env = loginUser(t, h, "managed", reset.InitialPassword)
	expectOK(t, rec, env)
	if res := mustData[testAuthResult](t, env); !res.User.MustChangePassword {
		t.Fatal("重置密码后应强制首登改密")
	}

	// 修改资料
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+managedIDStr, map[string]any{"nickname": "新昵称", "bio": "简介"}, admin.AccessToken)
	expectOK(t, rec, env)
	if u := mustData[testAdminUser](t, env); u.Nickname != "新昵称" || u.Bio != "简介" {
		t.Fatalf("管理员修改资料异常: %+v", u)
	}

	// 删除用户（软删除）
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/users/"+managedIDStr, nil, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/users/"+managedIDStr, nil, admin.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 20001)
	rec, env = loginUser(t, h, "managed", reset.InitialPassword)
	expectErr(t, rec, env, http.StatusBadRequest, 10002)

	// 管理员不能操作超级管理员（防越权）
	adminIDStr := strconv.FormatUint(admin.User.ID, 10)
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodDelete, "/api/v1/admin/users/1", nil},
		{http.MethodPut, "/api/v1/admin/users/1/roles", map[string]any{"roles": []string{"admin"}}},
		{http.MethodPut, "/api/v1/admin/users/1/status", map[string]any{"status": "disabled"}},
		{http.MethodPost, "/api/v1/admin/users/1/reset-password", nil},
		{http.MethodPut, "/api/v1/admin/users/" + adminIDStr + "/roles", map[string]any{"roles": []string{"user", "super_admin"}}},
		{http.MethodPost, "/api/v1/admin/users", map[string]any{"username": "evil", "password": "InitPass!234", "roles": []string{"super_admin"}}},
	} {
		rec, env = callAPI(t, h, tc.method, tc.path, tc.body, admin.AccessToken)
		expectErr(t, rec, env, http.StatusForbidden, 30002)
	}
	// 不能禁用 / 删除自己
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+adminIDStr+"/status", map[string]any{"status": "disabled"}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/users/"+adminIDStr, nil, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 超级管理员可以操作管理员账号
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+adminIDStr+"/roles", map[string]any{"roles": []string{"admin", "guest"}}, superAdmin.AccessToken)
	expectOK(t, rec, env)
	if u := mustData[testAdminUser](t, env); len(u.Roles) != 2 {
		t.Fatalf("超级管理员调整角色失败: %+v", u.Roles)
	}
}

func TestRoleManagementAndAuthorization(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	_, admin := createAdminSession(t, srv, h)

	// 创建自定义角色
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{
		"name": "auditor", "display_name": "审计员", "description": "只读审计", "permissions": []string{"file:read", "audit:view"},
	}, admin.AccessToken)
	expectOK(t, rec, env)
	role := mustData[testRole](t, env)
	if role.ID == 0 || role.Name != "auditor" || role.IsBuiltin || role.Wildcard || role.UserCount != 0 {
		t.Fatalf("创建角色返回异常: %+v", role)
	}
	if len(role.Permissions) != 2 {
		t.Fatalf("角色权限数 = %d, want 2: %v", len(role.Permissions), role.Permissions)
	}
	roleIDStr := strconv.FormatUint(role.ID, 10)

	// 重名 / 非法标识 / 非法权限点
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{"name": "auditor", "display_name": "重复"}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusConflict, 20009)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{"name": "Bad Name", "display_name": "坏名字"}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{"name": "auditor2", "display_name": "坏权限", "permissions": []string{"foo:bar"}}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 更新显示名
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/roles/"+roleIDStr, map[string]any{"display_name": "审计员2号"}, admin.AccessToken)
	expectOK(t, rec, env)
	if r := mustData[testRole](t, env); r.DisplayName != "审计员2号" || r.Name != "auditor" {
		t.Fatalf("角色更新异常: %+v", r)
	}

	// 创建用户并授予自定义角色
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "auditor1", "password": "InitPass!234", "roles": []string{"auditor"},
	}, admin.AccessToken)
	expectOK(t, rec, env)
	auditorUser := mustData[testCreateUserResult](t, env)
	auditorIDStr := strconv.FormatUint(auditorUser.User.ID, 10)
	rec, env = loginUser(t, h, "auditor1", "InitPass!234")
	expectOK(t, rec, env)
	auditorLogin := mustData[testAuthResult](t, env)
	if len(auditorLogin.User.Permissions) != 2 {
		t.Fatalf("自定义角色权限数 = %d, want 2: %v", len(auditorLogin.User.Permissions), auditorLogin.User.Permissions)
	}
	// 有 audit:view 但无 user:manage，访问管理接口仍 403
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/users", nil, auditorLogin.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 调整角色权限 → 立即生效（仅保留 file:read）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/roles/"+roleIDStr+"/permissions", map[string]any{"permissions": []string{"file:read"}}, admin.AccessToken)
	expectOK(t, rec, env)
	if r := mustData[testRole](t, env); len(r.Permissions) != 1 || r.Permissions[0] != "file:read" {
		t.Fatalf("角色权限更新异常: %+v", r.Permissions)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, auditorLogin.AccessToken)
	expectOK(t, rec, env)
	if u := mustData[testUser](t, env); len(u.Permissions) != 1 || u.Permissions[0] != "file:read" {
		t.Fatalf("用户权限未随角色更新: %v", u.Permissions)
	}

	// 自定义角色改名：权限与用户绑定保留
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/roles/"+roleIDStr, map[string]any{"name": "auditor2"}, admin.AccessToken)
	expectOK(t, rec, env)
	if r := mustData[testRole](t, env); r.Name != "auditor2" {
		t.Fatalf("角色改名失败: %+v", r)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, auditorLogin.AccessToken)
	expectOK(t, rec, env)
	if u := mustData[testUser](t, env); len(u.Permissions) != 1 || u.Permissions[0] != "file:read" {
		t.Fatalf("角色改名后权限丢失: %v", u.Permissions)
	}
	// 内置角色不可改名
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/roles", nil, admin.AccessToken)
	expectOK(t, rec, env)
	roleList := mustData[testRoleList](t, env)
	idsByName := make(map[string]uint64, len(roleList.Items))
	for _, r := range roleList.Items {
		idsByName[r.Name] = r.ID
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/roles/"+strconv.FormatUint(idsByName["user"], 10), map[string]any{"name": "member"}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 被使用的角色不可删除；内置角色不可删除；super_admin 权限不可修改
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/roles/"+roleIDStr, nil, admin.AccessToken)
	expectErr(t, rec, env, http.StatusConflict, 20008)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/roles/"+strconv.FormatUint(idsByName["user"], 10), nil, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 20007)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/roles/"+strconv.FormatUint(idsByName["super_admin"], 10)+"/permissions", map[string]any{"permissions": []string{"file:read"}}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 解除用户绑定后可删除
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/users/"+auditorIDStr+"/roles", map[string]any{"roles": []string{"user"}}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/roles/"+roleIDStr, nil, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/roles", nil, admin.AccessToken)
	expectOK(t, rec, env)
	if list := mustData[testRoleList](t, env); len(list.Items) != 4 {
		t.Fatalf("删除后角色数 = %d, want 4", len(list.Items))
	}

	// 空权限角色（JSON 返回 [] 而非 null）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{"name": "empty_role", "display_name": "空角色", "permissions": []string{}}, admin.AccessToken)
	expectOK(t, rec, env)
	emptyRole := mustData[testRole](t, env)
	if emptyRole.Permissions == nil || len(emptyRole.Permissions) != 0 {
		t.Fatalf("空角色权限应为 []: %#v", emptyRole.Permissions)
	}
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/roles/"+strconv.FormatUint(emptyRole.ID, 10), nil, admin.AccessToken)
	expectOK(t, rec, env)
}
