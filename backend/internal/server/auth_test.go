package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
)

// ---------- 测试辅助 ----------

type envelope struct {
	Code      int             `json:"code"`
	Message   string          `json:"message"`
	Data      json.RawMessage `json:"data"`
	RequestID string          `json:"request_id"`
}

type testRoleBrief struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type testUser struct {
	ID                  uint64          `json:"id"`
	Username            string          `json:"username"`
	Email               string          `json:"email"`
	Nickname            string          `json:"nickname"`
	Avatar              string          `json:"avatar"`
	Bio                 string          `json:"bio"`
	Status              string          `json:"status"`
	DefaultPolicyID     uint64          `json:"default_policy_id"`
	Language            string          `json:"language"`
	Theme               string          `json:"theme"`
	DefaultView         string          `json:"default_view"`
	MustChangePassword  bool            `json:"must_change_password"`
	LastLoginIP         string          `json:"last_login_ip"`
	LastLoginIPLocation string          `json:"last_login_ip_location"`
	Roles               []testRoleBrief `json:"roles"`
	Permissions         []string        `json:"permissions"`
}

type testAuthResult struct {
	AccessToken      string   `json:"access_token"`
	TokenType        string   `json:"token_type"`
	ExpiresIn        int64    `json:"expires_in"`
	RefreshToken     string   `json:"refresh_token"`
	RefreshExpiresIn int64    `json:"refresh_expires_in"`
	User             testUser `json:"user"`
}

type testQuotaItem struct {
	PolicyID   uint64 `json:"policy_id"`
	PolicyName string `json:"policy_name"`
	Driver     string `json:"driver"`
	QuotaBytes int64  `json:"quota_bytes"`
	UsedBytes  int64  `json:"used_bytes"`
	Unlimited  bool   `json:"unlimited"`
}

type testQuotaSummary struct {
	Items           []testQuotaItem `json:"items"`
	TotalQuotaBytes int64           `json:"total_quota_bytes"`
	TotalUsedBytes  int64           `json:"total_used_bytes"`
	Unlimited       bool            `json:"unlimited"`
}

type testSession struct {
	ID        uint64 `json:"id"`
	IP        string `json:"ip"`
	UserAgent string `json:"user_agent"`
	Current   bool   `json:"current"`
}

