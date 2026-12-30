package server

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"panlite/internal/mail"
	errs "panlite/internal/pkg/errors"
)

// fakeMailSender 记录发出的邮件，便于断言验证码与收件人。
type fakeMailSender struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (f *fakeMailSender) Send(_ context.Context, msg mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, msg)
	return nil
}

func (f *fakeMailSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func (f *fakeMailSender) last(t *testing.T) mail.Message {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		t.Fatal("未发送任何邮件")
	}
	return f.sent[len(f.sent)-1]
}

var emailCodePattern = regexp.MustCompile(`验证码为：(\d{6})`)

func extractEmailCode(t *testing.T, msg mail.Message) string {
	t.Helper()
	m := emailCodePattern.FindStringSubmatch(msg.Body)
	if len(m) != 2 {
		t.Fatalf("邮件正文中未找到验证码: %q", msg.Body)
	}
	return m[1]
}

// setupMailServer 创建测试服务器并注入假邮件发送器，返回管理员会话与假发送器。
func setupMailServer(t *testing.T) (*Server, http.Handler, testAuthResult, *fakeMailSender) {
	t.Helper()
	srv, h := newAuthTestServer(t, nil)
	fake := &fakeMailSender{}
	srv.Services().Auth.SetMailer(fake)
	srv.Services().Settings.SetMailer(fake)
	admin := adminLogin(t, srv, h)
	return srv, h, admin, fake
}

// enableMailSettings 通过管理后台保存并开启 SMTP 配置（不设置密码则沿用已保存密码）。
func enableMailSettings(t *testing.T, h http.Handler, admin testAuthResult, extra map[string]any) envelope {
	t.Helper()
	payload := map[string]any{
		"mail_enabled": true,
		"mail_host":    "smtp.example.com",
		"mail_port":    465,
		"mail_user":    "noreply@example.com",
		"mail_from":    "noreply@example.com",
		"mail_ssl":     true,
	}
	for k, v := range extra {
		payload[k] = v
	}
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", payload, admin.AccessToken)
	expectOK(t, rec, env)
	return env
}

func registerWithEmail(t *testing.T, h http.Handler, username, email, password string) testAuthResult {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": username, "password": password, "email": email,
	}, "")
	expectOK(t, rec, env)
	return mustData[testAuthResult](t, env)
}

func TestMailSettingsAndTestMail(t *testing.T) {
	srv, h, admin, fake := setupMailServer(t)

	// 默认未开启：公开系统信息 mail_enabled=false
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	if mustData[testSystemInfo](t, env).MailEnabled {
		t.Fatal("默认系统信息 mail_enabled 应为 false")
	}

	// 缺少 SMTP 配置时直接开启应返回参数校验失败
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"mail_enabled": true,
	}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)

	// 完整保存邮箱配置：密码不回传明文
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"mail_enabled":  true,
		"mail_host":     "smtp.example.com",
		"mail_port":     465,
		"mail_user":     "noreply@example.com",
		"mail_password": "smtp-secret-pass",
		"mail_from":     "noreply@example.com",
		"mail_ssl":      true,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	if strings.Contains(rec.Body.String(), "smtp-secret-pass") {
		t.Fatal("管理后台设置接口不应回传 SMTP 密码明文")
	}
	settings := mustData[map[string]any](t, env)
	if settings["mail_password_set"] != true {
		t.Fatalf("mail_password_set 应为 true，实际 %v", settings["mail_password_set"])
	}

	// 公开系统信息随设置热生效
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	if !mustData[testSystemInfo](t, env).MailEnabled {
		t.Fatal("开启邮箱后系统信息 mail_enabled 应为 true")
	}

	// 密码保存在数据库设置中且可被加密还原
	cfg := srv.Services().Settings.MailConfig(context.Background())
	if cfg.Password != "smtp-secret-pass" {
		t.Fatalf("SMTP 密码读取不一致: %q", cfg.Password)
	}

	// 保存测试邮件发送接口
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/settings/mail/test", map[string]any{
		"to": "admin@example.com",
	}, admin.AccessToken)
	expectOK(t, rec, env)
	msg := fake.last(t)
	if msg.To != "admin@example.com" || !strings.Contains(msg.Subject, "SMTP 配置测试") {
		t.Fatalf("测试邮件内容不符合预期: %+v", msg)
	}

	// 不传密码再次保存（修改端口）：原密码保持不变
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"mail_enabled": true,
		"mail_host":    "smtp.example.com",
		"mail_port":    587,
		"mail_user":    "noreply@example.com",
		"mail_from":    "noreply@example.com",
		"mail_ssl":     false,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	cfg = srv.Services().Settings.MailConfig(context.Background())
	if cfg.Password != "smtp-secret-pass" || cfg.Port != 587 || cfg.SSL {
		t.Fatalf("更新配置后密码应保持不变且端口/SSL 生效: %+v", cfg)
	}

	// 关闭邮箱服务后公开系统信息同步关闭
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"mail_enabled": false,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	if mustData[testSystemInfo](t, env).MailEnabled {
		t.Fatal("关闭邮箱后系统信息 mail_enabled 应为 false")
	}
}

