package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// testTransferList 是 GET /transfers 的返回结构。
type testTransferList struct {
	Items         []testTransferTask `json:"items"`
	ImportActive  int64              `json:"import_active"`
	ExportActive  int64              `json:"export_active"`
	OfflineActive int64              `json:"offline_active"`
}

// TestTransferListLifecycle 覆盖传输列表完整生命周期：
// 入队立即返回 pending（不阻塞等待传输）→ 列表 / 角标 → 取消 → 重试 → 后台完成 →
// 跨用户隔离 → 移除记录 → 导出入队 → 清理已结束 → 非法 type 过滤。
func TestTransferListLifecycle(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	remote, remoteRoot := fakeRemoteWebDAV(t, "alice", "dav-pass")

	baseDir := filepath.Join(remoteRoot, "webdav", "r")
	if err := os.MkdirAll(filepath.Join(baseDir, "docs"), 0o755); err != nil {
		t.Fatalf("mkdir remote: %v", err)
	}
	data := []byte("transfer list content")
	if err := os.WriteFile(filepath.Join(baseDir, "big.txt"), data, 0o644); err != nil {
		t.Fatalf("seed remote: %v", err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "docs", "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatalf("seed remote a: %v", err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "docs", "b.txt"), []byte("beta"), 0o644); err != nil {
		t.Fatalf("seed remote b: %v", err)
	}

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "传输测试 WebDAV", "driver": "webdav",
		"config": map[string]any{"base_url": remote.URL + "/webdav", "username": "alice", "password": "dav-pass", "mount_path": "/r"},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	policy := mustData[testStoragePolicy](t, env)
	base := "/api/v1/storages/" + uintToStr(policy.ID)

	// 1) 入队导入：立即返回 pending 任务，文件尚未写入「全部文件」
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "big.txt", "parent_id": 0,
	}, alice.AccessToken)
	expectOK(t, rec, env)
	task := mustData[testTransferTask](t, env)
	if task.Status != "pending" || task.Type != "import" || task.Name != "big.txt" ||
		task.Size != int64(len(data)) || task.PolicyName != "传输测试 WebDAV" || task.IsDir {
		t.Fatalf("入队返回任务异常: %+v", task)
	}
	rootList := listTestFiles(t, h, alice.AccessToken, "?parent_id=0")
	for _, it := range rootList.Items {
		if it.Name == "big.txt" {
			t.Fatalf("入队后不应立即写入文件: %+v", rootList.Items)
		}
	}
	taskPath := "/api/v1/transfers/" + uintToStr(task.ID)

	// 列表与角标：1 个进行中下载任务
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/transfers", nil, alice.AccessToken)
	expectOK(t, rec, env)
	list := mustData[testTransferList](t, env)
	if list.ImportActive != 1 || list.ExportActive != 0 || len(list.Items) != 1 || list.Items[0].ID != task.ID {
		t.Fatalf("传输列表异常: %+v", list)
	}

	// 2) 取消排队中的任务
	rec, env = callAPI(t, h, http.MethodPost, taskPath+"/cancel", nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, taskPath, nil, alice.AccessToken)
	expectOK(t, rec, env)
	if got := mustData[testTransferTask](t, env); got.Status != "canceled" {
		t.Fatalf("取消后状态异常: %+v", got)
	}
	// 已结束任务不能再次取消
	rec, env = callAPI(t, h, http.MethodPost, taskPath+"/cancel", nil, alice.AccessToken)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("重复取消应返回 400: status=%d env=%+v", rec.Code, env)
	}

	// 3) 重试 → 重新入队 → 后台完成，内容与配额正确
	rec, env = callAPI(t, h, http.MethodPost, taskPath+"/retry", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if got := mustData[testTransferTask](t, env); got.Status != "pending" || got.TransferredBytes != 0 {
		t.Fatalf("重试后应重置为 pending: %+v", got)
	}
	finalEnv := runMountTransfer(t, srv, h, alice.AccessToken, env)
	result := mustData[testMountTransferResult](t, finalEnv)
	if result.Name != "big.txt" || result.File.ID == 0 || result.Size != int64(len(data)) {
		t.Fatalf("重试完成结果异常: %+v", result)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(result.File.ID)+"/content", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if c := mustData[mountTestContent](t, env); c.Content != string(data) {
		t.Fatalf("传输完成后文件内容不一致: %q", c.Content)
	}
	rec, env = callAPI(t, h, http.MethodGet, taskPath, nil, alice.AccessToken)
	expectOK(t, rec, env)
	done := mustData[testTransferTask](t, env)
	if done.Status != "done" || done.TransferredBytes != int64(len(data)) || done.FinishedAt == nil {
		t.Fatalf("完成任务记录异常: %+v", done)
	}

	// 4) 跨用户隔离：bob 看不到 alice 的任务
	rec, env = callAPI(t, h, http.MethodGet, taskPath, nil, bob.AccessToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob 不应看到 alice 的传输任务: status=%d env=%+v", rec.Code, env)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/transfers", nil, bob.AccessToken)
	expectOK(t, rec, env)
	if bobList := mustData[testTransferList](t, env); len(bobList.Items) != 0 || bobList.ImportActive != 0 {
		t.Fatalf("bob 传输列表应为空: %+v", bobList)
	}

	// 5) 文件夹导入：任务记录带目录标记与文件计数
	rec, env = callAPI(t, h, http.MethodPost, base+"/import", map[string]any{
		"path": "docs", "parent_id": 0,
	}, alice.AccessToken)
	expectOK(t, rec, env)
	folderTask := mustData[testTransferTask](t, env)
	if !folderTask.IsDir || folderTask.Name != "docs" {
		t.Fatalf("文件夹入队任务异常: %+v", folderTask)
	}
	folderEnv := runMountTransfer(t, srv, h, alice.AccessToken, env)
	folderRes := mustData[testMountTransferResult](t, folderEnv)
	if !folderRes.IsDir || folderRes.ImportedCount != 2 || folderRes.FailedCount != 0 {
		t.Fatalf("文件夹导入结果异常: %+v", folderRes)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/transfers/"+uintToStr(folderTask.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	if got := mustData[testTransferTask](t, env); got.ImportedCount != 2 || got.Status != "done" {
		t.Fatalf("文件夹任务计数异常: %+v", got)
	}

	// 6) 移除已结束记录
	rec, env = callAPI(t, h, http.MethodDelete, taskPath, nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, taskPath, nil, alice.AccessToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("移除后应 404: status=%d", rec.Code)
	}

	// 7) 导出入队 → 完成 → 清理已结束
	localFile := uploadTestFile(t, h, alice.AccessToken, 0, "导出.txt", []byte("to-remote"))
	rec, env = callAPI(t, h, http.MethodPost, base+"/export", map[string]any{
		"file_id": localFile.ID, "path": "",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	exportTask := mustData[testTransferTask](t, env)
	if exportTask.Type != "export" || exportTask.Status != "pending" || exportTask.FileID != localFile.ID {
		t.Fatalf("导出入队任务异常: %+v", exportTask)
	}
	exportEnv := runMountTransfer(t, srv, h, alice.AccessToken, env)
	exportRes := mustData[testMountTransferResult](t, exportEnv)
	if exportRes.RemotePath != "导出.txt" {
		t.Fatalf("导出结果路径异常: %+v", exportRes)
	}
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/transfers", nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/transfers", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if cleared := mustData[testTransferList](t, env); len(cleared.Items) != 0 || cleared.ImportActive != 0 || cleared.ExportActive != 0 {
		t.Fatalf("清理后列表应为空: %+v", cleared)
	}

	// 8) 非法 type 过滤
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/transfers?type=bad", nil, alice.AccessToken)
	if rec.Code != http.StatusBadRequest || env.Code != 90001 {
		t.Fatalf("非法 type 应返回 400/90001: status=%d env=%+v", rec.Code, env)
	}
}
