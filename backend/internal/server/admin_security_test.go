package server

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
)

// ---------- 测试辅助 ----------

var b32NoPadding = base32.StdEncoding.WithPadding(base32.NoPadding)

// testHotp RFC 4226（测试内计算当前 TOTP，供 2FA 流程用例使用）。
func testHotp(secret []byte, counter uint64) string {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint64(sum[offset])&0x7f)<<24 | uint64(sum[offset+1])<<16 |
		uint64(sum[offset+2])<<8 | uint64(sum[offset+3])
	return fmt.Sprintf("%06d", value%1000000)
}

func testTOTPCode(secret string, t time.Time) string {
	raw, err := b32NoPadding.DecodeString(strings.ToUpper(secret))
	if err != nil {
		panic(err)
	}
	return testHotp(raw, uint64(t.Unix())/30)
}

// testDashboardStats 仪表盘响应结构。
type testDashboardStats struct {
	Users struct {
		Total  int64 `json:"total"`
		Active int64 `json:"active"`
	} `json:"users"`
	Files struct {
		Count int64 `json:"count"`
		Size  int64 `json:"size"`
	} `json:"files"`
	Storage []struct {
		Name      string `json:"name"`
		FileCount int64  `json:"file_count"`
		UsedBytes int64  `json:"used_bytes"`
	} `json:"storage"`
	RecentUsers []struct {
		Username string `json:"username"`
	} `json:"recent_users"`
	RecentAudit []struct {
		Action string `json:"action"`
	} `json:"recent_audit"`
}

// ---------- 安全响应头 ----------

func TestSecurityHeaders(t *testing.T) {
	srv := newTestServer(t, newTestDB(t))
	h := srv.Handler()

	// SPA 页面：带 CSP + 基础安全头
	rec := doRequest(t, h, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d", rec.Code)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("SPA 页面缺少 CSP: %q", csp)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got == "" {
		t.Fatal("缺少 Referrer-Policy")
	}

	// API 路径：基础安全头存在，不下发 CSP
	rec = doRequest(t, h, http.MethodGet, "/api/v1/healthz", nil)
	if rec.Header().Get("Content-Security-Policy") != "" {
		t.Fatal("API 路径不应下发 CSP")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("API 路径缺少 X-Content-Type-Options")
	}
}

// ---------- Vditor 资源加载模式（本地自托管 / 线上 CDN）与 CSP 联动 ----------

func TestVditorCDNSetting(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	admin := adminLogin(t, srv, h)

	// 默认：本地自托管 /vditor，system/info 下发默认值，CSP 保持仅同源
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	info := mustData[testSystemInfo](t, env)
	if info.VditorCDN != "/vditor" {
		t.Fatalf("默认 vditor_cdn = %q，期望 /vditor", info.VditorCDN)
	}
	rec = doRequest(t, h, http.MethodGet, "/", nil)
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "unpkg.com") {
		t.Fatalf("本地模式 CSP 异常: %q", csp)
	}

	// 非法值：非 http(s) 协议、协议相对地址、带 query、含空白均拒绝
	for _, bad := range []string{
		"javascript:alert(1)",
		"//evil.example/vditor",
		"https://unpkg.com/vditor@4.0.1?x=1",
		"https://unpkg.com/vditor@4.0.1/ dist",
	} {
		rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
			"vditor_cdn": bad,
		}, admin.AccessToken)
		expectErr(t, rec, env, http.StatusBadRequest, 90001)
	}

	// 切换为 unpkg CDN：settings / system/info / SPA CSP 同步热生效
	const unpkgCDN = "https://unpkg.com/vditor@4.0.1"
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"vditor_cdn": unpkgCDN,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	updated := mustData[struct {
		VditorCDN string `json:"vditor_cdn"`
	}](t, env)
	if updated.VditorCDN != unpkgCDN {
		t.Fatalf("PUT /admin/settings vditor_cdn = %q", updated.VditorCDN)
	}

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	info = mustData[testSystemInfo](t, env)
	if info.VditorCDN != unpkgCDN {
		t.Fatalf("system/info vditor_cdn = %q，期望 %q", info.VditorCDN, unpkgCDN)
	}

	rec = doRequest(t, h, http.MethodGet, "/", nil)
	csp = rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"script-src 'self' https://unpkg.com",
		"style-src 'self' 'unsafe-inline' https://unpkg.com",
		"img-src 'self' data: blob: https://unpkg.com",
		"media-src 'self' blob: https://unpkg.com",
		"font-src 'self' data: https://unpkg.com",
		"connect-src 'self' ws: wss: https://unpkg.com",
	} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CDN 模式 CSP 缺少 %q: %q", want, csp)
		}
	}
	// API 路径仍不下发 CSP
	if got := doRequest(t, h, http.MethodGet, "/api/v1/healthz", nil).Header().Get("Content-Security-Policy"); got != "" {
		t.Fatalf("API 路径不应下发 CSP: %q", got)
	}

	// 切回本地模式后恢复严格同源策略
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"vditor_cdn": "/vditor/",
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec = doRequest(t, h, http.MethodGet, "/", nil)
	csp = rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "unpkg.com") || !strings.Contains(csp, "script-src 'self';") {
		t.Fatalf("切回本地后 CSP 未恢复: %q", csp)
	}
}