func TestPasswordResetByEmailFlow(t *testing.T) {
	_, h, admin, fake := setupMailServer(t)

	// 未开启邮箱服务时，忘记密码接口返回「邮箱服务未开启」
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "alice@example.com",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeMailNotConfigured)

	enableMailSettings(t, h, admin, map[string]any{"mail_password": "smtp-secret-pass"})
	registerWithEmail(t, h, "alice", "alice@example.com", testPassword)

	// 请求重置密码验证码
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "alice@example.com",
	}, "")
	expectOK(t, rec, env)
	if fake.count() != 1 {
		t.Fatalf("应发送 1 封验证码邮件，实际 %d", fake.count())
	}
	msg := fake.last(t)
	if msg.To != "alice@example.com" || !strings.Contains(msg.Subject, "重置密码验证码") {
		t.Fatalf("重置密码邮件内容不符合预期: %+v", msg)
	}
	code := extractEmailCode(t, msg)

	// 60 秒内重复发送受限流冷却
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "alice",
	}, "")
	expectErr(t, rec, env, http.StatusTooManyRequests, errs.CodeEmailCodeCooldown)

	// 不存在的账号静默返回成功，不发送邮件（防账号枚举）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "nobody@example.com",
	}, "")
	expectOK(t, rec, env)
	if fake.count() != 1 {
		t.Fatalf("不存在的账号不应发送邮件，实际邮件数 %d", fake.count())
	}

	// 错误验证码被拒绝
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/reset", map[string]any{
		"identifier":   "alice",
		"code":         wrong,
		"new_password": "NewPassw0rd!45",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeEmailCodeInvalid)

	// 新密码不满足策略时返回校验失败，且不消耗验证码
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/reset", map[string]any{
		"identifier":   "alice",
		"code":         code,
		"new_password": "123",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)

	// 正确验证码 + 合规新密码：重置成功
	const newPassword = "NewPassw0rd!45"
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/reset", map[string]any{
		"identifier":   "alice@example.com",
		"code":         code,
		"new_password": newPassword,
	}, "")
	expectOK(t, rec, env)

	// 验证码一次性：再次使用同一验证码失败
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/reset", map[string]any{
		"identifier":   "alice",
		"code":         code,
		"new_password": "AnotherPassw0rd!56",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeEmailCodeInvalid)

	// 旧密码失效，新密码可登录
	rec, env = loginUser(t, h, "alice", testPassword)
	if rec.Code == http.StatusOK && env.Code == 0 {
		t.Fatal("旧密码重置后不应仍可登录")
	}
	rec, env = loginUser(t, h, "alice", newPassword)
	expectOK(t, rec, env)
	result := mustData[testAuthResult](t, env)

	// 新会话可用（旧 refresh token 已在重置事务中吊销）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, result.AccessToken)
	expectOK(t, rec, env)

	// 管理员关闭邮箱服务后，找回密码接口不可用
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"mail_enabled": false,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "alice",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeMailNotConfigured)
}

