package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"panlite/internal/config"
	"panlite/internal/repository"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	cfg := config.Default().Database
	cfg.SQLite.Path = filepath.Join(t.TempDir(), "panlite.db")
	db, err := repository.Open(cfg)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := repository.Migrate(db, cfg); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}
	return db
}

func testWebFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><html><body>PanLite SPA</body></html>")},
		"favicon.svg":   {Data: []byte("<svg></svg>")},
		"assets/app.js": {Data: []byte("console.log('panlite')")},
	}
}

func newTestServer(t *testing.T, db *gorm.DB) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.Server.Mode = "release"
	// 测试使用低成本 Argon2 参数，避免每次 Bootstrap / 登录耗时过长
	cfg.Auth.Argon2 = config.Argon2Config{Time: 1, MemoryMB: 8, Threads: 1}
	cfg.Server.RateLimit.Enabled = false
	srv, err := New(cfg, db, discardLogger(), testWebFS())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return srv
}

type testEnvelope struct {
	Code      int            `json:"code"`
	Message   string         `json:"message"`
	Data      map[string]any `json:"data"`
	RequestID string         `json:"request_id"`
}

func doRequest(t *testing.T, handler http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) testEnvelope {
	t.Helper()
	var env testEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("response is not valid envelope JSON: %v; body=%s", err, rec.Body.String())
	}
	return env
}

func TestHealthz(t *testing.T) {
	srv := newTestServer(t, newTestDB(t))

	for _, target := range []string{"/healthz", "/api/v1/healthz"} {
		rec := doRequest(t, srv.Handler(), http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200; body=%s", target, rec.Code, rec.Body.String())
		}
		if !strings.HasPrefix(rec.Header().Get("X-Request-ID"), "req_") {
			t.Fatalf("%s missing generated X-Request-ID header: %q", target, rec.Header().Get("X-Request-ID"))
		}
		env := decodeEnvelope(t, rec)
		if env.Code != 0 || env.Message != "ok" {
			t.Fatalf("%s envelope = %+v", target, env)
		}
		if env.RequestID == "" || env.RequestID != rec.Header().Get("X-Request-ID") {
			t.Fatalf("%s request_id mismatch: body=%q header=%q", target, env.RequestID, rec.Header().Get("X-Request-ID"))
		}
		if env.Data["status"] != "ok" || env.Data["db"] != "ok" {
			t.Fatalf("%s unexpected data: %+v", target, env.Data)
		}
		if v, _ := env.Data["version"].(string); v == "" {
			t.Fatalf("%s missing version in data", target)
		}
		if _, ok := env.Data["uptime_seconds"].(float64); !ok {
			t.Fatalf("%s missing uptime_seconds in data: %+v", target, env.Data)
		}
	}
}

func TestHealthzDatabaseDown(t *testing.T) {
	db := newTestDB(t)
	srv := newTestServer(t, db)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sql db: %v", err)
	}

	rec := doRequest(t, srv.Handler(), http.MethodGet, "/healthz", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec)
	if env.Code != 90003 || env.Message != "数据库不可用" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	if strings.Contains(rec.Body.String(), "database is closed") {
		t.Fatalf("response leaked internal db error: %s", rec.Body.String())
	}
}

func TestRequestIDPassthroughAndValidation(t *testing.T) {
	srv := newTestServer(t, newTestDB(t))
	h := srv.Handler()

	rec := doRequest(t, h, http.MethodGet, "/healthz", map[string]string{"X-Request-ID": "req_client-123_abc"})
	if got := rec.Header().Get("X-Request-ID"); got != "req_client-123_abc" {
		t.Fatalf("valid X-Request-ID not preserved: %q", got)
	}
	if env := decodeEnvelope(t, rec); env.RequestID != "req_client-123_abc" {
		t.Fatalf("envelope request_id = %q", env.RequestID)
	}

	for _, bad := range []string{"bad id with spaces", strings.Repeat("a", 65), "req_\r\nX-Injected: 1"} {
		rec := doRequest(t, h, http.MethodGet, "/healthz", map[string]string{"X-Request-ID": bad})
		got := rec.Header().Get("X-Request-ID")
		if got == bad || !strings.HasPrefix(got, "req_") || len(got) > 64 {
			t.Fatalf("invalid X-Request-ID %q not replaced, got %q", bad, got)
		}
	}
}

