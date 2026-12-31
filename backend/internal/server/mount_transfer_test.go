package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	xwebdav "golang.org/x/net/webdav"
)

// fakeRemoteWebDAV 启动一个带 Basic 认证的标准 WebDAV 服务端（基于 x/net/webdav），
// 模拟「另一台服务器」（如另一个 PanLite 实例的 /webdav 入口）。
func fakeRemoteWebDAV(t *testing.T, user, pass string) (*httptest.Server, string) {
	t.Helper()
	root := t.TempDir()
	h := &xwebdav.Handler{FileSystem: xwebdav.Dir(root), LockSystem: xwebdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="remote"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, root
}

type testMountTransferResult struct {
	PolicyID      uint64      `json:"policy_id"`
	Direction     string      `json:"direction"`
	RemotePath    string      `json:"remote_path"`
	Name          string      `json:"name"`
	Size          int64       `json:"size"`
	IsDir         bool        `json:"is_dir"`
	File          testFileDTO `json:"file"`
	ImportedCount int         `json:"imported_count"`
	SkippedCount  int         `json:"skipped_count"`
	FailedCount   int         `json:"failed_count"`
	Errors        []string    `json:"errors"`
}

// testTransferTask 是 GET /transfers/:id 返回的传输任务记录。
type testTransferTask struct {
	ID               uint64          `json:"id"`
	Type             string          `json:"type"`
	PolicyID         uint64          `json:"policy_id"`
	PolicyName       string          `json:"policy_name"`
	Name             string          `json:"name"`
	RemotePath       string          `json:"remote_path"`
	ParentID         uint64          `json:"parent_id"`
	FileID           uint64          `json:"file_id"`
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
	FinishedAt       *string         `json:"finished_at"`
}

// runMountTransfer 驱动后台传输 worker 同步完成刚入队的任务（测试环境不启动 worker 循环），
// 并返回以任务 result（MountTransferResult）为 data 的信封，复用既有同步语义断言。
func runMountTransfer(t *testing.T, srv *Server, h http.Handler, token string, env envelope) envelope {
	t.Helper()
	task := mustData[testTransferTask](t, env)
	if task.Status != "pending" {
		t.Fatalf("入队后任务应为 pending: %+v", task)
	}
	for i := 0; i < 8; i += 1 {
		processed, err := srv.Services().Transfers.ProcessOne(context.Background())
		if err != nil {
			t.Fatalf("执行传输任务失败: %v", err)
		}
		if !processed {
			break
		}
	}
	rec, env2 := callAPI(t, h, http.MethodGet, "/api/v1/transfers/"+uintToStr(task.ID), nil, token)
	expectOK(t, rec, env2)
	done := mustData[testTransferTask](t, env2)
	if done.Status != "done" {
		t.Fatalf("传输任务未成功: status=%s error=%s", done.Status, done.Error)
	}
	if len(done.Result) == 0 {
		t.Fatalf("传输任务缺少 result: %+v", done)
	}
	return envelope{Code: 0, Message: "ok", Data: done.Result}
}

func TestPersonalWebDAVMountAndCrossServerTransfer(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	admin := adminLogin(t, srv, h)
	remote, remoteRoot := fakeRemoteWebDAV(t, "alice", "dav-pass")

	// 远端服务器已有文件：/remote/docs/notes.md 与 /remote/readme.txt
	if err := os.MkdirAll(filepath.Join(remoteRoot, "webdav", "remote", "docs"), 0o755); err != nil {
		t.Fatalf("mkdir remote: %v", err)
	}
	remoteNote := []byte("# remote note\n跨服务器共享")
	if err := os.WriteFile(filepath.Join(remoteRoot, "webdav", "remote", "docs", "notes.md"), remoteNote, 0o644); err != nil {
		t.Fatalf("seed remote note: %v", err)
	}

	// 校验：全局管理员创建 WebDAV 存储池同样执行字段校验（缺少密码被拒绝）
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "全局缺密码", "driver": "webdav",
		"config": map[string]any{"base_url": remote.URL + "/webdav", "username": "alice"},
	}, admin.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("全局缺密码应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "缺密码", "driver": "webdav", "config": map[string]any{"base_url": remote.URL + "/webdav", "username": "alice"},
	}, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("缺密码应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "坏地址", "driver": "webdav", "config": map[string]any{"base_url": "ftp://x", "username": "a", "password": "b"},
	}, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("非 http(s) 地址应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "非法标识", "driver": "webdav", "config": map[string]any{
			"base_url": remote.URL + "/webdav", "username": "alice", "password": "dav-pass",
			"user_agent": strings.Repeat("a", 256),
		},
	}, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("超长客户端标识应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}

	// 创建个人 WebDAV 存储（配置自定义客户端标识，验证持久化与脱敏返回）
	cfgWithUA := map[string]any{
		"base_url": remote.URL + "/webdav", "username": "alice", "password": "dav-pass",
		"mount_path": "/remote", "user_agent": "  PanLite-Custom/2.0  ",
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "我的 WebDAV", "driver": "webdav", "config": cfgWithUA,
	}, alice.AccessToken)
	expectOK(t, rec, env)
	policy := mustData[testStoragePolicy](t, env)
	if policy.Driver != "webdav" || policy.TransferMode != "proxy" || !policy.HasSecret || policy.Config["password"] != "" {
		t.Fatalf("创建 webdav 策略结果异常: %+v", policy)
	}
	if ua, _ := policy.Config["user_agent"].(string); ua != "PanLite-Custom/2.0" {
		t.Fatalf("客户端标识未持久化或未去空白: %+v", policy.Config["user_agent"])
	}
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 连通性测试
	rec, env = callAPI(t, h, http.MethodPost, base+"/test", nil, alice.AccessToken)
	expectOK(t, rec, env)

	// 浏览远端目录：可直览 + 列目录
	rec, env = callAPI(t, h, http.MethodGet, base+"/files?path=docs", nil, alice.AccessToken)
	expectOK(t, rec, env)
	list := mustData[mountTestList](t, env)
	if len(list.Entries) != 1 || list.Entries[0].Name != "notes.md" || list.Entries[0].Kind != "file" {
		t.Fatalf("webdav 列目录异常: %+v", list)
	}

	// 1) 导入：远端文件下载到「全部文件」根目录
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": 0, "conflict": "rename",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	first := mustData[testMountTransferResult](t, env)
	if first.Direction != "import" || first.Name != "notes.md" || first.Size != int64(len(remoteNote)) || first.File.ID == 0 {
		t.Fatalf("导入结果异常: %+v", first)
	}
	// 验证 VFS 内容与配额扣减
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(first.File.ID)+"/content", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if content := mustData[mountTestContent](t, env); content.Content != string(remoteNote) {
		t.Fatalf("导入后文件内容不一致: %q", content.Content)
	}

	// 2) 同名冲突 rename：保留两者并自动追加序号
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": 0, "conflict": "rename",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	renamed := mustData[testMountTransferResult](t, env)
	if renamed.Name == "notes.md" || renamed.File.ID == first.File.ID || !strings.Contains(renamed.Name, "notes") {
		t.Fatalf("rename 冲突结果异常: %+v", renamed)
	}

	// 3) 同名冲突 skip：返回已存在文件（不重复创建）
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": 0, "conflict": "skip",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	skipped := mustData[testMountTransferResult](t, env)
	if skipped.File.ID != first.File.ID || skipped.Name != "notes.md" {
		t.Fatalf("skip 冲突结果异常: %+v", skipped)
	}

	// 4) 同名冲突 overwrite：旧文件移入回收站，同名新文件生效
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": 0, "conflict": "overwrite",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	overwritten := mustData[testMountTransferResult](t, env)
	if overwritten.Name != "notes.md" || overwritten.File.ID == first.File.ID {
		t.Fatalf("overwrite 冲突结果异常: %+v", overwritten)
	}

	// 5) 导入到指定文件夹 + 跳过文件夹 / 非法路径 / 不存在路径
	folder := createTestFolder(t, h, alice.AccessToken, 0, "导入目录")
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": folder.ID,
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	inFolder := mustData[testMountTransferResult](t, env)
	if inFolder.File.ParentID != folder.ID {
		t.Fatalf("导入目标文件夹不正确: %+v", inFolder.File)
	}
	// 导入文件夹：递归下载 docs 目录（含 notes.md）
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs", "parent_id": folder.ID, "conflict": "rename",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	folderRes := mustData[testMountTransferResult](t, env)
	if !folderRes.IsDir || folderRes.File.Kind != "dir" || folderRes.File.ParentID != folder.ID ||
		folderRes.Name != "docs" || folderRes.ImportedCount != 1 || folderRes.FailedCount != 0 || folderRes.Size != int64(len(remoteNote)) {
		t.Fatalf("导入文件夹结果异常: %+v", folderRes)
	}
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{"path": "../secret.txt"}, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("非法路径应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{"path": "docs/missing.txt"}, alice.AccessToken)
	if rec.Code == http.StatusOK {
		t.Fatalf("不存在的远端文件应失败: env=%+v", env)
	}

	// 6) 导出：把「全部文件」中的本机文件上传到远端挂载目录，保持原文件名
	localData := []byte("来自 PanLite 服务器的文件内容")
	localFile := uploadTestFile(t, h, alice.AccessToken, 0, "本机 文件.txt", localData)
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{
		"file_id": localFile.ID, "path": "docs",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	exported := mustData[testMountTransferResult](t, env)
	if exported.Direction != "export" || exported.RemotePath != "docs/本机 文件.txt" || exported.Size != int64(len(localData)) {
		t.Fatalf("导出结果异常: %+v", exported)
	}
	onRemote, err := os.ReadFile(filepath.Join(remoteRoot, "webdav", "remote", "docs", "本机 文件.txt"))
	if err != nil || string(onRemote) != string(localData) {
		t.Fatalf("远端文件内容不一致: %q, %v", onRemote, err)
	}
	// 远端列表可见刚上传的文件
	rec, env = callAPI(t, h, http.MethodGet, base+"/files?path=docs", nil, alice.AccessToken)
	expectOK(t, rec, env)
	docsList := mustData[mountTestList](t, env)
	foundExported := false
	for _, e := range docsList.Entries {
		if e.Name == "本机 文件.txt" && e.Kind == "file" {
			foundExported = true
		}
	}
	if !foundExported {
		t.Fatalf("远端 docs 未找到导出的文件: %+v", docsList.Entries)
	}
	// 再次导出同名文件：拒绝覆盖（409/30003）
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{
		"file_id": localFile.ID, "path": "docs",
	}, alice.AccessToken)
	if rec.Code != http.StatusConflict || env.Code != 30003 {
		t.Fatalf("导出同名冲突应返回 409/30003: status=%d env=%+v", rec.Code, env)
	}
	// 导出到不存在的远端目录
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{
		"file_id": localFile.ID, "path": "no-such-dir",
	}, alice.AccessToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("导出到不存在目录应返回 404: status=%d env=%+v", rec.Code, env)
	}
	// 文件夹不支持导出
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{
		"file_id": folder.ID, "path": "",
	}, alice.AccessToken)
	if rec.Code == http.StatusOK {
		t.Fatalf("导出文件夹应失败: env=%+v", env)
	}

	// 7) 跨用户隔离：bob 不能操作 alice 的挂载空间
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{"path": "docs/notes.md"}, bob.AccessToken)
	if rec.Code == http.StatusOK {
		t.Fatalf("bob 不应能导入 alice 的挂载文件: env=%+v", env)
	}
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{"file_id": localFile.ID}, bob.AccessToken)
	if rec.Code == http.StatusOK {
		t.Fatalf("bob 不应能向 alice 的挂载空间导出: env=%+v", env)
	}

	// 8) 更新策略：密码留空保留原值，仍可连通
	rec, env = callAPI(t, h, http.MethodPut, base, map[string]any{
		"name": "我的 WebDAV（改名）",
		"config": map[string]any{
			"base_url": remote.URL + "/webdav", "username": "alice", "password": "", "mount_path": "/remote",
		},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, base+"/test", nil, alice.AccessToken)
	expectOK(t, rec, env)
}

