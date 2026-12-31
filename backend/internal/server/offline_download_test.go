package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"panlite/internal/model"
)

// ---------- 测试用假 aria2 JSON-RPC 服务端 ----------

type fakeAria2Task struct {
	GID             string
	Status          string
	TotalLength     int64
	CompletedLength int64
	Dir             string
	BTName          string
	ErrorCode       string
	ErrorMessage    string
	Files           []struct {
		Path   string
		Length int64
		Done   int64
	}
}

type fakeAria2 struct {
	mu         sync.Mutex
	secret     string
	nextGID    int
	tasks      map[string]*fakeAria2Task
	addURIs    []string
	addTorrent int
	removed    []string
	force      []string
}

func newFakeAria2(t *testing.T, secret string) (*fakeAria2, *httptest.Server) {
	t.Helper()
	f := &fakeAria2{secret: secret, tasks: map[string]*fakeAria2Task{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     string            `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		writeErr := func(code int, msg string) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": msg}})
		}
		writeOK := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		params := req.Params
		if f.secret != "" {
			var token string
			if len(params) == 0 || json.Unmarshal(params[0], &token) != nil || token != "token:"+f.secret {
				writeErr(1, "Unauthorized")
				return
			}
			params = params[1:]
		}
		switch req.Method {
		case "aria2.getVersion":
			writeOK(map[string]any{"version": "1.36.0-fake"})
		case "aria2.addUri":
			var uris []string
			var opts map[string]string
			_ = json.Unmarshal(params[0], &uris)
			if len(params) > 1 {
				_ = json.Unmarshal(params[1], &opts)
			}
			if len(uris) > 0 {
				f.addURIs = append(f.addURIs, uris[0])
			}
			f.nextGID++
			gid := fmt.Sprintf("gid-%d", f.nextGID)
			dir := opts["dir"]
			if dir == "" {
				dir = "/downloads"
			}
			f.tasks[gid] = &fakeAria2Task{GID: gid, Status: "active", Dir: dir}
			writeOK(gid)
		case "aria2.addTorrent":
			f.addTorrent++
			f.nextGID++
			gid := fmt.Sprintf("gid-%d", f.nextGID)
			var opts map[string]string
			if len(params) > 2 {
				_ = json.Unmarshal(params[2], &opts)
			}
			dir := opts["dir"]
			if dir == "" {
				dir = "/downloads"
			}
			f.tasks[gid] = &fakeAria2Task{GID: gid, Status: "active", Dir: dir}
			writeOK(gid)
		case "aria2.tellStatus":
			var gid string
			_ = json.Unmarshal(params[0], &gid)
			task, ok := f.tasks[gid]
			if !ok {
				writeErr(1, "GID#"+gid+" is not found")
				return
			}
			files := make([]map[string]any, 0, len(task.Files))
			for _, file := range task.Files {
				files = append(files, map[string]any{
					"path":            file.Path,
					"length":          fmt.Sprintf("%d", file.Length),
					"completedLength": fmt.Sprintf("%d", file.Done),
					"selected":        "true",
				})
			}
			res := map[string]any{
				"gid":             task.GID,
				"status":          task.Status,
				"totalLength":     fmt.Sprintf("%d", task.TotalLength),
				"completedLength": fmt.Sprintf("%d", task.CompletedLength),
				"dir":             task.Dir,
				"files":           files,
				"errorCode":       task.ErrorCode,
				"errorMessage":    task.ErrorMessage,
			}
			if task.BTName != "" {
				res["bittorrent"] = map[string]any{"info": map[string]any{"name": task.BTName}}
			}
			writeOK(res)
		case "aria2.forceRemove":
			var gid string
			_ = json.Unmarshal(params[0], &gid)
			f.force = append(f.force, gid)
			if _, ok := f.tasks[gid]; !ok {
				writeErr(1, "GID#"+gid+" is not found")
				return
			}
			f.tasks[gid].Status = "removed"
			writeOK(gid)
		case "aria2.removeDownloadResult":
			var gid string
			_ = json.Unmarshal(params[0], &gid)
			f.removed = append(f.removed, gid)
			delete(f.tasks, gid)
			writeOK("OK")
		default:
			writeErr(-32601, "Method not found")
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeAria2) task(gid string) *fakeAria2Task {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tasks[gid]
}

// ---------- 测试用假 qBittorrent WebUI API 服务端 ----------

type fakeQBTTorrent struct {
	Hash        string
	Name        string
	Tag         string
	State       string
	Progress    float64
	Size        int64
	AmountLeft  int64
	SavePath    string
	ContentPath string
	Files       []struct {
		Name string
		Size int64
	}
}

type fakeQBT struct {
	mu        sync.Mutex
	username  string
	password  string
	version   string
	nextHash  int
	torrents  map[string]*fakeQBTTorrent
	byTag     map[string]string
	deleted   []string
	addCalls  int
	addedTag  []string
	addedURL  []string
	addedTorr int
}

func newFakeQBT(t *testing.T, username, password string) (*fakeQBT, *httptest.Server) {
	t.Helper()
	f := &fakeQBT{
		username: username, password: password, version: "v5.0.0-fake",
		torrents: map[string]*fakeQBTTorrent{}, byTag: map[string]string{},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/v2/auth/login":
			_ = r.ParseForm()
			if r.FormValue("username") == f.username && r.FormValue("password") == f.password {
				http.SetCookie(w, &http.Cookie{Name: "SID", Value: "fake-sid", Path: "/"})
				_, _ = w.Write([]byte("Ok."))
			} else {
				_, _ = w.Write([]byte("Fails."))
			}
			return
		}
		cookie, err := r.Cookie("SID")
		if err != nil || cookie.Value != "fake-sid" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/api/v2/app/version":
			_, _ = w.Write([]byte(f.version))
		case r.URL.Path == "/api/v2/torrents/add" && r.Method == http.MethodPost:
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			f.addCalls++
			tag := r.FormValue("tags")
			f.addedTag = append(f.addedTag, tag)
			if r.FormValue("urls") != "" {
				f.addedURL = append(f.addedURL, r.FormValue("urls"))
			}
			if file, _, err := r.FormFile("torrents"); err == nil {
				_, _ = io.ReadAll(file)
				_ = file.Close()
				f.addedTorr++
			}
			f.nextHash++
			hash := fmt.Sprintf("hash%d", f.nextHash)
			f.torrents[hash] = &fakeQBTTorrent{Hash: hash, Name: tag, Tag: tag, State: "downloading", SavePath: "/downloads"}
			if tag != "" {
				f.byTag[tag] = hash
			}
			_, _ = w.Write([]byte("Ok."))
		case r.URL.Path == "/api/v2/torrents/info":
			tag := r.URL.Query().Get("tag")
			hashes := r.URL.Query().Get("hashes")
			out := make([]map[string]any, 0)
			for _, tr := range f.torrents {
				if tag != "" && tr.Tag != tag {
					continue
				}
				if hashes != "" && tr.Hash != hashes {
					continue
				}
				size := tr.Size
				out = append(out, map[string]any{
					"hash":         tr.Hash,
					"name":         tr.Name,
					"progress":     tr.Progress,
					"size":         size,
					"total_size":   size,
					"state":        tr.State,
					"save_path":    tr.SavePath,
					"content_path": tr.ContentPath,
					"amount_left":  tr.AmountLeft,
				})
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/api/v2/torrents/files":
			hash := r.URL.Query().Get("hash")
			tr, ok := f.torrents[hash]
			if !ok {
				_, _ = w.Write([]byte("[]"))
				return
			}
			out := make([]map[string]any, 0, len(tr.Files))
			for _, file := range tr.Files {
				out = append(out, map[string]any{"name": file.Name, "size": file.Size})
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/api/v2/torrents/delete" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			hash := r.FormValue("hashes")
			f.deleted = append(f.deleted, hash)
			delete(f.torrents, hash)
			_, _ = w.Write([]byte("Ok."))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

// ---------- 测试辅助 ----------

func updateOfflineSettings(t *testing.T, h http.Handler, adminToken string, body map[string]any) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	return callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", body, adminToken)
}

func grantOfflinePermission(t *testing.T, h http.Handler, adminToken string, userID uint64) {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{
		"name": "offline_user", "display_name": "离线下载用户",
		"permissions": []string{"file:read", "file:write", "offline:use"},
	}, adminToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/roles", userID), map[string]any{
		"roles": []string{"offline_user"},
	}, adminToken)
	expectOK(t, rec, env)
}

func createOfflineTask(t *testing.T, h http.Handler, token string, body map[string]any) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	return callAPI(t, h, http.MethodPost, "/api/v1/offline/tasks", body, token)
}

func uploadOfflineTorrent(t *testing.T, h http.Handler, token string, parentID uint64, filename string, data []byte, conflict string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("source_type", "torrent")
	_ = mw.WriteField("parent_id", fmt.Sprintf("%d", parentID))
	if conflict != "" {
		_ = mw.WriteField("conflict", conflict)
	}
	fw, err := mw.CreateFormFile("torrent", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/offline/tasks", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是统一 JSON 信封: %v; body=%s", err, rec.Body.String())
	}
	return rec, env
}

func offlineProcess(t *testing.T, srv *Server) {
	t.Helper()
	srv.Services().Offline.ProcessOnce(context.Background())
}

// minimalTorrent 构造一个包含 info.name 的最小合法 bencode 种子文件。
func minimalTorrent(name string) []byte {
	// d 4:info d 4:name <len>:<name> 6:length i10e e e
	return []byte(fmt.Sprintf("d4:infod4:name%d:%s6:lengthi10eee", len(name), name))
}

type testOfflineResult struct {
	Name          string       `json:"name"`
	Size          int64        `json:"size"`
	IsDir         bool         `json:"is_dir"`
	File          *testFileDTO `json:"file"`
	ImportedCount int          `json:"imported_count"`
	SkippedCount  int          `json:"skipped_count"`
	FailedCount   int          `json:"failed_count"`
	Errors        []string     `json:"errors"`
	Downloader    string       `json:"downloader"`
}

type testOfflineTransferTask struct {
	ID               uint64          `json:"id"`
	Type             string          `json:"type"`
	Name             string          `json:"name"`
	ParentID         uint64          `json:"parent_id"`
	IsDir            bool            `json:"is_dir"`
	Size             int64           `json:"size"`
	TransferredBytes int64           `json:"transferred_bytes"`
	CurrentFile      string          `json:"current_file"`
	ImportedCount    int             `json:"imported_count"`
	SkippedCount     int             `json:"skipped_count"`
	FailedCount      int             `json:"failed_count"`
	Status           string          `json:"status"`
	Error            string          `json:"error"`
	Result           json.RawMessage `json:"result"`
	SourceType       string          `json:"source_type"`
	Source           string          `json:"source"`
	Progress         float64         `json:"progress"`
	Downloader       string          `json:"downloader"`
}

// ---------- 测试用例 ----------

func TestOfflineDownloadPermissionAndSettings(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	fake, fakeSrv := newFakeAria2(t, "rpc-secret")

	// 默认关闭：可用状态为 false
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/offline/availability", nil, alice.AccessToken)
	expectOK(t, rec, env)
	avail := mustData[map[string]any](t, env)
	if avail["enabled"] != false || avail["available"] != false || avail["downloader"] != "aria2" {
		t.Fatalf("默认可用状态异常: %+v", avail)
	}

	// 普通用户默认没有 offline:use 权限
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "magnet", "source": "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=test",
	})
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 开启但未配置下载器地址 → 校验失败
	rec, env = updateOfflineSettings(t, h, admin.AccessToken, map[string]any{"offline_enabled": true})
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 配置 aria2 并开启：secret 不回传明文
	rec, env = updateOfflineSettings(t, h, admin.AccessToken, map[string]any{
		"offline_enabled":       true,
		"offline_downloader":    "aria2",
		"offline_aria2_rpc_url": fakeSrv.URL,
		"offline_aria2_secret":  "rpc-secret",
		"offline_download_dir":  "/downloads",
	})
	expectOK(t, rec, env)
	if strings.Contains(string(env.Data), "rpc-secret") || strings.Contains(string(env.Data), "offline_aria2_secret\"") {
		t.Fatalf("设置响应不应回传 aria2 密钥明文: %s", string(env.Data))
	}
	settings := mustData[map[string]any](t, env)
	if settings["offline_aria2_secret_set"] != true || settings["offline_downloader"] != "aria2" || settings["offline_download_dir"] != "/downloads" {
		t.Fatalf("离线设置回显异常: %+v", settings)
	}

	// 管理员测试下载器连通性
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/settings/offline/test", nil, admin.AccessToken)
	expectOK(t, rec, env)
	testRes := mustData[map[string]any](t, env)
	if testRes["downloader"] != "aria2" || testRes["version"] != "1.36.0-fake" {
		t.Fatalf("下载器测试结果异常: %+v", testRes)
	}

	// 权限目录中包含 offline:use
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/permissions", nil, admin.AccessToken)
	expectOK(t, rec, env)
	if !strings.Contains(string(env.Data), `"resource":"offline"`) || !strings.Contains(string(env.Data), `"action":"use"`) {
		t.Fatalf("权限目录缺少 offline:use: %s", string(env.Data))
	}

	// 未授权用户仍被拒绝
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "magnet", "source": "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=test",
	})
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 管理员授权后可用
	grantOfflinePermission(t, h, admin.AccessToken, alice.User.ID)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/offline/availability", nil, alice.AccessToken)
	expectOK(t, rec, env)
	avail = mustData[map[string]any](t, env)
	if avail["available"] != true || avail["supports_http"] != true || avail["supports_magnet"] != true || avail["supports_torrent"] != true {
		t.Fatalf("配置完成后可用状态异常: %+v", avail)
	}

	// 关闭开关后创建任务被拒绝（code 81001）
	rec, env = updateOfflineSettings(t, h, admin.AccessToken, map[string]any{"offline_enabled": false})
	expectOK(t, rec, env)
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "magnet", "source": "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=test",
	})
	expectErr(t, rec, env, http.StatusForbidden, 81001)
	_ = fake
}

func TestOfflineDownloadAria2ProgressAndImport(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	fake, fakeSrv := newFakeAria2(t, "secret-1")
	grantOfflinePermission(t, h, admin.AccessToken, alice.User.ID)
	rec, env := updateOfflineSettings(t, h, admin.AccessToken, map[string]any{
		"offline_enabled": true, "offline_downloader": "aria2",
		"offline_aria2_rpc_url": fakeSrv.URL, "offline_aria2_secret": "secret-1",
		"offline_download_dir": "/srv/downloads",
	})
	expectOK(t, rec, env)

	folder := createTestFolder(t, h, alice.AccessToken, 0, "下载")
	downloadPath := filepath.Join(t.TempDir(), "ubuntu.iso")
	contents := []byte("hello offline download file content")
	if err := os.WriteFile(downloadPath, contents, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 创建磁力任务
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "magnet",
		"source":      "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Ubuntu+ISO",
		"parent_id":   folder.ID,
	})
	expectOK(t, rec, env)
	task := mustData[testOfflineTransferTask](t, env)
	if task.Type != "offline" || task.Status != "pending" || task.SourceType != "magnet" || task.Name != "Ubuntu ISO" || task.ParentID != folder.ID {
		t.Fatalf("任务创建结果异常: %+v", task)
	}

	// 传输列表包含离线任务且 offline_active=1
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/transfers?type=offline", nil, alice.AccessToken)
	expectOK(t, rec, env)
	list := mustData[testTransferList](t, env)
	if list.OfflineActive != 1 || len(list.Items) != 1 || list.Items[0].ID != task.ID {
		t.Fatalf("传输列表离线任务统计异常: %+v", list)
	}

	// 2. 第一轮调度：提交 aria2 并轮询到 42%
	offlineProcess(t, srv)
	fake.mu.Lock()
	fakeTasks := 0
	var gid string
	for id, ft := range fake.tasks {
		gid = id
		fakeTasks++
		ft.TotalLength = 1000
		ft.CompletedLength = 420
		ft.Status = "active"
		ft.Files = append(ft.Files, struct {
			Path   string
			Length int64
			Done   int64
		}{Path: downloadPath, Length: 1000, Done: 420})
	}
	fake.mu.Unlock()
	if fakeTasks != 1 || len(fake.addURIs) != 1 || !strings.HasPrefix(fake.addURIs[0], "magnet:?xt=urn:btih:") {
		t.Fatalf("aria2 提交异常: tasks=%d addURIs=%v", fakeTasks, fake.addURIs)
	}
	// 再驱动一轮以刷新进度
	offlineProcess(t, srv)

	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	running := mustData[testOfflineTransferTask](t, env)
	if running.Status != "running" || running.Downloader != "aria2" || running.Progress != 42 || running.TransferredBytes != 420 || running.CurrentFile != "ubuntu.iso" {
		t.Fatalf("进度刷新异常: %+v", running)
	}

	// 3. 下载完成 → 导入网盘并清理临时文件
	fake.mu.Lock()
	ft := fake.tasks[gid]
	ft.Status = "complete"
	ft.TotalLength = int64(len(contents))
	ft.CompletedLength = int64(len(contents))
	ft.Files[0].Length = int64(len(contents))
	ft.Files[0].Done = int64(len(contents))
	fake.mu.Unlock()
	offlineProcess(t, srv)

	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	done := mustData[testOfflineTransferTask](t, env)
	if done.Status != "done" || done.Progress != 100 || done.Error != "" || done.Size != int64(len(contents)) {
		t.Fatalf("离线任务未完成: %+v", done)
	}
	if len(done.Result) == 0 {
		t.Fatal("离线任务缺少 result")
	}
	var result testOfflineResult
	if err := json.Unmarshal(done.Result, &result); err != nil {
		t.Fatalf("解析离线结果失败: %v", err)
	}
	if result.ImportedCount != 1 || result.Downloader != "aria2" || result.File == nil || result.File.Name != "ubuntu.iso" || result.File.Size != int64(len(contents)) {
		t.Fatalf("离线导入结果异常: %+v", result)
	}

	files := listTestFiles(t, h, alice.AccessToken, fmt.Sprintf("?parent_id=%d", folder.ID))
	if len(files.Items) != 1 || files.Items[0].Name != "ubuntu.iso" || files.Items[0].Size != int64(len(contents)) {
		t.Fatalf("导入后的网盘文件异常: %+v", files)
	}
	if _, err := os.Stat(downloadPath); !os.IsNotExist(err) {
		t.Fatalf("导入成功后应清理下载临时文件, stat err=%v", err)
	}
	fake.mu.Lock()
	removed := len(fake.removed)
	fake.mu.Unlock()
	if removed != 1 {
		t.Fatalf("导入成功后应清理 aria2 下载记录, removed=%d", removed)
	}

	// 清理已结束任务
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/transfers?type=offline", nil, alice.AccessToken)
	expectOK(t, rec, env)
}

func TestOfflineDownloadTorrentFolderImport(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	fake, fakeSrv := newFakeAria2(t, "")
	grantOfflinePermission(t, h, admin.AccessToken, alice.User.ID)
	rec, env := updateOfflineSettings(t, h, admin.AccessToken, map[string]any{
		"offline_enabled": true, "offline_downloader": "aria2", "offline_aria2_rpc_url": fakeSrv.URL,
	})
	expectOK(t, rec, env)

	// 构造多文件任务真实目录
	root := filepath.Join(t.TempDir(), "MyTorrent")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	aPath := filepath.Join(root, "a.txt")
	bPath := filepath.Join(root, "sub", "b.txt")
	_ = os.WriteFile(aPath, []byte("aaa"), 0o644)
	_ = os.WriteFile(bPath, []byte("bbbb"), 0o644)

	rec, env = uploadOfflineTorrent(t, h, alice.AccessToken, 0, "MyTorrent.torrent", minimalTorrent("MyTorrent"), "")
	expectOK(t, rec, env)
	task := mustData[testOfflineTransferTask](t, env)
	if task.Type != "offline" || task.SourceType != "torrent" || task.Name != "MyTorrent" || task.Status != "pending" {
		t.Fatalf("种子任务创建异常: %+v", task)
	}

	offlineProcess(t, srv) // 提交
	fake.mu.Lock()
	if fake.addTorrent != 1 || len(fake.tasks) != 1 {
		fake.mu.Unlock()
		t.Fatalf("aria2 未收到种子任务: addTorrent=%d", fake.addTorrent)
	}
	var gid string
	for id := range fake.tasks {
		gid = id
	}
	ft := fake.tasks[gid]
	ft.Dir = filepath.Dir(root)
	ft.BTName = "MyTorrent"
	ft.Status = "complete"
	ft.TotalLength = 7
	ft.CompletedLength = 7
	ft.Files = append(ft.Files,
		struct {
			Path   string
			Length int64
			Done   int64
		}{Path: aPath, Length: 3, Done: 3},
		struct {
			Path   string
			Length int64
			Done   int64
		}{Path: bPath, Length: 4, Done: 4},
	)
	fake.mu.Unlock()
	offlineProcess(t, srv)

	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	done := mustData[testOfflineTransferTask](t, env)
	if done.Status != "done" || done.ImportedCount != 2 {
		t.Fatalf("种子目录导入未完成: %+v", done)
	}
	var result testOfflineResult
	if err := json.Unmarshal(done.Result, &result); err != nil {
		t.Fatalf("解析结果失败: %v", err)
	}
	if !result.IsDir || result.File == nil || result.File.Name != "MyTorrent" || result.File.Kind != model.FileKindDir || result.ImportedCount != 2 {
		t.Fatalf("种子目录导入结果异常: %+v", result)
	}

	// 校验目录结构与内容
	top := listTestFiles(t, h, alice.AccessToken, "?parent_id=0")
	if len(top.Items) != 1 || top.Items[0].Name != "MyTorrent" || top.Items[0].Kind != model.FileKindDir {
		t.Fatalf("根目录下未创建 MyTorrent 文件夹: %+v", top)
	}
	rootID := top.Items[0].ID
	inner := listTestFiles(t, h, alice.AccessToken, fmt.Sprintf("?parent_id=%d", rootID))
	foundSub := false
	foundA := false
	var subID uint64
	for _, item := range inner.Items {
		switch item.Name {
		case "a.txt":
			foundA = item.Size == 3
		case "sub":
			foundSub = item.Kind == model.FileKindDir
			subID = item.ID
		}
	}
	if !foundA || !foundSub || subID == 0 {
		t.Fatalf("MyTorrent 子项不完整: %+v", inner)
	}
	subList := listTestFiles(t, h, alice.AccessToken, fmt.Sprintf("?parent_id=%d", subID))
	if len(subList.Items) != 1 || subList.Items[0].Name != "b.txt" {
		t.Fatalf("子目录内容异常: %+v", subList)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("导入完成后应清理下载临时目录, stat err=%v", err)
	}
}

func TestOfflineDownloadQBittorrentAndErrors(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	fake, fakeSrv := newFakeQBT(t, "admin", "qbt-pass")
	grantOfflinePermission(t, h, admin.AccessToken, alice.User.ID)
	rec, env := updateOfflineSettings(t, h, admin.AccessToken, map[string]any{
		"offline_enabled": true, "offline_downloader": "qbittorrent",
		"offline_qbittorrent_url":      fakeSrv.URL,
		"offline_qbittorrent_username": "admin",
		"offline_qbittorrent_password": "qbt-pass",
	})
	expectOK(t, rec, env)
	if strings.Contains(string(env.Data), "qbt-pass") || strings.Contains(string(env.Data), "offline_qbittorrent_password\"") {
		t.Fatalf("设置响应不应回传 qBittorrent 密码明文: %s", string(env.Data))
	}
	settings := mustData[map[string]any](t, env)
	if settings["offline_qbittorrent_password_set"] != true {
		t.Fatalf("密码设置状态异常: %+v", settings)
	}

	// 测试连接
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/settings/offline/test", nil, admin.AccessToken)
	expectOK(t, rec, env)
	testRes := mustData[map[string]any](t, env)
	if testRes["downloader"] != "qbittorrent" || testRes["version"] != "v5.0.0-fake" {
		t.Fatalf("qBittorrent 测试结果异常: %+v", testRes)
	}

	// availability 标明不支持 HTTP
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/offline/availability", nil, alice.AccessToken)
	expectOK(t, rec, env)
	avail := mustData[map[string]any](t, env)
	if avail["downloader"] != "qbittorrent" || avail["supports_http"] != false || avail["supports_magnet"] != true || avail["supports_torrent"] != true {
		t.Fatalf("qBittorrent 能力声明异常: %+v", avail)
	}

	// HTTP 直链（qBittorrent 不支持）
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "http", "source": "https://example.com/file.iso",
	})
	expectErr(t, rec, env, http.StatusBadRequest, 81004)

	// 非法磁力链
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "magnet", "source": "not-a-magnet",
	})
	expectErr(t, rec, env, http.StatusBadRequest, 81005)

	// 非法种子文件
	rec, env = uploadOfflineTorrent(t, h, alice.AccessToken, 0, "bad.torrent", []byte("not bencode"), "")
	expectErr(t, rec, env, http.StatusBadRequest, 81005)

	// 合法磁力任务
	downloadFile := filepath.Join(t.TempDir(), "movie.mkv")
	payload := []byte("qbt video content")
	_ = os.WriteFile(downloadFile, payload, 0o644)
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{
		"source_type": "magnet",
		"source":      "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Movie",
	})
	expectOK(t, rec, env)
	task := mustData[testOfflineTransferTask](t, env)

	offlineProcess(t, srv) // 提交 + 首次轮询（初始 downloading 0%）
	fake.mu.Lock()
	if fake.addCalls != 1 || len(fake.torrents) != 1 {
		fake.mu.Unlock()
		t.Fatalf("qBittorrent 未收到任务: addCalls=%d", fake.addCalls)
	}
	var tr *fakeQBTTorrent
	for _, item := range fake.torrents {
		tr = item
	}
	tr.Name = "Movie.mkv"
	tr.State = "downloading"
	tr.Progress = 0.5
	tr.Size = 100
	tr.AmountLeft = 50
	fake.mu.Unlock()
	offlineProcess(t, srv)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	mid := mustData[testOfflineTransferTask](t, env)
	if mid.Status != "running" || mid.Progress != 50 || mid.TransferredBytes != 50 || mid.Downloader != "qbittorrent" {
		t.Fatalf("qBittorrent 进度异常: %+v", mid)
	}

	// 完成
	fake.mu.Lock()
	tr.State = "uploading"
	tr.Progress = 1
	tr.Size = int64(len(payload))
	tr.AmountLeft = 0
	tr.ContentPath = downloadFile
	tr.Files = append(tr.Files, struct {
		Name string
		Size int64
	}{Name: "Movie.mkv", Size: int64(len(payload))})
	fake.mu.Unlock()
	offlineProcess(t, srv)

	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	done := mustData[testOfflineTransferTask](t, env)
	if done.Status != "done" || done.ImportedCount != 1 {
		t.Fatalf("qBittorrent 任务未完成: %+v", done)
	}
	if _, err := os.Stat(downloadFile); !os.IsNotExist(err) {
		t.Fatalf("导入后应清理临时文件: %v", err)
	}
	fake.mu.Lock()
	deleted := len(fake.deleted)
	fake.mu.Unlock()
	if deleted == 0 {
		t.Fatal("导入后应请求 qBittorrent 删除任务")
	}
}

func TestOfflineDownloadCancelRetryAndFailure(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	fake, fakeSrv := newFakeAria2(t, "")
	grantOfflinePermission(t, h, admin.AccessToken, alice.User.ID)
	rec, env := updateOfflineSettings(t, h, admin.AccessToken, map[string]any{
		"offline_enabled": true, "offline_downloader": "aria2", "offline_aria2_rpc_url": fakeSrv.URL,
	})
	expectOK(t, rec, env)

	magnet := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=CancelMe"
	rec, env = createOfflineTask(t, h, alice.AccessToken, map[string]any{"source_type": "magnet", "source": magnet})
	expectOK(t, rec, env)
	task := mustData[testOfflineTransferTask](t, env)

	// 排队中取消
	rec, env = callAPI(t, h, http.MethodPost, fmt.Sprintf("/api/v1/transfers/%d/cancel", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	if cur := mustData[testOfflineTransferTask](t, env); cur.Status != "canceled" {
		t.Fatalf("取消排队任务失败: %+v", cur)
	}

	// 重试 → pending
	rec, env = callAPI(t, h, http.MethodPost, fmt.Sprintf("/api/v1/transfers/%d/retry", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	retried := mustData[testOfflineTransferTask](t, env)
	if retried.Status != "pending" || retried.Error != "" {
		t.Fatalf("重试未重置任务: %+v", retried)
	}
	srv.Services().Offline.ProcessOnce(context.Background())
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	running := mustData[testOfflineTransferTask](t, env)
	if running.Status != "running" {
		t.Fatalf("重试后未进入运行状态: %+v", running)
	}

	// 运行中取消 → 通知下载器 forceRemove
	rec, env = callAPI(t, h, http.MethodPost, fmt.Sprintf("/api/v1/transfers/%d/cancel", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	if cur := mustData[testOfflineTransferTask](t, env); cur.Status != "canceled" {
		t.Fatalf("取消运行中任务失败: %+v", cur)
	}
	fake.mu.Lock()
	force := len(fake.force)
	fake.mu.Unlock()
	if force == 0 {
		t.Fatal("取消运行中任务应调用 aria2.forceRemove")
	}

	// 失败任务：错误状态写入 error，可重试
	rec, env = callAPI(t, h, http.MethodPost, fmt.Sprintf("/api/v1/transfers/%d/retry", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	srv.Services().Offline.ProcessOnce(context.Background())
	fake.mu.Lock()
	var gid string
	for id := range fake.tasks {
		gid = id
	}
	ft := fake.tasks[gid]
	ft.Status = "error"
	ft.ErrorCode = "3"
	ft.ErrorMessage = "Resource not found"
	fake.mu.Unlock()
	srv.Services().Offline.ProcessOnce(context.Background())
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	failed := mustData[testOfflineTransferTask](t, env)
	if failed.Status != "failed" || !strings.Contains(failed.Error, "Resource not found") {
		t.Fatalf("下载失败状态异常: %+v", failed)
	}

	// 下载器侧任务丢失（重启后 GID 不存在）→ 失败提示
	rec, env = callAPI(t, h, http.MethodPost, fmt.Sprintf("/api/v1/transfers/%d/retry", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	srv.Services().Offline.ProcessOnce(context.Background())
	fake.mu.Lock()
	for _, item := range fake.tasks {
		item.Status = "removed"
	}
	fake.mu.Unlock()
	// 模拟 tellStatus 找不到 GID：清空任务表
	fake.mu.Lock()
	fake.tasks = map[string]*fakeAria2Task{}
	fake.mu.Unlock()
	srv.Services().Offline.ProcessOnce(context.Background())
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	lost := mustData[testOfflineTransferTask](t, env)
	if lost.Status != "failed" || !strings.Contains(lost.Error, "已被移除") {
		t.Fatalf("下载器任务丢失状态异常: %+v", lost)
	}

	// 移除已结束任务
	rec, env = callAPI(t, h, http.MethodDelete, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/transfers/%d", task.ID), nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
}
