package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panlite/internal/model"
)

const shaanxiIP = "113.140.0.1"

func callAPIFromIP(t *testing.T, h http.Handler, method, path string, body any, token, ip string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.RemoteAddr = ip + ":1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s %s 响应不是统一 JSON 信封: %v; body=%s", method, path, err, rec.Body.String())
	}
	return rec, env
}

func assertShaanxiLocation(t *testing.T, label, got string) {
	t.Helper()
	if !strings.Contains(got, "中国") || !strings.Contains(got, "陕西") {
		t.Fatalf("%s 的 IP 位置应解析为陕西，实际 %q", label, got)
	}
}

// 登录、注册、审计、会话、邀请码等落库记录均应保存 IP 位置，并在管理端 / 个人中心接口返回。
func TestPersistIPLocationOnLoginAndRegister(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	adminSession := adminLogin(t, srv, h)

	// 生成邀请码并切换邀请注册，验证邀请码使用时的 IP 位置
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/invite-codes", map[string]any{"count": 1}, adminSession.AccessToken)
	expectOK(t, rec, env)
	generated := mustData[struct {
		Items []struct {
			ID   uint64 `json:"id"`
			Code string `json:"code"`
		} `json:"items"`
	}](t, env)
	if len(generated.Items) != 1 {
		t.Fatalf("邀请码生成数量异常: %+v", generated.Items)
	}
	invite := generated.Items[0]
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"register_mode": "invite"}, adminSession.AccessToken)
	expectOK(t, rec, env)

	// 从陕西 IP 注册
	rec, env = callAPIFromIP(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "geouser", "password": testPassword, "invite_code": invite.Code,
	}, "", shaanxiIP)
	expectOK(t, rec, env)
	reg := mustData[testAuthResult](t, env)
	if reg.User.Username != "geouser" {
		t.Fatalf("注册返回用户异常: %+v", reg.User)
	}

	// 从陕西 IP 再次登录，触发 last_login_ip_location / 登录日志 / 审计 / 会话记录
	rec, env = callAPIFromIP(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "geouser", "password": testPassword,
	}, "", shaanxiIP)
	expectOK(t, rec, env)
	loginResult := mustData[testAuthResult](t, env)
	assertShaanxiLocation(t, "登录响应 user.last_login_ip_location", loginResult.User.LastLoginIPLocation)

	if loginResult.User.LastLoginIP != shaanxiIP {
		t.Fatalf("last_login_ip = %q", loginResult.User.LastLoginIP)
	}

	// 数据库：users / refresh_tokens / login_logs / audit_logs / invite_codes
	var user model.User
	if err := srv.db.Where("username = ?", "geouser").First(&user).Error; err != nil {
		t.Fatal(err)
	}
	assertShaanxiLocation(t, "users.last_login_ip_location", user.LastLoginIPLocation)

	var rt model.RefreshToken
	if err := srv.db.Where("user_id = ?", user.ID).Order("id DESC").First(&rt).Error; err != nil {
		t.Fatal(err)
	}
	assertShaanxiLocation(t, "refresh_tokens.ip_location", rt.IPLocation)

	var loginLog model.LoginLog
	if err := srv.db.Where("username = ? AND success = ?", "geouser", true).Order("id DESC").First(&loginLog).Error; err != nil {
		t.Fatal(err)
	}
	assertShaanxiLocation(t, "login_logs.ip_location", loginLog.IPLocation)

	var auditLog model.AuditLog
	if err := srv.db.Where("user_id = ? AND action = ?", user.ID, "auth.login").Order("id DESC").First(&auditLog).Error; err != nil {
		t.Fatal(err)
	}
	assertShaanxiLocation(t, "audit_logs.ip_location", auditLog.IPLocation)

	var inviteRow model.InviteCode
	if err := srv.db.Where("id = ?", invite.ID).First(&inviteRow).Error; err != nil {
		t.Fatal(err)
	}
	assertShaanxiLocation(t, "invite_codes.used_ip_location", inviteRow.UsedIPLocation)

	// 管理端接口：邀请码 / 登录日志 / 审计日志
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/invite-codes?status=used&page=1&page_size=20", nil, adminSession.AccessToken)
	expectOK(t, rec, env)
	usedInvites := mustData[testInviteCodePage](t, env)
	foundInvite := false
	for _, item := range usedInvites.Items {
		if item.ID == invite.ID {
			foundInvite = true
			assertShaanxiLocation(t, "GET /admin/invite-codes used_ip_location", item.UsedIPLocation)
		}
	}
	if !foundInvite {
		t.Fatal("未找到已使用邀请码")
	}

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/login-logs?username=geouser&page=1&page_size=20", nil, adminSession.AccessToken)
	expectOK(t, rec, env)
	loginLogs := mustData[struct {
		Items []struct {
			IP         string `json:"ip"`
			IPLocation string `json:"ip_location"`
		} `json:"items"`
	}](t, env)
	foundLoginLog := false
	for _, item := range loginLogs.Items {
		if item.IP == shaanxiIP {
			foundLoginLog = true
			assertShaanxiLocation(t, "GET /admin/login-logs ip_location", item.IPLocation)
		}
	}
	if !foundLoginLog {
		t.Fatalf("登录日志接口未返回陕西 IP 记录: %+v", loginLogs.Items)
	}

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/audit-logs?action=auth.login&page=1&page_size=20", nil, adminSession.AccessToken)
	expectOK(t, rec, env)
	auditLogs := mustData[struct {
		Items []struct {
			IP         string `json:"ip"`
			IPLocation string `json:"ip_location"`
		} `json:"items"`
	}](t, env)
	foundAudit := false
	for _, item := range auditLogs.Items {
		if item.IP == shaanxiIP {
			foundAudit = true
			assertShaanxiLocation(t, "GET /admin/audit-logs ip_location", item.IPLocation)
		}
	}
	if !foundAudit {
		t.Fatal("审计日志接口未返回陕西 IP 记录")
	}

	// 审计日志导出 CSV 增加 IP 位置列
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit-logs/export?action=auth.login", nil)
	req.Header.Set("Authorization", "Bearer "+adminSession.AccessToken)
	expRec := httptest.NewRecorder()
	h.ServeHTTP(expRec, req)
	if expRec.Code != http.StatusOK {
		t.Fatalf("导出审计日志 HTTP %d", expRec.Code)
	}
	body := expRec.Body.String()
	if !strings.Contains(body, "IP位置") || !strings.Contains(body, "陕西") {
		t.Fatalf("导出的 CSV 应包含 IP 位置列与解析结果，实际: %s", body[:min(len(body), 300)])
	}

	// 个人中心：最近登录 IP 位置 + 活跃会话 IP 位置
	rec, env = callAPIFromIP(t, h, http.MethodGet, "/api/v1/users/me", nil, loginResult.AccessToken, shaanxiIP)
	expectOK(t, rec, env)
	profile := mustData[struct {
		LastLoginIPLocation string `json:"last_login_ip_location"`
	}](t, env)
	assertShaanxiLocation(t, "GET /users/me last_login_ip_location", profile.LastLoginIPLocation)

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/sessions", nil, loginResult.AccessToken)
	expectOK(t, rec, env)
	sessions := mustData[struct {
		Items []struct {
			IP         string `json:"ip"`
			IPLocation string `json:"ip_location"`
		} `json:"items"`
	}](t, env)
	foundSession := false
	for _, item := range sessions.Items {
		if item.IP == shaanxiIP {
			foundSession = true
			assertShaanxiLocation(t, "GET /users/me/sessions ip_location", item.IPLocation)
		}
	}
	if !foundSession {
		t.Fatal("会话列表未返回陕西 IP 会话")
	}
}