func TestEmail2FALoginFlow(t *testing.T) {
	_, h, admin, fake := setupMailServer(t)
	enableMailSettings(t, h, admin, map[string]any{"mail_password": "smtp-secret-pass"})
	bob := registerWithEmail(t, h, "bob", "bob@example.com", testPassword)

	// 开启邮箱二次验证：发送确认码
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/send", nil, bob.AccessToken)
	expectOK(t, rec, env)
	sendData := mustData[map[string]any](t, env)
	if sendData["masked_email"] != "b***b@example.com" {
		t.Fatalf("脱敏邮箱不符合预期: %v", sendData["masked_email"])
	}
	msg := fake.last(t)
	if msg.To != "bob@example.com" || !strings.Contains(msg.Subject, "开启邮箱二次验证") {
		t.Fatalf("开启确认邮件不符合预期: %+v", msg)
	}
	enableCode := extractEmailCode(t, msg)

	// 错误确认码不能开启
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/enable", map[string]any{
		"code": "999999",
	}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeEmailCodeInvalid)

	// 正确确认码开启成功，个人资料中 email_2fa_enabled=true
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/enable", map[string]any{
		"code": enableCode,
	}, bob.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, bob.AccessToken)
	expectOK(t, rec, env)
	profile := mustData[map[string]any](t, env)
	if profile["email_2fa_enabled"] != true {
		t.Fatalf("开启后 email_2fa_enabled 应为 true: %v", profile["email_2fa_enabled"])
	}

	// 仅密码登录：返回 10004 需要两步验证
	rec, env = loginUser(t, h, "bob", testPassword)
	expectErr(t, rec, env, http.StatusUnauthorized, errs.CodeNeed2FA)

	// 发送登录验证码需校验账号密码
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/2fa/email/send", map[string]any{
		"username": "bob",
		"password": "wrong-password",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeWrongPassword)

	// 正确密码 + 已开启邮箱二次验证：发送登录验证码
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/2fa/email/send", map[string]any{
		"username": "bob",
		"password": testPassword,
	}, "")
	expectOK(t, rec, env)
	msg = fake.last(t)
	if !strings.Contains(msg.Subject, "登录验证码") {
		t.Fatalf("登录验证码邮件主题不符合预期: %+v", msg)
	}
	loginCode := extractEmailCode(t, msg)

	// 错误邮箱验证码不能登录
	wrongCode := "000000"
	if loginCode == wrongCode {
		wrongCode = "111111"
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":   "bob",
		"password":   testPassword,
		"email_code": wrongCode,
	}, "")
	expectErr(t, rec, env, http.StatusUnauthorized, errs.CodeNeed2FA)

	// 正确邮箱验证码登录成功
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":   "bob",
		"password":   testPassword,
		"email_code": loginCode,
	}, "")
	expectOK(t, rec, env)
	mustData[testAuthResult](t, env)

	// 关闭邮箱二次验证：密码错误被拒绝
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/disable", map[string]any{
		"password": "wrong-password",
	}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeWrongPassword)

	// 正确密码关闭后，仅密码即可登录
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/disable", map[string]any{
		"password": testPassword,
	}, bob.AccessToken)
	expectOK(t, rec, env)
	rec, env = loginUser(t, h, "bob", testPassword)
	expectOK(t, rec, env)
	mustData[testAuthResult](t, env)

	// 再次开启后更换绑定邮箱：自动关闭邮箱二次验证（避免新邮箱未确认导致无法登录）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/send", nil, bob.AccessToken)
	expectOK(t, rec, env)
	enableCode = extractEmailCode(t, fake.last(t))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/enable", map[string]any{
		"code": enableCode,
	}, bob.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me", map[string]any{
		"email": "bob2@example.com",
	}, bob.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, bob.AccessToken)
	expectOK(t, rec, env)
	profile = mustData[map[string]any](t, env)
	if profile["email_2fa_enabled"] != false {
		t.Fatalf("更换邮箱后 email_2fa_enabled 应自动关闭: %v", profile["email_2fa_enabled"])
	}
	if profile["email"] != "bob2@example.com" {
		t.Fatalf("邮箱未更新: %v", profile["email"])
	}
}

func TestMailDisabledBlocksEmailFlows(t *testing.T) {
	_, h, admin, _ := setupMailServer(t)
	bob := registerWithEmail(t, h, "bob", "bob@example.com", testPassword)
	_, noEmail := registerUser(t, h, "carol", testPassword, "")

	// 管理员未开启邮箱：系统信息 mail_enabled=false
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/system/info", nil, "")
	expectOK(t, rec, env)
	if mustData[testSystemInfo](t, env).MailEnabled {
		t.Fatal("默认 mail_enabled 应为 false")
	}

	// 忘记密码与开启邮箱二次验证均返回 10010
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "bob",
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeMailNotConfigured)

	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/send", nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeMailNotConfigured)

	// 开启邮箱服务后，未绑定邮箱的账号发送确认码返回 10011
	enableMailSettings(t, h, admin, map[string]any{"mail_password": "smtp-secret-pass"})
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/2fa/email/send", nil, noEmail.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeEmailNotBound)
	// 未绑定邮箱的账号忘记密码：静默成功（防枚举）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{
		"identifier": "carol",
	}, "")
	expectOK(t, rec, env)
}

func TestMailSettingsNeverLeakPasswordInJSON(t *testing.T) {
	_, h, admin, _ := setupMailServer(t)
	enableMailSettings(t, h, admin, map[string]any{"mail_password": "top-secret-password"})
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/settings", nil, admin.AccessToken)
	expectOK(t, rec, env)
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if strings.Contains(rec.Body.String(), "top-secret-password") {
		t.Fatal("GET /admin/settings 不应返回 SMTP 密码明文")
	}
	data := mustData[map[string]any](t, env)
	if data["mail_password_set"] != true {
		t.Fatalf("mail_password_set 应为 true: %v", data["mail_password_set"])
	}
	if _, exists := data["mail_password"]; exists {
		t.Fatal("GET /admin/settings 不应包含 mail_password 字段")
	}
}
