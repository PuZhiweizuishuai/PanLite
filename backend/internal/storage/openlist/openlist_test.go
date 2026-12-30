package openlist

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"

	"panlite/internal/storage"
)

// fakeOpenList 模拟 OpenList 的登录、目录创建、上传、读取、删除、复制与列表接口。
type fakeOpenList struct {
	mu        sync.Mutex
	token     string
	files     map[string][]byte
	mkdirs    map[string]bool
	rawCalls  int
	requireTk string
}

func newFakeOpenList(t *testing.T) (*fakeOpenList, *httptest.Server) {
	t.Helper()
	f := &fakeOpenList{token: "tk-123", files: map[string][]byte{}, mkdirs: map[string]bool{}}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": "ok", "data": data})
	}
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["username"] != "alice" || req["password"] != "secret" {
			writeJSON(w, 500, nil)
			return
		}
		writeJSON(w, 200, map[string]string{"token": f.token})
	})
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != f.token {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/fs/mkdir", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		p := path.Join(req["path"], req["name"])
		f.mu.Lock()
		f.mkdirs[p] = true
		f.mu.Unlock()
		writeJSON(w, 200, nil)
	})
	mux.HandleFunc("/api/fs/put", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		rawPath, err := url.PathUnescape(r.Header.Get("File-Path"))
		if err != nil || !strings.HasPrefix(rawPath, "/mount/") {
			writeJSON(w, 500, nil)
			return
		}
		data, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.files[rawPath] = data
		f.mu.Unlock()
		writeJSON(w, 200, nil)
	})
	mux.HandleFunc("/api/fs/get", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		data, ok := f.files[req["path"]]
		f.mu.Unlock()
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 500, "message": "object not found", "data": nil})
			return
		}
		writeJSON(w, 200, map[string]any{
			"raw_url": "/raw" + req["path"], "sign": "sig-1", "size": len(data), "is_dir": false, "modified": "2026-12-29T10:00:00Z",
		})
	})
	mux.HandleFunc("/raw/", func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/raw")
		if r.URL.Query().Get("sign") != "sig-1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		f.mu.Lock()
		data, ok := f.files[key]
		f.rawCalls++
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/api/fs/remove", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		var req struct {
			Dir   string   `json:"dir"`
			Names []string `json:"names"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		for _, n := range req.Names {
			delete(f.files, path.Join(req.Dir, n))
		}
		f.mu.Unlock()
		writeJSON(w, 200, nil)
	})
	mux.HandleFunc("/api/fs/copy", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		var req struct {
			SrcDir string   `json:"src_dir"`
			DstDir string   `json:"dst_dir"`
			Names  []string `json:"names"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		for _, n := range req.Names {
			if data, ok := f.files[path.Join(req.SrcDir, n)]; ok {
				f.files[path.Join(req.DstDir, n)] = append([]byte(nil), data...)
			}
		}
		f.mu.Unlock()
		writeJSON(w, 200, nil)
	})
	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		writeJSON(w, 200, map[string]any{"content": []any{}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv
}

func TestOpenListDriverLifecycle(t *testing.T) {
	fake, srv := newFakeOpenList(t)
	drv, err := New(storage.PolicyConfig{
		Driver: "openlist", RootPath: "/mount",
		Config: map[string]any{"base_url": srv.URL, "username": "alice", "password": "secret"},
	})
	if err != nil {
		t.Fatalf("new driver: %v", err)
	}
	ctx := context.Background()
	tester := drv.(storage.Tester)
	if err := tester.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	key := "1/objects/ab/cd/data.txt"
	payload := []byte("hello openlist")
	if err := drv.Put(ctx, key, strings.NewReader(string(payload)), int64(len(payload))); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := string(fake.files["/mount/"+key]); got != string(payload) {
		t.Fatalf("stored = %q, want %q", got, payload)
	}
	info, err := drv.Stat(ctx, key)
	if err != nil || info.Size != int64(len(payload)) || info.Modified.IsZero() {
		t.Fatalf("Stat = %+v err=%v", info, err)
	}
	rc, err := drv.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != string(payload) {
		t.Fatalf("Get body = %q", body)
	}
	u, err := drv.(storage.Redirector).DownloadURL(ctx, key)
	if err != nil || !strings.Contains(u, "sign=sig-1") || !strings.HasPrefix(u, srv.URL) {
		t.Fatalf("DownloadURL = %q err=%v", u, err)
	}
	// 同名复制走 fs/copy
	sameDst := "1/objects/ab/ef/data.txt"
	if err := drv.(storage.Copier).Copy(ctx, key, sameDst); err != nil {
		t.Fatalf("Copy same basename: %v", err)
	}
	if string(fake.files["/mount/"+sameDst]) != string(payload) {
		t.Fatalf("copy content mismatch: %q", fake.files["/mount/"+sameDst])
	}
	// 不同名复制退化为流式复制
	diffDst := "1/objects/ab/ef/other.bin"
	if err := drv.(storage.Copier).Copy(ctx, key, diffDst); err != nil {
		t.Fatalf("Copy diff basename: %v", err)
	}
	if string(fake.files["/mount/"+diffDst]) != string(payload) {
		t.Fatalf("stream copy mismatch: %q", fake.files["/mount/"+diffDst])
	}
	if err := drv.Delete(ctx, []string{key, sameDst, diffDst}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(fake.files) != 0 {
		t.Fatalf("expected objects removed, left=%v", fake.files)
	}
	if _, err := drv.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get missing err = %v, want ErrNotFound", err)
	}
	if _, err := New(storage.PolicyConfig{Driver: "openlist", Config: map[string]any{"base_url": "ftp://bad"}}); err == nil {
		t.Fatal("expected error for invalid scheme")
	}
}