// 公开分享访问日志也应记录 IP 位置。
func TestPersistIPLocationOnShareAccess(t *testing.T) {
	_, h := newAuthTestServer(t, nil)
	_, owner := registerUser(t, h, "share_geo", testPassword, "")
	file := uploadTestFile(t, h, owner.AccessToken, 0, "geo.txt", []byte("geo share"))

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": file.ID, "kind": "public",
	}, owner.AccessToken)
	expectOK(t, rec, env)
	share := mustData[testShareDTO](t, env)

	rec, env = callAPIFromIP(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token, nil, "", shaanxiIP)
	expectOK(t, rec, env)

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/"+uintToStr(share.ID)+"/logs", nil, owner.AccessToken)
	expectOK(t, rec, env)
	logs := mustData[struct {
		Items []struct {
			Action     string `json:"action"`
			IP         string `json:"ip"`
			IPLocation string `json:"ip_location"`
		} `json:"items"`
	}](t, env)
	found := false
	for _, item := range logs.Items {
		if item.IP == shaanxiIP {
			found = true
			assertShaanxiLocation(t, "GET /shares/:id/logs ip_location", item.IPLocation)
		}
	}
	if !found {
		t.Fatalf("分享访问日志未返回陕西 IP 记录: %+v", logs.Items)
	}
}
