package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"
)

type mountTestPolicy struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Driver    string `json:"driver"`
	Browsable bool   `json:"browsable"`
}

type mountTestEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Kind        string `json:"kind"`
	Size        int64  `json:"size"`
	PreviewKind string `json:"preview_kind"`
}

type mountTestList struct {
	Policy      map[string]any   `json:"policy"`
	Path        string           `json:"path"`
	Breadcrumbs []map[string]any `json:"breadcrumbs"`
	Entries     []mountTestEntry `json:"entries"`
	Total       int              `json:"total"`
	Page        int              `json:"page"`
	PageSize    int              `json:"page_size"`
}

type mountTestPreview struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Supported bool   `json:"supported"`
	Mode      string `json:"mode"`
	URL       string `json:"url"`
}

type mountTestContent struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Language string `json:"language"`
	Content  string `json:"content"`
}

// fakeMountOpenList 模拟 OpenList 的登录、目录列表、文件信息与 raw 文件读取。
type fakeMountOpenList struct {
	mu    sync.Mutex
	files map[string][]byte
	dirs  map[string]bool
}

func newFakeMountOpenList(t *testing.T) *httptest.Server {
	t.Helper()
	f := &fakeMountOpenList{
		files: map[string][]byte{
			"/mnt/existing/readme.md":  []byte("# hello\nworld"),
			"/mnt/existing/photo.png":  []byte("pngdata"),
			"/mnt/existing/docs/a.txt": []byte("alpha"),
		},
		dirs: map[string]bool{
			"/mnt/existing":      true,
			"/mnt/existing/docs": true,
		},
	}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": "ok", "data": data})
	}
	fail := func(w http.ResponseWriter, msg string) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 500, "message": msg, "data": nil})
	}
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"token": "tk-1"})
	})
	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.dirs[req.Path] {
			fail(w, "object not exists")
			return
		}
		content := make([]map[string]any, 0)
		prefix := strings.TrimSuffix(req.Path, "/") + "/"
		for d := range f.dirs {
			if d == req.Path || !strings.HasPrefix(d, prefix) {
				continue
			}
			rest := strings.TrimPrefix(d, prefix)
			if rest != "" && !strings.Contains(rest, "/") {
				content = append(content, map[string]any{"name": rest, "is_dir": true, "size": 0, "modified": "2026-12-01T10:00:00Z"})
			}
		}
		for p, data := range f.files {
			if !strings.HasPrefix(p, prefix) {
				continue
			}
			rest := strings.TrimPrefix(p, prefix)
			if rest != "" && !strings.Contains(rest, "/") {
				content = append(content, map[string]any{"name": rest, "is_dir": false, "size": len(data), "modified": "2026-12-02T10:00:00Z"})
			}
		}
		writeJSON(w, 200, map[string]any{"content": content, "total": len(content)})
	})
	mux.HandleFunc("/api/fs/get", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.dirs[req.Path] {
			writeJSON(w, 200, map[string]any{"is_dir": true, "size": 0, "modified": "2026-12-01T10:00:00Z"})
			return
		}
		data, ok := f.files[req.Path]
		if !ok {
			fail(w, "object not found")
			return
		}
		writeJSON(w, 200, map[string]any{
			"raw_url": "/raw" + req.Path, "sign": "sig-1", "size": len(data), "is_dir": false,
			"modified": "2026-12-02T10:00:00Z",
		})
	})
	mux.HandleFunc("/api/fs/mkdir", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.dirs[path.Join(req.Path, req.Name)] = true
		f.mu.Unlock()
		writeJSON(w, 200, nil)
	})
	mux.HandleFunc("/api/fs/put", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rawPath, err := url.PathUnescape(r.Header.Get("File-Path"))
		if err != nil || !strings.HasPrefix(rawPath, "/mnt/existing/") {
			fail(w, "invalid file path")
			return
		}
		data, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.files[rawPath] = data
		f.mu.Unlock()
		writeJSON(w, 200, nil)
	})
	mux.HandleFunc("/raw/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sign") != "sig-1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/raw")
		f.mu.Lock()
		data, ok := f.files[key]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestPersonalMountBrowsePreviewAndDownload(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	ol := newFakeMountOpenList(t)

	// 创建个人 OpenList 存储（挂载目录 /mnt/existing）
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "我的 OpenList", "driver": "openlist",
		"config": map[string]any{"base_url": ol.URL, "token": "tk-1", "mount_path": "/mnt/existing"},
	}, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("create personal storage status=%d env=%+v", rec.Code, env)
	}
	policy := mustData[mountTestPolicy](t, env)
	if !policy.Browsable || policy.Driver != "openlist" {
		t.Fatalf("unexpected policy: %+v", policy)
	}
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 根目录浏览：应直接看到远端既有文件（非 PanLite 上传），目录排在文件前
	rec, env = callAPI(t, h, http.MethodGet, base+"/files", nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("list mount root status=%d env=%+v", rec.Code, env)
	}
	list := mustData[mountTestList](t, env)
	if list.Total != 3 || len(list.Entries) != 3 {
		t.Fatalf("expected 3 entries, got %+v", list)
	}
	if list.Entries[0].Kind != "dir" || list.Entries[0].Name != "docs" {
		t.Fatalf("expected dir first, got %+v", list.Entries[0])
	}
	byName := map[string]mountTestEntry{}
	for _, e := range list.Entries {
		byName[e.Name] = e
	}
	if byName["readme.md"].PreviewKind != "markdown" || byName["photo.png"].PreviewKind != "image" {
		t.Fatalf("unexpected preview kinds: %+v", byName)
	}
	if len(list.Breadcrumbs) != 1 || list.Breadcrumbs[0]["name"] != "我的 OpenList" {
		t.Fatalf("unexpected breadcrumbs: %+v", list.Breadcrumbs)
	}

	// 子目录浏览 + 面包屑
	rec, env = callAPI(t, h, http.MethodGet, base+"/files?path="+url.QueryEscape("docs"), nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("list subdir status=%d env=%+v", rec.Code, env)
	}
	sub := mustData[mountTestList](t, env)
	if sub.Path != "docs" || len(sub.Breadcrumbs) != 2 || len(sub.Entries) != 1 || sub.Entries[0].Name != "a.txt" {
		t.Fatalf("unexpected subdir list: %+v", sub)
	}

	// 关键词过滤
	rec, env = callAPI(t, h, http.MethodGet, base+"/files?keyword=read", nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("filter status=%d env=%+v", rec.Code, env)
	}
	filtered := mustData[mountTestList](t, env)
	if filtered.Total != 1 || filtered.Entries[0].Name != "readme.md" {
		t.Fatalf("unexpected filtered list: %+v", filtered)
	}

	// 路径穿越被拒绝
	rec, env = callAPI(t, h, http.MethodGet, base+"/files?path="+url.QueryEscape("../secret"), nil, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("expected 400 for path traversal, got status=%d env=%+v", rec.Code, env)
	}

	// 文本内容预览
	rec, env = callAPI(t, h, http.MethodGet, base+"/preview-url?path=readme.md", nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview-url status=%d env=%+v", rec.Code, env)
	}
	textPreview := mustData[mountTestPreview](t, env)
	if !textPreview.Supported || textPreview.Mode != "api" {
		t.Fatalf("unexpected text preview: %+v", textPreview)
	}
	rec, env = callAPI(t, h, http.MethodGet, base+"/content?path=readme.md", nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("content status=%d env=%+v", rec.Code, env)
	}
	content := mustData[mountTestContent](t, env)
	if content.Content != "# hello\nworld" || content.Kind != "markdown" {
		t.Fatalf("unexpected content: %+v", content)
	}

	// 图片签名内联预览（<img> 不能带 Bearer，凭签名访问）
	rec, env = callAPI(t, h, http.MethodGet, base+"/preview-url?path="+url.QueryEscape("docs/a.txt"), nil, alice.AccessToken)
	if rec.Code != http.StatusOK || mustData[mountTestPreview](t, env).Mode != "api" {
		t.Fatalf("txt preview unexpected: status=%d env=%+v", rec.Code, env)
	}
	rec, env = callAPI(t, h, http.MethodGet, base+"/preview-url?path=photo.png", nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("image preview-url status=%d env=%+v", rec.Code, env)
	}
	imgPreview := mustData[mountTestPreview](t, env)
	if !imgPreview.Supported || imgPreview.Mode != "signed" || !strings.HasPrefix(imgPreview.URL, "/api/v1/mount-preview/") {
		t.Fatalf("unexpected image preview: %+v", imgPreview)
	}
	rec = rawRequest(t, h, http.MethodGet, imgPreview.URL, nil, "", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "pngdata" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/png") {
		t.Fatalf("raw preview status=%d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("mount raw preview X-Frame-Options = %q, want SAMEORIGIN", got)
	}
	// 篡改签名路径应被拒绝
	tampered := strings.Replace(imgPreview.URL, "photo.png", "readme.md", 1)
	rec = rawRequest(t, h, http.MethodGet, tampered, nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered preview should be 401, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 下载（attachment）
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path=readme.md", nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "# hello\nworld" {
		t.Fatalf("download status=%d body=%q", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("download disposition = %q", rec.Header().Get("Content-Disposition"))
	}

	// 他人不能访问
	rec, env = callAPI(t, h, http.MethodGet, base+"/files", nil, bob.AccessToken)
	if rec.Code != http.StatusNotFound || env.Code == 0 {
		t.Fatalf("bob should not access alice mount, status=%d env=%+v", rec.Code, env)
	}
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path=readme.md", nil, bob.AccessToken, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob download should be 404, got %d", rec.Code)
	}

	// 挂载内容不进入「全部文件」
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files", nil, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("list files status=%d env=%+v", rec.Code, env)
	}
	allFiles := mustData[struct {
		Total int `json:"total"`
	}](t, env)
	if allFiles.Total != 0 {
		t.Fatalf("mount content must not appear in all files, total=%d", allFiles.Total)
	}
}