func TestCORS(t *testing.T) {
	srv := newTestServer(t, newTestDB(t))
	h := srv.Handler()

	// 白名单来源的预检请求
	rec := doRequest(t, h, http.MethodOptions, "/api/v1/healthz", map[string]string{
		"Origin":                        "http://localhost:5173",
		"Access-Control-Request-Method": "POST",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("ACAO = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("ACAC = %q", got)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "X-Privacy-Token") {
		t.Fatalf("allow headers missing X-Privacy-Token: %q", rec.Header().Get("Access-Control-Allow-Headers"))
	}

	// 非白名单来源不返回 CORS 头
	rec = doRequest(t, h, http.MethodOptions, "/api/v1/healthz", map[string]string{
		"Origin": "https://evil.example.com",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("evil preflight status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unexpected ACAO for disallowed origin: %q", got)
	}

	// 普通跨域 GET 应带 CORS 头；同源请求（无 Origin）不带
	rec = doRequest(t, h, http.MethodGet, "/healthz", map[string]string{"Origin": "http://localhost:5173"})
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("cross-origin GET failed: status=%d acao=%q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
	rec = doRequest(t, h, http.MethodGet, "/healthz", nil)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("same-origin request should not have ACAO header")
	}
}

func TestSPAAndStaticFallback(t *testing.T) {
	srv := newTestServer(t, newTestDB(t))
	h := srv.Handler()

	// 根路径 → index.html
	rec := doRequest(t, h, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PanLite SPA") {
		t.Fatalf("GET / status=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("index content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("index cache-control = %q, want no-cache", cc)
	}

	// 前端路由深链接 → fallback 到 index.html
	rec = doRequest(t, h, http.MethodGet, "/files/some/deep/link", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PanLite SPA") {
		t.Fatalf("SPA fallback status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 存在的静态资源
	rec = doRequest(t, h, http.MethodGet, "/assets/app.js", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("GET asset status=%d body=%q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("asset cache-control = %q, want immutable", cc)
	}

	// 缺失的静态资源不回退 index.html
	rec = doRequest(t, h, http.MethodGet, "/assets/missing.js", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", rec.Code)
	}
	if env := decodeEnvelope(t, rec); env.Code != 90001 {
		t.Fatalf("missing asset code = %d, want 90001", env.Code)
	}
	rec = doRequest(t, h, http.MethodGet, "/vditor/missing.css", nil)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "PanLite SPA") {
		t.Fatalf("missing vditor asset status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 未匹配的 API 路由返回 JSON 404
	rec = doRequest(t, h, http.MethodGet, "/api/v1/not-exist", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown api status = %d, want 404", rec.Code)
	}
	if env := decodeEnvelope(t, rec); env.Code != 90001 || env.Message != "接口不存在" {
		t.Fatalf("unknown api envelope = %+v", env)
	}
	rec = doRequest(t, h, http.MethodPost, "/api/v1/not-exist", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown api POST status = %d, want 404", rec.Code)
	}
}

func TestRecoveryReturnsEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestID(), Recovery(discardLogger()))
	engine.GET("/panic", func(*gin.Context) { panic("boom-secret") })

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "boom-secret") {
		t.Fatalf("panic detail leaked: %s", rec.Body.String())
	}
	env := decodeEnvelope(t, rec)
	if env.Code != 90003 || env.Message != "内部错误" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	if env.RequestID == "" || env.RequestID != rec.Header().Get("X-Request-ID") {
		t.Fatalf("request id missing/mismatch: body=%q header=%q", env.RequestID, rec.Header().Get("X-Request-ID"))
	}
}
