package webdav

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	xwebdav "golang.org/x/net/webdav"

	"panlite/internal/storage"
	"panlite/internal/version"
)

func newTestDAV(t *testing.T, user, pass string) (*httptest.Server, string) {
	t.Helper()
	root := t.TempDir()
	h := &xwebdav.Handler{
		FileSystem: xwebdav.Dir(root),
		LockSystem: xwebdav.NewMemLS(),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, root
}

func newTestDriver(t *testing.T, baseURL, mount string) *WebDAV {
	t.Helper()
	drv, err := New(storage.PolicyConfig{
		Driver:   "webdav",
		RootPath: mount,
		Config: map[string]any{
			"base_url": baseURL,
			"username": "alice",
			"password": "secret",
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return drv.(*WebDAV)
}

func TestNewValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  map[string]any
	}{
		{"missing base_url", map[string]any{"username": "u", "password": "p"}},
		{"bad scheme", map[string]any{"base_url": "ftp://host/webdav", "username": "u", "password": "p"}},
		{"userinfo rejected", map[string]any{"base_url": "https://u:p@host/webdav", "username": "u", "password": "p"}},
		{"missing credentials", map[string]any{"base_url": "https://host/webdav"}},
	}
	for _, tc := range cases {
		if _, err := New(storage.PolicyConfig{Config: tc.cfg}); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestWebDAVUserAgent(t *testing.T) {
	var mu sync.Mutex
	var gotUA string
	root := t.TempDir()
	h := &xwebdav.Handler{FileSystem: xwebdav.Dir(root), LockSystem: xwebdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotUA = r.Header.Get("User-Agent")
		mu.Unlock()
		u, p, ok := r.BasicAuth()
		if !ok || u != "alice" || p != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	readUA := func() string {
		mu.Lock()
		defer mu.Unlock()
		return gotUA
	}

	if got, want := DefaultUserAgent(), "Go-http-client/1.1;PanLite/"+version.Version; got != want {
		t.Fatalf("DefaultUserAgent() = %q, want %q", got, want)
	}
	if !strings.HasPrefix(DefaultUserAgent(), "Go-http-client/1.1;PanLite/") {
		t.Fatalf("DefaultUserAgent() 格式异常: %q", DefaultUserAgent())
	}
	// 未配置 user_agent：使用默认标识 Go-http-client/1.1;PanLite/{版本号}
	drv := newTestDriver(t, srv.URL, "")
	if err := drv.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	if ua := readUA(); ua != DefaultUserAgent() {
		t.Fatalf("默认 User-Agent = %q, want %q", ua, DefaultUserAgent())
	}

	// 自定义 user_agent：所有请求（PROPFIND / PUT / GET / DELETE）都携带自定义标识
	custom, err := New(storage.PolicyConfig{Config: map[string]any{
		"base_url": srv.URL, "username": "alice", "password": "secret", "user_agent": "  PanLite/1.0 (custom)  ",
	}})
	if err != nil {
		t.Fatalf("New custom: %v", err)
	}
	cd := custom.(*WebDAV)
	if cd.userAgent != "PanLite/1.0 (custom)" {
		t.Fatalf("userAgent 未去除首尾空白: %q", cd.userAgent)
	}
	if err := cd.Test(ctx); err != nil {
		t.Fatalf("Test custom: %v", err)
	}
	if ua := readUA(); ua != "PanLite/1.0 (custom)" {
		t.Fatalf("自定义 User-Agent = %q", ua)
	}
	if err := cd.Put(ctx, "obj/a.txt", strings.NewReader("hi"), 2); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if ua := readUA(); ua != "PanLite/1.0 (custom)" {
		t.Fatalf("Put User-Agent = %q", ua)
	}

	// 非法 user_agent：换行 / 控制字符 / 超长均拒绝
	for _, bad := range []string{"bad\r\nX-Injected: 1", "bad\x00ua", strings.Repeat("a", 256)} {
		if _, err := New(storage.PolicyConfig{Config: map[string]any{
			"base_url": srv.URL, "username": "alice", "password": "secret", "user_agent": bad,
		}}); err == nil {
			t.Errorf("user_agent %q: expected error", bad)
		}
	}
}

func TestWebDAVDriverAndMount(t *testing.T) {
	srv, root := newTestDAV(t, "alice", "secret")
	mountDir := filepath.Join(root, "webdav", "mnt")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// 已有远端文件（含空格与中文，验证 href 解码）
	if err := os.MkdirAll(filepath.Join(mountDir, "docs"), 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "docs", "已有 文件.txt"), []byte("hello remote"), 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	ctx := context.Background()
	drv := newTestDriver(t, srv.URL+"/webdav", "/mnt")
	if err := drv.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}

	// 错误密码
	bad, err := New(storage.PolicyConfig{
		Config: map[string]any{"base_url": srv.URL + "/webdav", "username": "alice", "password": "wrong", "mount_path": "/mnt"},
	})
	if err != nil {
		t.Fatalf("New bad: %v", err)
	}
	if err := bad.(storage.Tester).Test(ctx); err == nil || !strings.Contains(err.Error(), "认证失败") {
		t.Fatalf("wrong password Test err = %v", err)
	}

	// 挂载路径不存在
	missing := newTestDriver(t, srv.URL+"/webdav", "/not-exist")
	if err := missing.Test(ctx); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("missing mount Test err = %v", err)
	}

	// 内容寻址对象：Put（自动建父目录）→ Stat → Get → Delete
	key := "1/objects/ab/cd/abcdef0123.txt"
	data := []byte("object bytes")
	if err := drv.Put(ctx, key, strings.NewReader(string(data)), int64(len(data))); err != nil {
		t.Fatalf("Put: %v", err)
	}
	info, err := drv.Stat(ctx, key)
	if err != nil || info.Size != int64(len(data)) {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	rc, err := drv.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != string(data) {
		t.Fatalf("Get = %q, want %q", got, data)
	}
	if _, err := drv.Get(ctx, "1/objects/00/00/missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get missing err = %v, want ErrNotFound", err)
	}
	if _, err := drv.Stat(ctx, "1/objects/00/00/missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat missing err = %v, want ErrNotFound", err)
	}
	if err := drv.Delete(ctx, []string{key, "1/objects/00/00/missing"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := drv.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get after delete err = %v, want ErrNotFound", err)
	}

	// 挂载空间浏览 / 读取 / 上传
	entries, err := drv.ListDir(ctx, "")
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	foundDocs := false
	for _, e := range entries {
		if e.Name == "docs" && e.IsDir {
			foundDocs = true
		}
	}
	if !foundDocs {
		t.Fatalf("ListDir root = %+v, want docs dir", entries)
	}
	subEntries, err := drv.ListDir(ctx, "docs")
	if err != nil || len(subEntries) != 1 {
		t.Fatalf("ListDir docs = %+v, %v", subEntries, err)
	}
	if subEntries[0].Name != "已有 文件.txt" || subEntries[0].Path != "docs/已有 文件.txt" || subEntries[0].Size != int64(len("hello remote")) {
		t.Fatalf("ListDir docs entry = %+v", subEntries[0])
	}
	st, err := drv.StatMount(ctx, "docs/已有 文件.txt")
	if err != nil || st.IsDir || st.Size != int64(len("hello remote")) {
		t.Fatalf("StatMount = %+v, %v", st, err)
	}
	rc2, size, err := drv.OpenMount(ctx, "docs/已有 文件.txt")
	if err != nil {
		t.Fatalf("OpenMount: %v", err)
	}
	body, _ := io.ReadAll(rc2)
	_ = rc2.Close()
	if string(body) != "hello remote" || size != int64(len(body)) {
		t.Fatalf("OpenMount body=%q size=%d", body, size)
	}
	if _, _, err := drv.OpenMount(ctx, "docs/none.txt"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("OpenMount missing err = %v", err)
	}

	// PutMount 新建嵌套路径（保持原始文件名）
	newData := []byte("uploaded from panlite")
	if err := drv.PutMount(ctx, "docs/子目录/新 文件.txt", strings.NewReader(string(newData)), int64(len(newData))); err != nil {
		t.Fatalf("PutMount: %v", err)
	}
	onDisk, err := os.ReadFile(filepath.Join(mountDir, "docs", "子目录", "新 文件.txt"))
	if err != nil || string(onDisk) != string(newData) {
		t.Fatalf("PutMount disk content = %q, %v", onDisk, err)
	}

	// 非法路径拒绝
	if err := drv.PutMount(ctx, "../escape.txt", strings.NewReader("x"), 1); !errors.Is(err, storage.ErrInvalidKey) {
		t.Fatalf("PutMount traversal err = %v, want ErrInvalidKey", err)
	}
	if _, err := drv.ListDir(ctx, "../"); !errors.Is(err, storage.ErrInvalidKey) {
		t.Fatalf("ListDir traversal err = %v, want ErrInvalidKey", err)
	}
}