// ---------- 仪表盘 / 审计日志 / 任务中心 ----------
func TestAdminDashboardStats(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	admin := adminLogin(t, srv, h)

	// 注册一个普通用户并完成一次分片上传（1 个分片即完成）
	_, reg := registerUser(t, h, "alice", testPassword, testInviteCode)
	data := []byte("hello panlite dashboard")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	sess := initTestUpload(t, h, reg.AccessToken, 0, "hello.txt", len(data), hash, hash)
	mustRawOK(t, putTestPart(t, h, reg.AccessToken, sess.SessionID, 0, data))
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess.SessionID+"/complete", map[string]any{}, reg.AccessToken)
	expectOK(t, rec, env)

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/dashboard", nil, admin.AccessToken)
	expectOK(t, rec, env)
	dash := mustData[testDashboardStats](t, env)
	if dash.Users.Total < 2 || dash.Users.Active < 2 {
		t.Fatalf("用户统计异常: %+v", dash.Users)
	}
	if dash.Files.Count < 1 || dash.Files.Size != int64(len("hello panlite dashboard")) {
		t.Fatalf("文件统计异常: %+v", dash.Files)
	}
	if len(dash.Storage) == 0 {
		t.Fatal("缺少存储分布数据")
	}
	if len(dash.RecentAudit) == 0 {
		t.Fatal("缺少最近审计日志")
	}
}

func TestAdminAuditLogsAndPermissionGuard(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	admin := adminLogin(t, srv, h)
	registerUser(t, h, "bob", testPassword, testInviteCode)
	// bob 再登录一次，生成一条成功登录日志
	rec, env := loginUser(t, h, "bob", testPassword)
	expectOK(t, rec, env)

	// 审计日志列表
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/audit-logs?page=1&page_size=10", nil, admin.AccessToken)
	expectOK(t, rec, env)
	list := mustData[struct {
		Items []struct {
			Action   string `json:"action"`
			Username string `json:"username"`
		} `json:"items"`
		Total int64 `json:"total"`
	}](t, env)
	if list.Total < 2 {
		t.Fatalf("审计日志数量异常: %d", list.Total)
	}
	foundLogin := false
	for _, item := range list.Items {
		if item.Action == "auth.login" && item.Username == "admin" {
			foundLogin = true
		}
	}
	if !foundLogin {
		t.Fatal("未找到 admin 的 auth.login 审计记录")
	}

	// 动作过滤
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/audit-logs?action=auth.register", nil, admin.AccessToken)
	expectOK(t, rec, env)
	filtered := mustData[struct {
		Items []struct {
			Action string `json:"action"`
		} `json:"items"`
	}](t, env)
	if len(filtered.Items) == 0 {
		t.Fatal("action 过滤后无结果")
	}
	for _, item := range filtered.Items {
		if !strings.HasPrefix(item.Action, "auth.register") {
			t.Fatalf("过滤结果混入其他动作: %s", item.Action)
		}
	}

	// CSV 导出（非 JSON 信封，直接断言响应体）
	rec = doRequest(t, h, http.MethodGet, "/api/v1/admin/audit-logs/export",
		map[string]string{"Authorization": "Bearer " + admin.AccessToken})
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("导出 Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "auth.login") {
		t.Fatal("CSV 中缺少 auth.login 记录")
	}

	// 登录日志
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/login-logs", nil, admin.AccessToken)
	expectOK(t, rec, env)
	loginLogs := mustData[struct {
		Items []struct {
			Username string `json:"username"`
			Success  bool   `json:"success"`
		} `json:"items"`
	}](t, env)
	if len(loginLogs.Items) < 2 {
		t.Fatalf("登录日志数量异常: %d", len(loginLogs.Items))
	}

	// 无权限用户访问被拒（403 / 30002）
	_, reg := registerUser(t, h, "carol", testPassword, testInviteCode)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/audit-logs", nil, reg.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)
}