type mountTestUpload struct {
	PolicyID uint64 `json:"policy_id"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
}

func mountMultipartUpload(t *testing.T, h http.Handler, urlPath, filename string, data []byte, token string) (*httptest.ResponseRecorder, struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, urlPath, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec, env
}

func TestPersonalMountUpload(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	ol := newFakeMountOpenList(t)

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "我的 OpenList", "driver": "openlist",
		"config": map[string]any{"base_url": ol.URL, "token": "tk-1", "mount_path": "/mnt/existing"},
	}, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("create personal storage status=%d env=%+v", rec.Code, env)
	}
	policy := mustData[mountTestPolicy](t, env)
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 列表返回 uploadable=true
	rec, env = callAPI(t, h, http.MethodGet, base+"/files", nil, alice.AccessToken)
	expectOK(t, rec, env)
	listed := mustData[mountTestList](t, env)
	if uploadable, _ := listed.Policy["uploadable"].(bool); !uploadable {
		t.Fatalf("OpenList 挂载空间应支持上传: %+v", listed.Policy)
	}

	// 1. 上传到挂载根目录：严格保持原始文件名（含空格 / 中文 / 大小写），不改路径
	rootName := "My Report 最终版.TXT"
	rootData := []byte("root upload content")
	rec, resEnv := mountMultipartUpload(t, h, base+"/files", rootName, rootData, alice.AccessToken)
	if rec.Code != http.StatusOK || resEnv.Code != 0 {
		t.Fatalf("upload root status=%d env=%+v", rec.Code, resEnv)
	}
	var uploaded mountTestUpload
	if err := json.Unmarshal(resEnv.Data, &uploaded); err != nil {
		t.Fatalf("decode upload result: %v", err)
	}
	if uploaded.Name != rootName || uploaded.Path != rootName || uploaded.Size != int64(len(rootData)) {
		t.Fatalf("上传结果应保持原文件名与路径: %+v", uploaded)
	}
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path="+url.QueryEscape(rootName), nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(rootData) {
		t.Fatalf("远端未按原名写入根目录: status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. 上传到已有子目录：写入 docs/<原名>，不改路径
	subName := "Nested 测试.txt"
	subData := []byte("nested upload content")
	rec, resEnv = mountMultipartUpload(t, h, base+"/files?path=docs", subName, subData, alice.AccessToken)
	if rec.Code != http.StatusOK || resEnv.Code != 0 {
		t.Fatalf("upload docs status=%d env=%+v", rec.Code, resEnv)
	}
	if err := json.Unmarshal(resEnv.Data, &uploaded); err != nil {
		t.Fatalf("decode upload result: %v", err)
	}
	if uploaded.Name != subName || uploaded.Path != "docs/"+subName || uploaded.Size != int64(len(subData)) {
		t.Fatalf("子目录上传路径异常: %+v", uploaded)
	}
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path="+url.QueryEscape("docs/"+subName), nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(subData) {
		t.Fatalf("远端未按原路径写入子目录: status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 上传后可正常列出与读取
	rec, env = callAPI(t, h, http.MethodGet, base+"/files?path=docs", nil, alice.AccessToken)
	expectOK(t, rec, env)
	docsList := mustData[mountTestList](t, env)
	found := false
	for _, e := range docsList.Entries {
		if e.Name == subName && e.Path == "docs/"+subName && e.Size == int64(len(subData)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("上传后子目录列表未找到新文件: %+v", docsList.Entries)
	}
	rec, env = callAPI(t, h, http.MethodGet, base+"/content?path="+url.QueryEscape("docs/"+subName), nil, alice.AccessToken)
	expectOK(t, rec, env)
	if c := mustData[mountTestContent](t, env); c.Content != string(subData) {
		t.Fatalf("上传后读取内容不一致: %+v", c)
	}

	// 3. 同名冲突：不覆盖、不自动重命名，原内容保持不变
	rec, resEnv = mountMultipartUpload(t, h, base+"/files?path=docs", subName, []byte("should not overwrite"), alice.AccessToken)
	if rec.Code != http.StatusConflict || resEnv.Code != 30003 {
		t.Fatalf("同名上传应返回 409/30003，实际 status=%d env=%+v", rec.Code, resEnv)
	}
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path="+url.QueryEscape("docs/"+subName), nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(subData) {
		t.Fatalf("同名冲突不应覆盖原文件: status=%d body=%q", rec.Code, rec.Body.String())
	}
	// 与已有文件夹同名也拒绝
	rec, resEnv = mountMultipartUpload(t, h, base+"/files", "docs", []byte("dir conflict"), alice.AccessToken)
	if rec.Code != http.StatusConflict || resEnv.Code != 30003 {
		t.Fatalf("与目录同名应返回 409/30003，实际 status=%d env=%+v", rec.Code, resEnv)
	}

	// 4. 路径 / 文件名非法拒绝
	rec, resEnv = mountMultipartUpload(t, h, base+"/files?path="+url.QueryEscape("../secret"), "a.txt", []byte("x"), alice.AccessToken)
	if rec.Code != http.StatusBadRequest || resEnv.Code != 90001 {
		t.Fatalf("非法目录应返回 400/90001，实际 status=%d env=%+v", rec.Code, resEnv)
	}
	rec, resEnv = mountMultipartUpload(t, h, base+"/files", "..", []byte("x"), alice.AccessToken)
	if rec.Code != http.StatusBadRequest || resEnv.Code != 90001 {
		t.Fatalf("非法文件名应返回 400/90001，实际 status=%d env=%+v", rec.Code, resEnv)
	}

	// 5. 他人不能向该挂载空间上传
	rec, resEnv = mountMultipartUpload(t, h, base+"/files", "bob.txt", []byte("bob"), bob.AccessToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("他人上传应返回 404，实际 status=%d env=%+v", rec.Code, resEnv)
	}

	// 6. 上传文件不进入「全部文件」VFS
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files", nil, alice.AccessToken)
	expectOK(t, rec, env)
	allFiles := mustData[struct {
		Total int `json:"total"`
	}](t, env)
	if allFiles.Total != 0 {
		t.Fatalf("挂载上传不应进入全部文件，total=%d", allFiles.Total)
	}
	_ = srv
}

func TestMountSaveTextContent(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	ol := newFakeMountOpenList(t)
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "我的 OpenList", "driver": "openlist",
		"config": map[string]any{"base_url": ol.URL, "token": "tk-1", "mount_path": "/mnt/existing"},
	}, alice.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("create personal storage status=%d env=%+v", rec.Code, env)
	}
	policy := mustData[mountTestPolicy](t, env)
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 覆盖保存 Markdown 内容
	newContent := "# 更新后的标题\n\n新的正文"
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path=readme.md", map[string]any{"content": newContent}, alice.AccessToken)
	expectOK(t, rec, env)
	saved := mustData[struct {
		PolicyID uint64 `json:"policy_id"`
		Path     string `json:"path"`
		Name     string `json:"name"`
		Size     int64  `json:"size"`
	}](t, env)
	if saved.Path != "readme.md" || saved.Name != "readme.md" || saved.Size != int64(len(newContent)) || saved.PolicyID != policy.ID {
		t.Fatalf("unexpected save result: %+v", saved)
	}
	rec, env = callAPI(t, h, http.MethodGet, base+"/content?path=readme.md", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if got := mustData[mountTestContent](t, env); got.Content != newContent || got.Kind != "markdown" {
		t.Fatalf("mount content after save = %+v", got)
	}

	// 非文本文件 / 文件夹 / 非法路径 / 缺失 content
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path=photo.png", map[string]any{"content": "x"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path=docs", map[string]any{"content": "x"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path="+url.QueryEscape("../secret.txt"), map[string]any{"content": "x"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path=readme.md", map[string]any{}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path=readme.md", map[string]any{"content": "a\x00b"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)

	// 他人不能编辑
	rec, env = callAPI(t, h, http.MethodPut, base+"/content?path=readme.md", map[string]any{"content": "hack"}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)
}
