package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panlite/internal/config"
)

func loginFromIP(t *testing.T, h http.Handler, ip, login, password string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"username": login, "password": password})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = ip + ":1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是统一 JSON 信封: %v; body=%s", err, rec.Body.String())
	}
	return rec, env
}

// 分布式撞库：多个 IP 各失败 1~2 次、单个 IP 未触发锁定，但账号维度累计 10 次后全 IP 锁定。
func TestLoginAccountLockAcrossIPs(t *testing.T) {
	_, h := newAuthTestServer(t, nil)
	_, _ = registerUser(t, h, "alice", testPassword, "")

	for i := 0; i < 10; i++ {
		ip := fmt.Sprintf("198.51.100.%d", i+1)
		rec, env := loginFromIP(t, h, ip, "alice", "WrongPass!23")
		expectErr(t, rec, env, http.StatusBadRequest, 10002)
	}
	// 全新 IP + 正确密码：账号维度已锁定，应返回 429 + Retry-After
	rec, env := loginFromIP(t, h, "198.51.100.250", "alice", testPassword)
	expectErr(t, rec, env, http.StatusTooManyRequests, 10008)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("账号锁定响应应包含 Retry-After 头")
	}
	if !strings.Contains(env.Message, "秒后再试") {
		t.Fatalf("锁定提示应包含重试时间: %q", env.Message)
	}
}

// 密码喷洒：同一 IP 轮换 20 个不同账号，触发 IP 维度锁定，后续任意账号均被拒绝。
func TestLoginIPSprayLock(t *testing.T) {
	_, h := newAuthTestServer(t, nil)
	const ip = "203.0.113.77"
	for i := 0; i < 20; i++ {
		rec, env := loginFromIP(t, h, ip, fmt.Sprintf("spray-%d", i), "Whatever!234")
		expectErr(t, rec, env, http.StatusBadRequest, 10002)
	}
	rec, env := loginFromIP(t, h, ip, "any-other-user", "Whatever!234")
	expectErr(t, rec, env, http.StatusTooManyRequests, 10008)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("IP 锁定响应应包含 Retry-After 头")
	}
	// 其他 IP 不受影响（仅受自身计数约束，这里返回普通密码错误而非锁定）
	rec, env = loginFromIP(t, h, "203.0.113.78", "any-other-user", "Whatever!234")
	expectErr(t, rec, env, http.StatusBadRequest, 10002)
}

// 全局令牌桶：即使每个 IP 独立，所有客户端合计也不能突破 GlobalQPS，保护 Argon2 算力。
func TestLoginGlobalRateLimit(t *testing.T) {
	_, h := newAuthTestServer(t, func(c *config.Config) {
		c.Server.RateLimit.Enabled = true
		c.Server.RateLimit.LoginQPS = 5
		c.Server.RateLimit.LoginBurst = 5
		c.Server.RateLimit.GlobalQPS = 1
	})
	rec, env := loginFromIP(t, h, "192.0.2.10", "nobody", "whatever-password")
	expectErr(t, rec, env, http.StatusBadRequest, 10002)
	rec, env = loginFromIP(t, h, "192.0.2.11", "nobody", "whatever-password")
	expectErr(t, rec, env, http.StatusTooManyRequests, 90002)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("全局限流响应应包含 Retry-After 头")
	}
}

// 登录独立每 IP 令牌桶的突发容量可通过 LoginBurst 配置，默认值 5 允许突发 5 个后限流。
func TestLoginIPBurstConfig(t *testing.T) {
	_, h := newAuthTestServer(t, func(c *config.Config) {
		c.Server.RateLimit.Enabled = true
		c.Server.RateLimit.LoginQPS = 1
		c.Server.RateLimit.LoginBurst = 3
		c.Server.RateLimit.GlobalQPS = 100
	})
	for i := 0; i < 3; i++ {
		rec, env := loginFromIP(t, h, "192.0.2.20", "nobody", "whatever-password")
		expectErr(t, rec, env, http.StatusBadRequest, 10002)
	}
	rec, env := loginFromIP(t, h, "192.0.2.20", "nobody", "whatever-password")
	expectErr(t, rec, env, http.StatusTooManyRequests, 90002)
}
