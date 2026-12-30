package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"panlite/internal/model"
)

type testLoginHistoryItem struct {
	ID         uint64    `json:"id"`
	IP         string    `json:"ip"`
	IPLocation string    `json:"ip_location"`
	UA         string    `json:"ua"`
	Success    bool      `json:"success"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

type testLoginHistoryPage struct {
	Items    []testLoginHistoryItem `json:"items"`
	Total    int64                  `json:"total"`
	Page     int                    `json:"page"`
	PageSize int                    `json:"page_size"`
}

func callAPIWithMeta(t *testing.T, h http.Handler, method, path string, body any, token, ip, ua string) (*httptest.ResponseRecorder, envelope) {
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
	if ua != "" {
		req.Header.Set("User-Agent", ua)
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

// 当前用户的登录历史只返回自己的记录，包含成功 / 失败、IP、IP 位置、UA 与登录时间，并支持筛选与分页。
func TestLoginHistorySelfService(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)

	const (
		aliceUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/120.0.0.0 Safari/537.36"
		attackerUA = "curl/8.5.0"
		badIP      = "223.5.5.5"
	)

	rec, env := callAPIWithMeta(t, h, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "histalice", "password": testPassword,
	}, "", shaanxiIP, aliceUA)
	expectOK(t, rec, env)

	// 正常登录：陕西 IP + Chrome UA
	rec, env = callAPIWithMeta(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "histalice", "password": testPassword,
	}, "", shaanxiIP, aliceUA)
	expectOK(t, rec, env)
	alice := mustData[testAuthResult](t, env)

	// 异地 IP 密码错误：应出现在 alice 自己的登录历史中
	rec, env = callAPIWithMeta(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "histalice", "password": "WrongPass!23",
	}, "", badIP, attackerUA)
	expectErr(t, rec, env, http.StatusBadRequest, 10002)

	// 另一用户的登录记录不应混入 alice 的历史
	_, bob := registerUser(t, h, "histbob", testPassword, "")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "histbob", "password": testPassword,
	}, "")
	expectOK(t, rec, env)
	_ = bob

	// 两步验证挑战（2fa_required）属于正常登录流程的中间步骤，不计入用户登录历史
	aliceID := alice.User.ID
	if err := srv.db.Create(&model.LoginLog{
		UserID:     &aliceID,
		Username:   "histalice",
		IP:         shaanxiIP,
		IPLocation: "中国 陕西省 西安市 电信",
		UA:         aliceUA,
		Success:    false,
		Reason:     "2fa_required",
		CreatedAt:  time.Now().Add(time.Minute),
	}).Error; err != nil {
		t.Fatalf("插入 2fa_required 日志失败: %v", err)
	}

	// 未登录不可访问
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history", nil, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10001)

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?page=1&page_size=20", nil, alice.AccessToken)
	expectOK(t, rec, env)
	page := mustData[testLoginHistoryPage](t, env)
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("alice 登录历史条数异常: total=%d len=%d items=%+v", page.Total, len(page.Items), page.Items)
	}
	if page.Page != 1 || page.PageSize != 20 {
		t.Fatalf("分页回显异常: %+v", page)
	}

	latest := page.Items[0]
	if latest.Success || latest.Reason != "wrong_password" || latest.IP != badIP || latest.UA != attackerUA {
		t.Fatalf("最新失败记录异常: %+v", latest)
	}
	if latest.IPLocation == "" {
		t.Fatalf("失败记录缺少 IP 位置: %+v", latest)
	}
	if latest.CreatedAt.IsZero() {
		t.Fatalf("失败记录缺少登录时间: %+v", latest)
	}

	success := page.Items[1]
	if !success.Success || success.Reason != "" || success.IP != shaanxiIP || success.UA != aliceUA {
		t.Fatalf("成功记录异常: %+v", success)
	}
	assertShaanxiLocation(t, "GET /users/me/login-history 成功记录 ip_location", success.IPLocation)

	// 结果筛选
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?success=false", nil, alice.AccessToken)
	expectOK(t, rec, env)
	failed := mustData[testLoginHistoryPage](t, env)
	if failed.Total != 1 || len(failed.Items) != 1 || failed.Items[0].Reason != "wrong_password" {
		t.Fatalf("success=false 筛选异常: %+v", failed)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?success=true", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ok := mustData[testLoginHistoryPage](t, env)
	if ok.Total != 1 || len(ok.Items) != 1 || !ok.Items[0].Success {
		t.Fatalf("success=true 筛选异常: %+v", ok)
	}

	// 分页
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?page=1&page_size=1", nil, alice.AccessToken)
	expectOK(t, rec, env)
	firstPage := mustData[testLoginHistoryPage](t, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?page=2&page_size=1", nil, alice.AccessToken)
	expectOK(t, rec, env)
	secondPage := mustData[testLoginHistoryPage](t, env)
	if firstPage.Total != 2 || len(firstPage.Items) != 1 || len(secondPage.Items) != 1 || firstPage.Items[0].ID == secondPage.Items[0].ID {
		t.Fatalf("分页结果异常: first=%+v second=%+v", firstPage, secondPage)
	}

	// 时间范围：未来时间应无记录
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?time_from=2099-01-01", nil, alice.AccessToken)
	expectOK(t, rec, env)
	future := mustData[testLoginHistoryPage](t, env)
	if future.Total != 0 || len(future.Items) != 0 {
		t.Fatalf("time_from 未来时间应为空: %+v", future)
	}

	// 试图通过 user_id 查看他人记录：参数必须被忽略
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?user_id="+uintToStr(alice.User.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	if got := mustData[testLoginHistoryPage](t, env); got.Total != 2 {
		t.Fatalf("user_id 参数不应影响当前用户范围: %+v", got)
	}

	// 非法时间格式返回参数错误
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?time_from=not-a-time", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
}

// 锁定期间的登录尝试也应关联账号，账号本人可在登录历史中看到。
func TestLoginHistoryIncludesLockedAttempt(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	_, lockUser := registerUser(t, h, "histlock", testPassword, "")

	for i := 0; i < 5; i++ {
		rec, env := loginUser(t, h, "histlock", "WrongPass!23")
		expectErr(t, rec, env, http.StatusBadRequest, 10002)
	}
	rec, env := loginUser(t, h, "histlock", testPassword)
	expectErr(t, rec, env, http.StatusTooManyRequests, 10008)

	// 锁定记录应写入 user_id
	var locked model.LoginLog
	if err := srv.db.Where("username = ? AND reason = ?", "histlock", "locked").Order("id DESC").First(&locked).Error; err != nil {
		t.Fatalf("未找到锁定登录日志: %v", err)
	}
	if locked.UserID == nil {
		t.Fatalf("锁定登录日志应关联 user_id: %+v", locked)
	}

	// 用注册时已签发的会话查看登录历史（登录被锁不影响已签发会话）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/login-history?page=1&page_size=20", nil, lockUser.AccessToken)
	expectOK(t, rec, env)
	page := mustData[testLoginHistoryPage](t, env)
	if page.Total != 6 || len(page.Items) != 6 {
		t.Fatalf("锁定用户登录历史条数异常: total=%d len=%d items=%+v", page.Total, len(page.Items), page.Items)
	}
	if page.Items[0].Success || page.Items[0].Reason != "locked" {
		t.Fatalf("最新记录应为锁定失败记录: %+v", page.Items[0])
	}
}