func TestAdminTaskCenterList(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	admin := adminLogin(t, srv, h)

	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/tasks?page=1&page_size=20", nil, admin.AccessToken)
	expectOK(t, rec, env)
	list := mustData[struct {
		Items []struct {
			ID     uint64 `json:"id"`
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"items"`
	}](t, env)
	for _, item := range list.Items {
		switch item.Status {
		case model.TaskStatusPending, model.TaskStatusRunning, model.TaskStatusDone, model.TaskStatusFailed:
		default:
			t.Fatalf("未知任务状态: %s", item.Status)
		}
	}

	// 非法类型过滤返回参数错误
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/tasks?type=hack", nil, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
}

// ---------- 系统设置（热生效） ----------

func TestAdminSettingsUpdateAndHotEffect(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	admin := adminLogin(t, srv, h)

	// 读取默认设置
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/settings", nil, admin.AccessToken)
	expectOK(t, rec, env)
	settings := mustData[struct {
		SiteName          string `json:"site_name"`
		RegisterMode      string `json:"register_mode"`
		PasswordMinLength int    `json:"password_min_length"`
		TrashRetention    int    `json:"trash_retention_days"`
	}](t, env)
	if settings.SiteName == "" || settings.RegisterMode != "open" {
		t.Fatalf("默认设置异常: %+v", settings)
	}

	// 校验失败：非法注册模式
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"register_mode": "chaos",
	}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 修改：注册模式 closed + 密码最小长度 12 + 站点名
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"site_name":            "我的网盘",
		"register_mode":        "closed",
		"password_min_length":  12,
		"trash_retention_days": 15,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	updated := mustData[struct {
		SiteName          string `json:"site_name"`
		RegisterMode      string `json:"register_mode"`
		PasswordMinLength int    `json:"password_min_length"`
	}](t, env)
	if updated.SiteName != "我的网盘" || updated.RegisterMode != "closed" || updated.PasswordMinLength != 12 {
		t.Fatalf("设置更新结果异常: %+v", updated)
	}

	// 热生效 1：密码最小长度 12（通过管理员创建短密码用户触发校验）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "erin", "password": "Short!234",
	}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 热生效 2：注册关闭后 /system/info 立即反映，注册被拒
	// （注意 testPassword 为 11 位，先放宽密码长度再验证注册模式）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"password_min_length": 8,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	info := mustData[testSystemInfo](t, env)
	if info.RegisterMode != "closed" || info.SiteName != "我的网盘" {
		t.Fatalf("system/info 未热生效: %+v", info)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "dave", "password": testPassword,
	}, "")
	expectErr(t, rec, env, http.StatusForbidden, 10006)

	// 切到邀请注册，并通过管理接口生成邀请码后注册成功
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"register_mode": "invite",
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/invite-codes", map[string]any{
		"count": 1, "note": "audit-test",
	}, admin.AccessToken)
	expectOK(t, rec, env)
	generated := mustData[struct {
		Items []struct {
			Code string `json:"code"`
		} `json:"items"`
	}](t, env)
	if len(generated.Items) != 1 || generated.Items[0].Code == "" {
		t.Fatalf("生成邀请码失败: %+v", generated)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "frank", "password": testPassword, "invite_code": generated.Items[0].Code,
	}, "")
	expectOK(t, rec, env)
}

// ---------- 两步验证（TOTP） ----------

func TestTwoFactorFlow(t *testing.T) {
	_, h := newAuthTestServer(t, nil)
	_, reg := registerUser(t, h, "gina", testPassword, testInviteCode)

	// setup：生成密钥
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/setup", nil, reg.AccessToken)
	expectOK(t, rec, env)
	setup := mustData[struct {
		Secret     string `json:"secret"`
		OtpauthURL string `json:"otpauth_url"`
	}](t, env)
	if setup.Secret == "" || !strings.HasPrefix(setup.OtpauthURL, "otpauth://totp/") {
		t.Fatalf("2FA setup 结果异常: %+v", setup)
	}

	// enable：错误验证码失败
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/enable", map[string]any{"code": "000000"}, reg.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// enable：正确验证码成功
	code := testTOTPCode(setup.Secret, time.Now())
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/enable", map[string]any{"code": code}, reg.AccessToken)
	expectOK(t, rec, env)

	// 登录：未带 totp_code → 401 + 10004
	rec, env = loginUser(t, h, "gina", testPassword)
	expectErr(t, rec, env, http.StatusUnauthorized, 10004)

	// 登录：错误 totp_code → 401 + 10004
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "gina", "password": testPassword, "totp_code": "999999",
	}, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10004)

	// 登录：正确 totp_code → 成功
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "gina", "password": testPassword, "totp_code": code,
	}, "")
	expectOK(t, rec, env)
	session := mustData[testAuthResult](t, env)

	// disable：密码错误失败
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/disable", map[string]any{
		"password": "WrongPassword!234",
	}, session.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 10002)

	// disable：密码正确成功
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/disable", map[string]any{
		"password": testPassword,
	}, session.AccessToken)
	expectOK(t, rec, env)

	// 关闭后登录无需 totp_code
	rec, env = loginUser(t, h, "gina", testPassword)
	expectOK(t, rec, env)

	// 校验 TOTP 工具函数与验证器兼容（自算验证码能被 auth.ValidateTOTP 通过）
	if !auth.ValidateTOTP(code, setup.Secret, time.Now(), 1) {
		t.Fatal("auth.ValidateTOTP 未通过自算验证码")
	}
}

// ---------- 敏感配置加密 ----------

func TestPolicySecretEncryption(t *testing.T) {
	srv, h := newAuthTestServer(t, func(cfg *config.Config) {
		cfg.Security.MasterKey = "unit-test-master-key"
	})
	admin := adminLogin(t, srv, h)

	payload := map[string]any{
		"name":   "enc-s3",
		"driver": "s3",
		"config": map[string]any{
			"endpoint": "http://127.0.0.1:9000", "bucket": "bkt",
			"access_key": "AKIA-PLAIN", "secret_key": "sk-PLAIN-SECRET",
			"region": "us-east-1", "path_prefix": "files",
		},
	}
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", payload, admin.AccessToken)
	expectOK(t, rec, env)
	created := mustData[struct {
		ID        uint64         `json:"id"`
		HasSecret bool           `json:"has_secret"`
		Config    map[string]any `json:"config"`
	}](t, env)
	if !created.HasSecret {
		t.Fatal("has_secret 应为 true")
	}
	if created.Config["secret_key"] != "" {
		t.Fatalf("secret_key 应脱敏为空串: %v", created.Config["secret_key"])
	}

	// 库内密文：含 enc:v1: 前缀，且不含明文
	var rawCfg string
	if err := srv.Services().Store.DB().Raw(
		"SELECT config FROM storage_policies WHERE id = ?", created.ID,
	).Scan(&rawCfg).Error; err != nil {
		t.Fatalf("查询策略配置: %v", err)
	}
	if !strings.Contains(rawCfg, "enc:v1:") {
		t.Fatalf("库内配置未加密: %s", rawCfg)
	}
	if strings.Contains(rawCfg, "sk-PLAIN-SECRET") || strings.Contains(rawCfg, "AKIA-PLAIN") {
		t.Fatalf("库内配置泄露明文密钥: %s", rawCfg)
	}

	// 未配置 master_key 的服务：明文存储（轻量部署兼容）
	srv2, h2 := newAuthTestServer(t, nil)
	admin2 := adminLogin(t, srv2, h2)
	payload2 := map[string]any{
		"name":   "plain-local",
		"driver": "local",
		"config": map[string]any{"root_path": "./data/storage"},
	}
	rec, env = callAPI(t, h2, http.MethodPost, "/api/v1/admin/storages", payload2, admin2.AccessToken)
	expectOK(t, rec, env)
	var raw2 string
	if err := srv2.Services().Store.DB().Raw(
		"SELECT config FROM storage_policies WHERE name = 'plain-local'",
	).Scan(&raw2).Error; err != nil {
		t.Fatalf("查询策略配置: %v", err)
	}
	if strings.Contains(raw2, "enc:v1:") {
		t.Fatalf("未配置 master_key 时不应加密: %s", raw2)
	}
}