// TestGlobalWebDAVPool 覆盖：管理员把 WebDAV 挂载配置为系统级全局存储池后，
// 系统级分配可将用户上传落到 WebDAV 池（内容寻址写入），下载可用，用户侧不暴露该池配置，
// 管理后台可见用量 / 容量，更新密码留空保留原值。
func TestGlobalWebDAVPool(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	remote, remoteRoot := fakeRemoteWebDAV(t, "pool", "pool-pass")
	if err := os.MkdirAll(filepath.Join(remoteRoot, "webdav", "pool"), 0o755); err != nil {
		t.Fatalf("mkdir remote pool: %v", err)
	}

	// 先把默认本地池容量上限压到 1 字节（写满），使系统分配顺序切换到新的 WebDAV 池
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, admin.AccessToken)
	expectOK(t, rec, env)
	existing := mustData[testStorageList](t, env)
	if len(existing.Items) == 0 {
		t.Fatal("缺少默认全局存储池")
	}
	localPool := existing.Items[0]
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/storages/"+uintToStr(localPool.ID), map[string]any{
		"config": map[string]any{"capacity_bytes": 1},
	}, admin.AccessToken)
	expectOK(t, rec, env)

	// 管理员创建全局 WebDAV 存储池
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "WebDAV 系统池", "driver": "webdav",
		"config": map[string]any{
			"base_url": remote.URL + "/webdav", "username": "pool", "password": "pool-pass",
			"mount_path": "/pool", "user_agent": "PanLite-Pool/1.0", "capacity_bytes": 1024,
		},
	}, admin.AccessToken)
	expectOK(t, rec, env)
	pool := mustData[testStoragePolicy](t, env)
	if pool.Driver != "webdav" || pool.Personal || pool.TransferMode != "proxy" || !pool.HasSecret || pool.Config["password"] != "" {
		t.Fatalf("全局 webdav 池创建异常: %+v", pool)
	}
	if pool.RootPath != "/pool" || pool.Config["user_agent"] != "PanLite-Pool/1.0" {
		t.Fatalf("全局 webdav 池 root_path / user_agent 异常: %+v", pool)
	}
	poolBase := "/api/v1/admin/storages/" + uintToStr(pool.ID)

	// 连通性测试
	rec, env = callAPI(t, h, http.MethodPost, poolBase+"/test", nil, admin.AccessToken)
	expectOK(t, rec, env)

	// 普通用户不可见管理员全局 WebDAV 池（不泄露配置 / 凭据 / 地址），也不会作为挂载空间列表项
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/storages", nil, alice.AccessToken)
	expectOK(t, rec, env)
	userList := mustData[testStorageList](t, env)
	if len(userList.Items) != 0 {
		t.Fatalf("普通用户不应看到管理员全局存储池: %+v", userList.Items)
	}
	for _, secret := range []string{"WebDAV 系统池", "pool-pass", remote.URL} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("用户存储列表泄露全局 WebDAV 池信息 %q: %s", secret, rec.Body.String())
		}
	}

	// 上传：系统分配命中 WebDAV 池，按内容寻址写入远端目录
	data := []byte("system pool webdav content")
	file := uploadTestFile(t, h, alice.AccessToken, 0, "pool.txt", data)
	if file.PolicyID != pool.ID {
		t.Fatalf("上传应落入 WebDAV 系统池 %d，实际 %d", pool.ID, file.PolicyID)
	}
	// 下载内容一致
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(file.ID)+"/download", nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(data) {
		t.Fatalf("从 WebDAV 系统池下载失败: status=%d body=%q", rec.Code, rec.Body.String())
	}
	// 远端挂载目录下存在内容寻址对象文件（原始字节）
	foundObject := false
	_ = filepath.WalkDir(filepath.Join(remoteRoot, "webdav", "pool"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, rerr := os.ReadFile(p); rerr == nil && string(b) == string(data) {
				foundObject = true
			}
		}
		return nil
	})
	if !foundObject {
		t.Fatal("远端 WebDAV 挂载目录未找到上传的对象文件")
	}

	// 管理后台列表：用量 / 容量上限 / 剩余可用统计正确
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, admin.AccessToken)
	expectOK(t, rec, env)
	all := mustData[testStorageList](t, env)
	var found *testStoragePolicy
	for i := range all.Items {
		if all.Items[i].ID == pool.ID {
			found = &all.Items[i]
		}
	}
	if found == nil || found.UsedBytes != int64(len(data)) || found.FreeBytes != 1024-int64(len(data)) ||
		found.Capacity == nil || found.Capacity.LimitBytes != 1024 {
		t.Fatalf("全局 WebDAV 池用量 / 容量统计异常: %+v", found)
	}

	// 更新：密码留空保留原值，仍可连通、下载不受影响
	rec, env = callAPI(t, h, http.MethodPut, poolBase, map[string]any{
		"name": "WebDAV 系统池（改名）",
		"config": map[string]any{
			"base_url": remote.URL + "/webdav", "username": "pool", "password": "", "mount_path": "/pool",
		},
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, poolBase+"/test", nil, admin.AccessToken)
	expectOK(t, rec, env)
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(file.ID)+"/download", nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(data) {
		t.Fatalf("更新后从 WebDAV 系统池下载失败: status=%d body=%q", rec.Code, rec.Body.String())
	}
	// 有文件引用且作为默认 / 全局池不可随意删除（应返回冲突错误）
	rec, env = callAPI(t, h, http.MethodDelete, poolBase, nil, admin.AccessToken)
	if rec.Code == http.StatusOK {
		t.Fatalf("存在文件引用的 WebDAV 系统池不应被删除: env=%+v", env)
	}
}

