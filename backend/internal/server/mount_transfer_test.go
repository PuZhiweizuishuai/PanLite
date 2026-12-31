package server

import (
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
	PolicyID   uint64      `json:"policy_id"`
	Direction  string      `json:"direction"`
	RemotePath string      `json:"remote_path"`
	Name       string      `json:"name"`
	Size       int64       `json:"size"`
	File       testFileDTO `json:"file"`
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

	baseCfg := map[string]any{
		"base_url": remote.URL + "/webdav", "username": "alice", "password": "dav-pass", "mount_path": "/remote",
	}

	// 校验：WebDAV 仅允许个人存储；缺少密码 / 非 http(s) 地址被拒绝
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "全局 WebDAV", "driver": "webdav", "config": baseCfg,
	}, admin.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("全局 webdav 应被拒绝: status=%d env=%+v", rec.Code, env)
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
	renamed := mustData[testMountTransferResult](t, env)
	if renamed.Name == "notes.md" || renamed.File.ID == first.File.ID || !strings.Contains(renamed.Name, "notes") {
		t.Fatalf("rename 冲突结果异常: %+v", renamed)
	}

	// 3) 同名冲突 skip：返回已存在文件（不重复创建）
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": 0, "conflict": "skip",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	skipped := mustData[testMountTransferResult](t, env)
	if skipped.File.ID != first.File.ID || skipped.Name != "notes.md" {
		t.Fatalf("skip 冲突结果异常: %+v", skipped)
	}

	// 4) 同名冲突 overwrite：旧文件移入回收站，同名新文件生效
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs/notes.md", "parent_id": 0, "conflict": "overwrite",
	}, alice.AccessToken)
	expectOK(t, rec, env)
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
	inFolder := mustData[testMountTransferResult](t, env)
	if inFolder.File.ParentID != folder.ID {
		t.Fatalf("导入目标文件夹不正确: %+v", inFolder.File)
	}
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{"path": "docs"}, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("导入文件夹应返回 400/90001: status=%d env=%+v", rec.Code, env)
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

func TestOpenListMountImportAndExport(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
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
	exported := mustData[testMountTransferResult](t, env)
	if exported.RemotePath != "docs/export.txt" {
		t.Fatalf("OpenList 导出路径异常: %+v", exported)
	}
	rec = rawRequest(t, h, http.MethodGet, base+"/download?path="+url.QueryEscape("docs/export.txt"), nil, alice.AccessToken, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "to-openlist" {
		t.Fatalf("OpenList 导出文件下载校验失败: status=%d body=%q", rec.Code, rec.Body.String())
	}
}