type testRole struct {
	ID          uint64   `json:"id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Description string   `json:"description"`
	IsBuiltin   bool     `json:"is_builtin"`
	Wildcard    bool     `json:"wildcard"`
	Permissions []string `json:"permissions"`
	UserCount   int64    `json:"user_count"`
}

type testAdminUser struct {
	testUser
	Roles []testRoleBrief `json:"roles"`
}

type testCreateUserResult struct {
	User            testAdminUser `json:"user"`
	InitialPassword string        `json:"initial_password"`
}

type testResetResult struct {
	User            testAdminUser `json:"user"`
	InitialPassword string        `json:"initial_password"`
}

type testRoleList struct {
	Items []testRole `json:"items"`
}

type testPermissionList struct {
	Items []auth.Permission `json:"items"`
}

type testSessionList struct {
	Items []testSession `json:"items"`
}

type testSystemInfo struct {
	SiteName          string `json:"site_name"`
	VditorCDN         string `json:"vditor_cdn"`
	RegisterMode      string `json:"register_mode"`
	PasswordMinLength int    `json:"password_min_length"`
	MailEnabled       bool   `json:"mail_enabled"`
}

const (
	testPassword   = "Passw0rd!23"
	testInviteCode = "PANLITE-INVITE"
)

var testPNG = func() []byte {
	b, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
	if err != nil {
		panic(err)
	}
	return b
}()

func newAuthTestServer(t *testing.T, mutate func(*config.Config)) (*Server, http.Handler) {
	t.Helper()
	cfg := config.Default()
	cfg.Server.Mode = "release"
	cfg.Auth.Argon2 = config.Argon2Config{Time: 1, MemoryMB: 8, Threads: 1}
	cfg.Auth.RegisterMode = "open"
	cfg.Auth.InviteCodes = []string{testInviteCode}
	cfg.Storage.AvatarDir = filepath.Join(t.TempDir(), "avatars")
	cfg.Storage.LocalRoot = filepath.Join(t.TempDir(), "storage")
	cfg.Server.RateLimit.Enabled = false
	if mutate != nil {
		mutate(cfg)
	}
	db := newTestDB(t)
	srv, err := New(cfg, db, discardLogger(), testWebFS())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return srv, srv.Handler()
}

func callAPI(t *testing.T, h http.Handler, method, path string, body any, accessToken string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s %s 响应不是统一 JSON 信封: %v; body=%s", method, path, err, rec.Body.String())
	}
	return rec, env
}

func mustData[T any](t *testing.T, env envelope) T {
	t.Helper()
	var out T
	if len(env.Data) == 0 || string(env.Data) == "null" {
		t.Fatalf("响应 data 为空（code=%d message=%s）", env.Code, env.Message)
	}
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("解析 data 失败: %v; data=%s", err, string(env.Data))
	}
	return out
}

func expectOK(t *testing.T, rec *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("期望 200/code=0，实际 HTTP %d code=%d message=%s; body=%s", rec.Code, env.Code, env.Message, rec.Body.String())
	}
}

func expectErr(t *testing.T, rec *httptest.ResponseRecorder, env envelope, wantStatus, wantCode int) {
	t.Helper()
	if rec.Code != wantStatus || env.Code != wantCode {
		t.Fatalf("期望 HTTP %d/code=%d，实际 HTTP %d code=%d message=%s; body=%s", wantStatus, wantCode, rec.Code, env.Code, env.Message, rec.Body.String())
	}
}

func registerUser(t *testing.T, h http.Handler, username, password, invite string) (*httptest.ResponseRecorder, testAuthResult) {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": username, "password": password, "invite_code": invite,
	}, "")
	expectOK(t, rec, env)
	return rec, mustData[testAuthResult](t, env)
}

func loginUser(t *testing.T, h http.Handler, login, password string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	return callAPI(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": login, "password": password,
	}, "")
}

func adminLogin(t *testing.T, srv *Server, h http.Handler) testAuthResult {
	t.Helper()
	password := srv.Services().Bootstrap.InitialAdminPassword
	if password == "" {
		t.Fatal("Bootstrap 未返回初始管理员密码")
	}
	rec, env := loginUser(t, h, "admin", password)
	expectOK(t, rec, env)
	return mustData[testAuthResult](t, env)
}

// createAdminSession 返回超级管理员会话与一个真正的「管理员（admin 角色）」会话，便于验证越权边界。
func createAdminSession(t *testing.T, srv *Server, h http.Handler) (superAdmin, ops testAuthResult) {
	t.Helper()
	superAdmin = adminLogin(t, srv, h)
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "ops", "password": "AdminPass!234", "roles": []string{"admin"},
	}, superAdmin.AccessToken)
	expectOK(t, rec, env)
	rec, env = loginUser(t, h, "ops", "AdminPass!234")
	expectOK(t, rec, env)
	ops = mustData[testAuthResult](t, env)
	return superAdmin, ops
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// ---------- 用例 ----------

func TestBootstrapSeedAndAdminLogin(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	b := srv.Services().Bootstrap
	if !b.SuperAdminCreated || b.SuperAdminUsername != "admin" || len(b.InitialAdminPassword) != 20 {
		t.Fatalf("unexpected bootstrap result: %+v", b)
	}
	if b.DefaultPolicyID == 0 {
		t.Fatal("应创建默认本地存储策略")
	}

	// 内置角色、默认策略、默认设置落库
	var roles []model.Role
	if err := srv.db.Order("id ASC").Find(&roles).Error; err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(roles))
	for _, r := range roles {
		names = append(names, r.Name)
		if !r.IsBuiltin {
			t.Fatalf("角色 %s 应为内置角色", r.Name)
		}
	}
	if strings.Join(names, ",") != "super_admin,admin,user,guest" {
		t.Fatalf("内置角色 = %v", names)
	}
	var policy model.StoragePolicy
	if err := srv.db.First(&policy).Error; err != nil {
		t.Fatalf("读取默认存储策略: %v", err)
	}
	if policy.Driver != "local" || !policy.IsDefault || policy.Status != model.PolicyStatusActive {
		t.Fatalf("默认存储策略异常: %+v", policy)
	}
	siteName, found, err := srv.Services().Store.Settings.GetString(t.Context(), model.SettingSiteName)
	if err != nil || !found || siteName != "PanLite" {
		t.Fatalf("默认站点名设置异常: name=%q found=%v err=%v", siteName, found, err)
	}

	// 错误密码
	rec, env := loginUser(t, h, "admin", "wrong-password")
	expectErr(t, rec, env, http.StatusBadRequest, 10002)

	// 初始密码登录：拥有 super_admin 角色、全部权限点、强制改密标记
	rec, env = loginUser(t, h, "admin", b.InitialAdminPassword)
	expectOK(t, rec, env)
	res := mustData[testAuthResult](t, env)
	if !res.User.MustChangePassword {
		t.Fatal("初始管理员应强制首登改密")
	}
	if len(res.User.Roles) != 1 || res.User.Roles[0].Name != model.RoleSuperAdmin {
		t.Fatalf("管理员角色异常: %+v", res.User.Roles)
	}
	if len(res.User.Permissions) != len(auth.AllPermissions()) {
		t.Fatalf("super_admin 权限数 = %d, want %d", len(res.User.Permissions), len(auth.AllPermissions()))
	}
	if res.TokenType != "Bearer" || res.ExpiresIn != int64((30*60)) || res.RefreshExpiresIn != int64((7*24*3600)) {
		t.Fatalf("令牌元信息异常: %+v", res)
	}
	cookie := findCookie(rec, "panlite_refresh")
	if cookie == nil || !cookie.HttpOnly || cookie.Path != "/api/v1/auth" || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("refresh Cookie 属性异常: %+v", cookie)
	}

	// 登录日志：失败 1 条 + 成功 1 条
	var logs []model.LoginLog
	if err := srv.db.Order("id ASC").Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[0].Success || logs[0].Reason != "wrong_password" || !logs[1].Success {
		t.Fatalf("登录日志异常: %+v", logs)
	}
}

func TestBootstrapIdempotent(t *testing.T) {
	cfg := config.Default()
	cfg.Server.Mode = "release"
	cfg.Auth.Argon2 = config.Argon2Config{Time: 1, MemoryMB: 8, Threads: 1}
	cfg.Storage.AvatarDir = filepath.Join(t.TempDir(), "avatars")
	cfg.Storage.LocalRoot = filepath.Join(t.TempDir(), "storage")
	db := newTestDB(t)

	first, err := New(cfg, db, discardLogger(), testWebFS())
	if err != nil {
		t.Fatalf("first New() error = %v", err)
	}
	password := first.Services().Bootstrap.InitialAdminPassword
	if !first.Services().Bootstrap.SuperAdminCreated || password == "" {
		t.Fatal("首次启动应创建超级管理员并返回初始密码")
	}

	second, err := New(cfg, db, discardLogger(), testWebFS())
	if err != nil {
		t.Fatalf("second New() error = %v", err)
	}
	if second.Services().Bootstrap.SuperAdminCreated || second.Services().Bootstrap.InitialAdminPassword != "" {
		t.Fatalf("再次启动不应重复创建管理员或输出初始密码: %+v", second.Services().Bootstrap)
	}
	// 原有初始密码仍可登录
	rec, env := loginUser(t, second.Handler(), "admin", password)
	expectOK(t, rec, env)

	// 重复启动不会产生重复角色 / 策略 / 权限策略
	var roleCount, policyCount int64
	db.Model(&model.Role{}).Count(&roleCount)
	db.Model(&model.StoragePolicy{}).Count(&policyCount)
	if roleCount != 4 || policyCount != 1 {
		t.Fatalf("重复初始化产生脏数据: roles=%d policies=%d", roleCount, policyCount)
	}
	adminPerms, err := second.Services().RBAC.GetRolePermissions(model.RoleAdmin)
	if err != nil || len(adminPerms) != len(auth.AllPermissions()) {
		t.Fatalf("admin 权限策略异常: len=%d err=%v", len(adminPerms), err)
	}
}

func TestRegisterModes(t *testing.T) {
	t.Run("open", func(t *testing.T) {
		srv, h := newAuthTestServer(t, func(c *config.Config) { c.Auth.RegisterMode = "open" })
		rec, res := registerUser(t, h, "alice", testPassword, "")
		if res.User.Username != "alice" || res.User.Nickname != "alice" || !strings.HasPrefix(res.User.Avatar, "") {
			t.Fatalf("注册返回用户异常: %+v", res.User)
		}
		if len(res.User.Roles) != 1 || res.User.Roles[0].Name != model.RoleUser {
			t.Fatalf("新用户角色应为 user: %+v", res.User.Roles)
		}
		if len(res.User.Permissions) != 9 {
			t.Fatalf("普通用户权限数 = %d, want 9", len(res.User.Permissions))
		}
		if res.User.MustChangePassword || res.User.Status != model.UserStatusActive {
			t.Fatalf("新用户状态异常: %+v", res.User)
		}
		if cookie := findCookie(rec, "panlite_refresh"); cookie == nil || cookie.Value != res.RefreshToken {
			t.Fatal("注册应写入 refresh Cookie")
		}
		// 用户名大小写不敏感重复
		rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "ALICE", "password": testPassword}, "")
		expectErr(t, rec, env, http.StatusConflict, 20002)
		// 邮箱注册 + 邮箱重复
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "alice2", "password": testPassword, "email": "Alice2@Example.com"}, "")
		expectOK(t, rec, env)
		res2 := mustData[testAuthResult](t, env)
		if res2.User.Email != "alice2@example.com" {
			t.Fatalf("邮箱应规范化为小写: %q", res2.User.Email)
		}
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "alice3", "password": testPassword, "email": "alice2@example.com"}, "")
		expectErr(t, rec, env, http.StatusConflict, 20005)
		// 参数校验
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "ab", "password": testPassword}, "")
		expectErr(t, rec, env, http.StatusBadRequest, 90001)
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "bob", "password": "short"}, "")
		expectErr(t, rec, env, http.StatusBadRequest, 90001)
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "bob", "password": testPassword, "email": "not-an-email"}, "")
		expectErr(t, rec, env, http.StatusBadRequest, 90001)
		// 新用户默认配额记录（quota=0 不限）
		summary, err := srv.Services().Users.Quota(t.Context(), res.User.ID)
		if err != nil || len(summary.Items) != 1 || !summary.Items[0].Unlimited {
			t.Fatalf("默认配额异常: %+v err=%v", summary, err)
		}
	})

	t.Run("invite", func(t *testing.T) {
		srv, h := newAuthTestServer(t, func(c *config.Config) { c.Auth.RegisterMode = "invite" })
		for _, code := range []string{"", "WRONG-CODE"} {
			rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "invitee", "password": testPassword, "invite_code": code}, "")
			expectErr(t, rec, env, http.StatusBadRequest, 10007)
		}
		rec, res := registerUser(t, h, "invitee", testPassword, testInviteCode)
		if rec.Code != http.StatusOK || res.User.Username != "invitee" {
			t.Fatal("正确邀请码应允许注册")
		}
		// 一码一用：同一邀请码再次注册被拒
		rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
			"username": "invitee2", "password": testPassword, "invite_code": testInviteCode,
		}, "")
		expectErr(t, rec, env, http.StatusBadRequest, 10007)
		// 使用记录：状态、使用人、使用时间已写入 invite_codes 表
		var ic model.InviteCode
		if err := srv.db.Where("code = ?", testInviteCode).First(&ic).Error; err != nil {
			t.Fatalf("查询邀请码记录失败: %v", err)
		}
		if ic.Status != model.InviteCodeStatusUsed || ic.UsedBy == nil || *ic.UsedBy != res.User.ID || ic.UsedAt == nil {
			t.Fatalf("邀请码使用记录不完整: %+v", ic)
		}
	})

	t.Run("admin_only", func(t *testing.T) {
		_, h := newAuthTestServer(t, func(c *config.Config) { c.Auth.RegisterMode = "admin_only" })
		rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "someone", "password": testPassword}, "")
		expectErr(t, rec, env, http.StatusForbidden, 10006)
	})

	t.Run("closed", func(t *testing.T) {
		_, h := newAuthTestServer(t, func(c *config.Config) { c.Auth.RegisterMode = "closed" })
		rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "someone", "password": testPassword}, "")
		expectErr(t, rec, env, http.StatusForbidden, 10006)
	})
}

func TestLoginLockoutAndEmailLogin(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	_, _ = registerUser(t, h, "bob", testPassword, "")
	_, _ = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{"username": "carol", "password": testPassword, "email": "carol@example.com"}, "")

	// 邮箱登录（忽略大小写）
	rec, env := loginUser(t, h, "CAROL@example.com", testPassword)
	expectOK(t, rec, env)

	// 不存在的账号与密码错误返回同一文案，避免账号枚举
	rec, env = loginUser(t, h, "nobody", testPassword)
	expectErr(t, rec, env, http.StatusBadRequest, 10002)
	if env.Message != "用户名或密码错误" {
		t.Fatalf("不存在账号的提示应保持通用: %q", env.Message)
	}

	// 连续 5 次密码错误后锁定（正确密码也暂时拒绝）
	for i := 0; i < 5; i++ {
		rec, env = loginUser(t, h, "bob", "WrongPass!23")
		expectErr(t, rec, env, http.StatusBadRequest, 10002)
	}
	rec, env = loginUser(t, h, "bob", testPassword)
	expectErr(t, rec, env, http.StatusTooManyRequests, 10008)
	if !strings.Contains(env.Message, "秒后再试") {
		t.Fatalf("锁定提示应包含重试时间: %q", env.Message)
	}

	// 登录日志完整记录失败原因
	var logs []model.LoginLog
	if err := srv.db.Where("username = ?", "bob").Order("id ASC").Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 6 {
		t.Fatalf("bob 登录日志条数 = %d, want 6", len(logs))
	}
	if logs[0].Reason != "wrong_password" || logs[5].Reason != "locked" || logs[5].Success {
		t.Fatalf("登录日志原因异常: %+v", logs)
	}
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	_, h := newAuthTestServer(t, nil)
	_, first := registerUser(t, h, "dave", testPassword, "")

	// 轮换：旧 refresh 作废，签发新 refresh
	rec2, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": first.RefreshToken}, "")
	expectOK(t, rec2, env)
	second := mustData[testAuthResult](t, env)
	if second.RefreshToken == first.RefreshToken || second.RefreshToken == "" {
		t.Fatal("刷新后应签发新的 refresh token")
	}
	if second.User.ID != first.User.ID {
		t.Fatalf("刷新返回用户不一致: %d vs %d", second.User.ID, first.User.ID)
	}
	if cookie := findCookie(rec2, "panlite_refresh"); cookie == nil || cookie.Value != second.RefreshToken {
		t.Fatal("刷新应更新 refresh Cookie")
	}

	// 重用已轮换的旧 refresh → 整族吊销
	rec3, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": first.RefreshToken}, "")
	expectErr(t, rec3, env, http.StatusUnauthorized, 10003)
	if cookie := findCookie(rec3, "panlite_refresh"); cookie == nil || cookie.MaxAge >= 0 {
		t.Fatal("刷新失败应清除 refresh Cookie")
	}
	// 同族最新 refresh 也因整族吊销而失效
	rec4, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": second.RefreshToken}, "")
	expectErr(t, rec4, env, http.StatusUnauthorized, 10003)

	// 无效 / 空 refresh
	rec5, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": "not-a-real-token"}, "")
	expectErr(t, rec5, env, http.StatusUnauthorized, 10003)
	rec6, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{}, "")
	expectErr(t, rec6, env, http.StatusUnauthorized, 10003)

	// 通过 httpOnly Cookie 刷新
	_, _ = registerUser(t, h, "eve", testPassword, "")
	loginRec, loginEnv := loginUser(t, h, "eve", testPassword)
	expectOK(t, loginRec, loginEnv)
	loginRes := mustData[testAuthResult](t, loginEnv)
	eveCookie := findCookie(loginRec, "panlite_refresh")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	req.AddCookie(&http.Cookie{Name: eveCookie.Name, Value: eveCookie.Value})
	cookieRec := httptest.NewRecorder()
	h.ServeHTTP(cookieRec, req)
	var cookieEnv envelope
	if err := json.Unmarshal(cookieRec.Body.Bytes(), &cookieEnv); err != nil {
		t.Fatal(err)
	}
	expectOK(t, cookieRec, cookieEnv)
	rotated := mustData[testAuthResult](t, cookieEnv)
	if rotated.RefreshToken == loginRes.RefreshToken {
		t.Fatal("Cookie 刷新应轮换 refresh token")
	}
	if c := findCookie(cookieRec, "panlite_refresh"); c == nil || c.Value != rotated.RefreshToken {
		t.Fatal("Cookie 刷新应回写新的 refresh Cookie")
	}
}

func TestChangePasswordRevokesOtherSessions(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	_, sessionA := registerUser(t, h, "frank", testPassword, "")
	recB, envB := loginUser(t, h, "frank", testPassword)
	expectOK(t, recB, envB)
	sessionB := mustData[testAuthResult](t, envB)

	// 旧密码错误
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/users/me/password", map[string]any{
		"old_password": "WrongPass!23", "new_password": "NewPassw0rd!45",
	}, sessionA.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 20004)

	// 新密码过短
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/password", map[string]any{
		"old_password": testPassword, "new_password": "123",
	}, sessionA.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 正确改密
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/password", map[string]any{
		"old_password": testPassword, "new_password": "NewPassw0rd!45",
	}, sessionA.AccessToken)
	expectOK(t, rec, env)

	// 其它会话（B）的 refresh 立即失效
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": sessionB.RefreshToken}, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10003)

	// 当前会话（A）仍可轮换
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": sessionA.RefreshToken}, "")
	expectOK(t, rec, env)
	_ = mustData[testAuthResult](t, env)

	// 旧密码失效、新密码可登录
	rec, env = loginUser(t, h, "frank", testPassword)
	expectErr(t, rec, env, http.StatusBadRequest, 10002)
	rec, env = loginUser(t, h, "frank", "NewPassw0rd!45")
	expectOK(t, rec, env)

	// 管理员首登改密后 must_change_password 清除
	if srv.Services().Bootstrap.InitialAdminPassword == "" {
		t.Fatal("缺少初始管理员密码")
	}
	admin := adminLogin(t, srv, h)
	if !admin.User.MustChangePassword {
		t.Fatal("初始管理员 must_change_password 应为 true")
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/password", map[string]any{
		"old_password": srv.Services().Bootstrap.InitialAdminPassword, "new_password": "SuperPass!2026",
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, admin.AccessToken)
	expectOK(t, rec, env)
	if profile := mustData[testUser](t, env); profile.MustChangePassword {
		t.Fatal("改密后 must_change_password 应为 false")
	}
}

func TestRBACAndAuthGuards(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	_, gina := registerUser(t, h, "gina", testPassword, "")

	// 未登录 / 非法令牌
	for _, token := range []string{"", "garbage", gina.RefreshToken} {
		rec, env := callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, token)
		expectErr(t, rec, env, http.StatusUnauthorized, 10001)
	}

	// 普通用户越权访问管理接口 → 403
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/admin/users"},
		{http.MethodPost, "/api/v1/admin/users"},
		{http.MethodGet, "/api/v1/admin/roles"},
		{http.MethodPost, "/api/v1/admin/roles"},
		{http.MethodGet, "/api/v1/admin/permissions"},
		{http.MethodPut, "/api/v1/admin/users/1/quota"},
	} {
		rec, env := callAPI(t, h, tc.method, tc.path, map[string]any{}, gina.AccessToken)
		expectErr(t, rec, env, http.StatusForbidden, 30002)
	}

	// 管理员（admin 角色）可访问
	superAdmin, admin := createAdminSession(t, srv, h)
	_ = superAdmin
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/users", nil, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/roles", nil, admin.AccessToken)
	expectOK(t, rec, env)
	rolesPage := mustData[testRoleList](t, env)
	if len(rolesPage.Items) != 4 {
		t.Fatalf("角色列表长度 = %d, want 4", len(rolesPage.Items))
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/permissions", nil, admin.AccessToken)
	expectOK(t, rec, env)
	permPage := mustData[testPermissionList](t, env)
	if len(permPage.Items) != len(auth.AllPermissions()) {
		t.Fatalf("权限目录长度 = %d", len(permPage.Items))
	}

	// 系统信息（公开）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	info := mustData[testSystemInfo](t, env)
	if info.SiteName != "PanLite" || info.RegisterMode != "open" || info.PasswordMinLength != 8 {
		t.Fatalf("系统信息异常: %+v", info)
	}
}

func TestProfilePreferencesAvatarAndSessions(t *testing.T) {
	_, h := newAuthTestServer(t, nil)
	_, henry := registerUser(t, h, "henry", testPassword, "")

	// 修改资料
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/users/me", map[string]any{
		"nickname": "亨利", "bio": "hello", "email": "Henry@Example.com",
	}, henry.AccessToken)
	expectOK(t, rec, env)
	profile := mustData[testUser](t, env)
	if profile.Nickname != "亨利" || profile.Bio != "hello" || profile.Email != "henry@example.com" {
		t.Fatalf("资料更新异常: %+v", profile)
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me", map[string]any{"email": "bad-email"}, henry.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me", map[string]any{"nickname": ""}, henry.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 偏好
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/preferences", map[string]any{
		"theme": "dark", "language": "en", "default_view": "grid",
	}, henry.AccessToken)
	expectOK(t, rec, env)
	profile = mustData[testUser](t, env)
	if profile.Theme != "dark" || profile.Language != "en" || profile.DefaultView != "grid" {
		t.Fatalf("偏好更新异常: %+v", profile)
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/preferences", map[string]any{"theme": "neon"}, henry.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/preferences", map[string]any{"default_policy_id": 999}, henry.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)
	policyID := henry.User.DefaultPolicyID
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/preferences", map[string]any{"default_policy_id": policyID}, henry.AccessToken)
	expectOK(t, rec, env)

	// 上传头像（服务端校验图片类型，不做图像处理）
	rec, env = uploadFile(t, h, "/api/v1/users/me/avatar", "file", "avatar.png", testPNG, henry.AccessToken)
	expectOK(t, rec, env)
	profile = mustData[testUser](t, env)
	if !strings.HasPrefix(profile.Avatar, "/api/v1/avatars/") {
		t.Fatalf("头像 URL 异常: %q", profile.Avatar)
	}
	avatarURL := profile.Avatar
	// 公开读取头像
	req := httptest.NewRequest(http.MethodGet, avatarURL, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), testPNG) {
		t.Fatalf("头像读取失败: status=%d ct=%q len=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}

	// 非图片拒绝
	rec, env = uploadFile(t, h, "/api/v1/users/me/avatar", "file", "evil.png", []byte("not an image"), henry.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 配额默认不限
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/quota", nil, henry.AccessToken)
	expectOK(t, rec, env)
	quota := mustData[testQuotaSummary](t, env)
	if len(quota.Items) != 1 || !quota.Items[0].Unlimited || !quota.Unlimited || quota.Items[0].QuotaBytes != 0 {
		t.Fatalf("默认配额异常: %+v", quota)
	}

	// 会话管理：再登录一个会话
	rec2, env2 := loginUser(t, h, "henry", testPassword)
	expectOK(t, rec2, env2)
	second := mustData[testAuthResult](t, env2)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/sessions", nil, henry.AccessToken)
	expectOK(t, rec, env)
	sessions := mustData[testSessionList](t, env)
	if len(sessions.Items) != 2 {
		t.Fatalf("会话数 = %d, want 2", len(sessions.Items))
	}
	var otherID uint64
	currentCount := 0
	for _, s := range sessions.Items {
		if s.Current {
			currentCount++
		} else {
			otherID = s.ID
		}
	}
	if currentCount != 1 || otherID == 0 {
		t.Fatalf("当前会话标记异常: %+v", sessions.Items)
	}
	// 下线其它会话
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/users/me/sessions/"+strconv.FormatUint(otherID, 10), nil, henry.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": second.RefreshToken}, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10003)

	// 不能下线不存在的会话
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/users/me/sessions/999999", nil, henry.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 90001)

	// 登出：吊销当前会话族
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/logout", map[string]any{"refresh_token": henry.RefreshToken}, henry.AccessToken)
	expectOK(t, rec, env)
	if cookie := findCookie(rec, "panlite_refresh"); cookie == nil || cookie.MaxAge >= 0 {
		t.Fatal("登出应清除 refresh Cookie")
	}
	// 登出后该会话的 refresh 已吊销，再次刷新应失败
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": henry.RefreshToken}, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10003)
}

func TestLoginIPRateLimit(t *testing.T) {
	_, h := newAuthTestServer(t, func(c *config.Config) {
		c.Server.RateLimit.Enabled = true
		c.Server.RateLimit.LoginQPS = 1
		c.Server.RateLimit.LoginBurst = 1
	})
	rec, env := loginUser(t, h, "nobody", "whatever-password")
	expectErr(t, rec, env, http.StatusBadRequest, 10002)
	rec, env = loginUser(t, h, "nobody", "whatever-password")
	expectErr(t, rec, env, http.StatusTooManyRequests, 90002)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("限流响应应包含 Retry-After 头")
	}
}

func uploadFile(t *testing.T, h http.Handler, path, field, filename string, data []byte, token string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是统一 JSON 信封: %v; body=%s", err, rec.Body.String())
	}
	return rec, env
}