// TestMountFolderImportRecursive 覆盖挂载空间文件夹递归保存到「全部文件」：
// 保留多层目录结构与空文件夹、文件内容正确；同名冲突 rename / skip（合并+跳过同名）/ overwrite（覆盖同名文件、合并目录）。
func TestMountFolderImportRecursive(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	remote, remoteRoot := fakeRemoteWebDAV(t, "alice", "dav-pass")
	baseDir := filepath.Join(remoteRoot, "webdav", "remote")
	seed := map[string]string{
		"album/cover.txt":           "cover data",
		"album/2026/spring/note.md": "# spring",
		"album/2026/spring/a.txt":   "alpha",
		"album/2026/summer/b.txt":   "beta",
	}
	// 构造目录与文件：空目录单独创建
	for rel := range seed {
		full := filepath.Join(baseDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(seed[rel]), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if err := os.MkdirAll(filepath.Join(baseDir, "album", "emptydir"), 0o755); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "文件夹测试 WebDAV", "driver": "webdav",
		"config": map[string]any{"base_url": remote.URL + "/webdav", "username": "alice", "password": "dav-pass", "mount_path": "/remote"},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	policy := mustData[mountTestPolicy](t, env)
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 1) 递归导入 album 到根目录
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "album", "parent_id": 0, "conflict": "rename",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	res := mustData[testMountTransferResult](t, env)
	if !res.IsDir || res.File.Kind != "dir" || res.Name != "album" || res.File.ParentID != 0 {
		t.Fatalf("文件夹导入顶层结果异常: %+v", res)
	}
	// seed 中 4 个文件（cover.txt / 2026/spring/note.md / a.txt / summer/b.txt）+ 空目录 emptydir
	if res.ImportedCount != 4 || res.FailedCount != 0 || res.SkippedCount != 0 {
		t.Fatalf("文件夹导入计数异常: %+v", res)
	}

	// 校验目录结构与文件内容：album/2026/spring/note.md
	rootList := listTestFiles(t, h, alice.AccessToken, "?parent_id=0")
	var albumID uint64
	for _, it := range rootList.Items {
		if it.Name == "album" && it.Kind == "dir" {
			albumID = it.ID
		}
	}
	if albumID == 0 {
		t.Fatalf("未在根目录找到 album 文件夹: %+v", rootList.Items)
	}
	albumList := listTestFiles(t, h, alice.AccessToken, "?parent_id="+uintToStr(albumID))
	byName := map[string]testFileDTO{}
	for _, it := range albumList.Items {
		byName[it.Name] = it
	}
	for _, want := range []string{"cover.txt", "2026", "emptydir"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("album 下缺少 %s: %+v", want, albumList.Items)
		}
	}
	if byName["2026"].Kind != "dir" || byName["emptydir"].Kind != "dir" {
		t.Fatalf("album 子目录类型异常: %+v", byName)
	}
	// 深层路径 album/2026/spring/note.md 内容正确
	y2026 := listTestFiles(t, h, alice.AccessToken, "?parent_id="+uintToStr(byName["2026"].ID))
	var springID uint64
	var summerID uint64
	for _, it := range y2026.Items {
		if it.Name == "spring" {
			springID = it.ID
		}
		if it.Name == "summer" {
			summerID = it.ID
		}
	}
	if springID == 0 || summerID == 0 {
		t.Fatalf("2026 下缺少 spring/summer: %+v", y2026.Items)
	}
	springList := listTestFiles(t, h, alice.AccessToken, "?parent_id="+uintToStr(springID))
	var noteID uint64
	for _, it := range springList.Items {
		if it.Name == "note.md" {
			noteID = it.ID
		}
	}
	if noteID == 0 {
		t.Fatalf("spring 下缺少 note.md: %+v", springList.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(noteID)+"/content", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if c := mustData[mountTestContent](t, env); c.Content != "# spring" {
		t.Fatalf("深层文件内容不一致: %q", c.Content)
	}
	summerList := listTestFiles(t, h, alice.AccessToken, "?parent_id="+uintToStr(summerID))
	if len(summerList.Items) != 1 || summerList.Items[0].Name != "b.txt" {
		t.Fatalf("summer 目录内容异常: %+v", summerList.Items)
	}

	// 2) 远端删除一个已有文件后新增一个文件，用 skip 再次导入同一文件夹：合并到既有 album（同名文件夹复用），
	//    已有同名文件跳过、新文件导入
	if err := os.WriteFile(filepath.Join(baseDir, "album", "new.txt"), []byte("new file"), 0o644); err != nil {
		t.Fatalf("write new: %v", err)
	}
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "album", "conflict": "skip",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	skipRes := mustData[testMountTransferResult](t, env)
	if skipRes.Name != "album" || skipRes.File.ID != albumID {
		t.Fatalf("skip 冲突应复用已有同名文件夹: %+v", skipRes)
	}
	if skipRes.ImportedCount != 1 || skipRes.SkippedCount < 4 || skipRes.FailedCount != 0 {
		t.Fatalf("skip 合并导入计数异常: %+v", skipRes)
	}
	albumList2 := listTestFiles(t, h, alice.AccessToken, "?parent_id="+uintToStr(albumID))
	foundNew := false
	for _, it := range albumList2.Items {
		if it.Name == "new.txt" {
			foundNew = true
		}
	}
	if !foundNew || len(albumList2.Items) != 4 {
		t.Fatalf("skip 合并后 album 内容异常（应为 4 项含 new.txt）: %+v", albumList2.Items)
	}

	// 3) 远端修改 cover.txt 内容，用 overwrite 导入：同名文件被覆盖（新元数据 + 新内容），目录复用
	if err := os.WriteFile(filepath.Join(baseDir, "album", "cover.txt"), []byte("cover v2"), 0o644); err != nil {
		t.Fatalf("update cover: %v", err)
	}
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "album", "conflict": "overwrite",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	owRes := mustData[testMountTransferResult](t, env)
	if owRes.File.ID != albumID || owRes.FailedCount != 0 {
		t.Fatalf("overwrite 导入应复用目录且无失败: %+v", owRes)
	}
	albumList3 := listTestFiles(t, h, alice.AccessToken, "?parent_id="+uintToStr(albumID))
	var coverID uint64
	for _, it := range albumList3.Items {
		if it.Name == "cover.txt" {
			coverID = it.ID
		}
	}
	if coverID == 0 {
		t.Fatalf("overwrite 后缺少 cover.txt: %+v", albumList3.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(coverID)+"/content", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if c := mustData[mountTestContent](t, env); c.Content != "cover v2" {
		t.Fatalf("overwrite 后 cover.txt 内容未更新: %q", c.Content)
	}

	// 4) rename 冲突：顶层同级已有同名文件夹，自动新建带序号文件夹
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "album", "conflict": "rename",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	renameRes := mustData[testMountTransferResult](t, env)
	if renameRes.Name == "album" || renameRes.File.ID == albumID || !strings.Contains(renameRes.Name, "album") {
		t.Fatalf("rename 顶层文件夹冲突结果异常: %+v", renameRes)
	}
	if renameRes.ImportedCount != 5 {
		t.Fatalf("rename 新建文件夹应重新导入全部 5 个文件: %+v", renameRes)
	}
	// 5) 整个文件夹跳过：顶层同名且为文件时 skip 不下载
	if err := os.WriteFile(filepath.Join(baseDir, "single.txt"), []byte("single"), 0o644); err != nil {
		t.Fatalf("write single: %v", err)
	}
	uploadTestFile(t, h, alice.AccessToken, 0, "single.txt", []byte("local single"))
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "single.txt", "conflict": "skip",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	_ = mustData[testMountTransferResult](t, env)
	// 6) 非法路径仍拒绝
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{"path": "../x"}, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("非法路径应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}
}

func TestOpenListMountImportAndExport(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	ol := newFakeMountOpenList(t)

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "OpenList 挂载", "driver": "openlist",
		"config": map[string]any{"base_url": ol.URL, "token": "tk-1", "mount_path": "/mnt/existing"},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	policy := mustData[mountTestPolicy](t, env)
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 导入 OpenList 挂载中的文件到「全部文件」
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/a.txt", "parent_id": 0,
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	imported := mustData[testMountTransferResult](t, env)
	if imported.Name != "a.txt" || imported.Size != int64(len("alpha")) {
		t.Fatalf("OpenList 导入结果异常: %+v", imported)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(imported.File.ID)+"/content", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if content := mustData[mountTestContent](t, env); content.Content != "alpha" {
		t.Fatalf("OpenList 导入内容不一致: %q", content.Content)
	}

	// 导出「全部文件」中的文件到 OpenList 挂载目录
	localFile := uploadTestFile(t, h, alice.AccessToken, 0, "export.txt", []byte("to-openlist"))
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{
		"file_id": localFile.ID, "path": "docs",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	env = runMountTransfer(t, srv, h, alice.AccessToken, env)
	exported := mustData[testMountTransferResult](t, env)
	if exported.RemotePath != "docs/export.txt" {
		t.Fatalf("OpenList 导出路径异常: %+v", exported)
	}
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path="+url.QueryEscape("docs/export.txt"), nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "to-openlist" {
		t.Fatalf("OpenList 导出文件下载校验失败: status=%d body=%q", rec.Code, rec.Body.String())
	}
}
