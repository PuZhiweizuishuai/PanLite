package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"panlite/internal/model"
)

func rawEnvelope(t *testing.T, rec *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是统一 JSON 信封: %v; body=%s", err, rec.Body.String())
	}
	return env
}

func splitChunks(data []byte, chunkSize int64) [][]byte {
	if len(data) == 0 {
		return nil
	}
	var parts [][]byte
	for start := int64(0); start < int64(len(data)); start += chunkSize {
		end := start + chunkSize
		if end > int64(len(data)) {
			end = int64(len(data))
		}
		parts = append(parts, data[start:end])
	}
	return parts
}

func initTestUpload(t *testing.T, h http.Handler, token string, parentID uint64, name string, size int, hash string, declaredSHA string) testUploadSession {
	t.Helper()
	body := map[string]any{"parent_id": parentID, "name": name, "size": size}
	if declaredSHA != "" {
		body["sha256"] = declaredSHA
	}
	_ = hash
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", body, token)
	expectOK(t, rec, env)
	return mustData[testUploadSession](t, env)
}

func putTestPart(t *testing.T, h http.Handler, token, sid string, index int, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	return rawRequest(t, h, http.MethodPut, fmt.Sprintf("/api/v1/uploads/%s/parts/%d", sid, index), data, token, nil)
}

// ---------- 分片上传 / 断点续传 / Range 下载 ----------

func TestUploadChunkedResumeAndDownload(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	data := patternData(2*1024*1024+100*1024, 3) // 2.1MB → 1MB 分片共 3 片
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	// 1. 秒传未命中
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"parent_id": 0, "name": "resume.bin", "size": len(data), "sha256": hash,
	}, token)
	expectErr(t, rec, env, http.StatusNotFound, 40004)

	// 2. 初始化
	sess := initTestUpload(t, h, token, 0, "resume.bin", len(data), hash, hash)
	if sess.ChunkSize != 1024*1024 || sess.TotalChunks != 3 || len(sess.Uploaded) != 0 || sess.Status != model.UploadStatusInit {
		t.Fatalf("init 返回异常: %+v", sess)
	}
	if sess.FileSize != int64(len(data)) || sess.FileName != "resume.bin" {
		t.Fatalf("init 元信息异常: %+v", sess)
	}
	parts := splitChunks(data, sess.ChunkSize)
	if len(parts) != 3 || len(parts[2]) != 100*1024 {
		t.Fatalf("分片规划异常: %d", len(parts))
	}

	// 3. 乱序上传第 1 片 → 查询断点状态
	recPart := putTestPart(t, h, token, sess.SessionID, 1, parts[1])
	mustRawOK(t, recPart)
	if envPart := rawEnvelope(t, recPart); envPart.Code != 0 {
		t.Fatalf("分片上传失败: %+v", envPart)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sess.SessionID, nil, token)
	expectOK(t, rec, env)
	status := mustData[testUploadSession](t, env)
	if len(status.Uploaded) != 1 || status.Uploaded[0] != 1 || status.Status != model.UploadStatusUploading {
		t.Fatalf("断点续传状态异常: %+v", status)
	}

	// 4. 模拟断网重传：分片大小不符被拒绝，且不破坏已有分片
	bad := putTestPart(t, h, token, sess.SessionID, 0, parts[0][:100])
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("错误分片大小应返回 400，实际 %d", bad.Code)
	}
	if envBad := rawEnvelope(t, bad); envBad.Code != 40002 {
		t.Fatalf("错误分片大小码 = %d, want 40002", envBad.Code)
	}
	// 分片越界
	badIdx := putTestPart(t, h, token, sess.SessionID, 9, parts[0])
	if envBad := rawEnvelope(t, badIdx); envBad.Code != 90001 {
		t.Fatalf("分片越界码 = %d, want 90001: %s", envBad.Code, badIdx.Body.String())
	}

	// 5. 重传分片 0 两次（幂等覆盖）+ 分片 2
	mustRawOK(t, putTestPart(t, h, token, sess.SessionID, 0, parts[0]))
	mustRawOK(t, putTestPart(t, h, token, sess.SessionID, 0, parts[0]))
	mustRawOK(t, putTestPart(t, h, token, sess.SessionID, 2, parts[2]))
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sess.SessionID, nil, token)
	expectOK(t, rec, env)
	status = mustData[testUploadSession](t, env)
	if len(status.Uploaded) != 3 || status.Uploaded[0] != 0 || status.Uploaded[1] != 1 || status.Uploaded[2] != 2 {
		t.Fatalf("全部分片上传后状态异常: %+v", status)
	}

	// 6. 合并完成
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, rec, env)
	file := mustData[testFileDTO](t, env)
	if file.Name != "resume.bin" || file.Size != int64(len(data)) || file.SHA256 != hash || file.Kind != "file" || file.ParentID != 0 {
		t.Fatalf("合并后文件元数据异常: %+v", file)
	}

	// 7. complete 幂等：重放返回同一文件
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, rec, env)
	again := mustData[testFileDTO](t, env)
	if again.ID != file.ID {
		t.Fatalf("complete 重放应返回同一文件: %d vs %d", again.ID, file.ID)
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("对象库应有 1 个对象")
	}
	// 临时分片目录已清理
	if _, err := os.Stat(filepath.Join(srv.cfg.Upload.TempDir, "uploads", sess.SessionID)); !os.IsNotExist(err) {
		t.Fatalf("完成上传后临时分片目录应被清理: %v", err)
	}

	// 8. 下载：完整内容逐字节还原
	recRaw := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", file.ID), nil, token, nil)
	mustRawOK(t, recRaw)
	if !bytes.Equal(recRaw.Body.Bytes(), data) {
		t.Fatalf("下载内容与原始文件不一致: got %d bytes, want %d", recRaw.Body.Len(), len(data))
	}
	if recRaw.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("Content-Type = %q", recRaw.Header().Get("Content-Type"))
	}
	if recRaw.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("缺少 nosniff 头")
	}
	cd := recRaw.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "resume.bin") {
		t.Fatalf("Content-Disposition 异常: %q", cd)
	}
	if recRaw.Header().Get("Content-Length") != fmt.Sprintf("%d", len(data)) {
		t.Fatalf("Content-Length = %q", recRaw.Header().Get("Content-Length"))
	}

	// 9. Range 下载：206 + 指定区间字节
	recRange := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", file.ID), nil, token, map[string]string{"Range": "bytes=100-199"})
	if recRange.Code != http.StatusPartialContent {
		t.Fatalf("Range 下载应返回 206，实际 %d", recRange.Code)
	}
	if !bytes.Equal(recRange.Body.Bytes(), data[100:200]) {
		t.Fatalf("Range 内容不一致")
	}
	if got := recRange.Header().Get("Content-Range"); got != fmt.Sprintf("bytes 100-199/%d", len(data)) {
		t.Fatalf("Content-Range = %q", got)
	}
	// 非法 Range → 416
	recBadRange := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", file.ID), nil, token, map[string]string{"Range": fmt.Sprintf("bytes=%d-", len(data)+10)})
	if recBadRange.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("非法 Range 应返回 416，实际 %d", recBadRange.Code)
	}

	// 10. download-url
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download-url", file.ID), nil, token)
	expectOK(t, rec, env)
	du := mustData[struct {
		URL      string `json:"url"`
		Mode     string `json:"mode"`
		FileName string `json:"file_name"`
		Size     int64  `json:"size"`
	}](t, env)
	if du.Mode != "proxy" || du.URL != fmt.Sprintf("/api/v1/files/%d/download", file.ID) || du.FileName != "resume.bin" || du.Size != int64(len(data)) {
		t.Fatalf("download-url 异常: %+v", du)
	}
}

func TestUploadChineseNameZeroByteAndMime(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	// 中文文件名：Content-Disposition 同时给出 ASCII 回退与 RFC 5987 UTF-8 编码
	f := uploadTestFile(t, h, token, 0, "中文 报告.txt", []byte("内容"))
	if f.MimeType != "text/plain" || f.Extension != "txt" {
		t.Fatalf("中文文件元数据异常: %+v", f)
	}
	rec := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", f.ID), nil, token, nil)
	mustRawOK(t, rec)
	if rec.Body.String() != "内容" {
		t.Fatalf("中文文件下载内容异常: %q", rec.Body.String())
	}
	cd := rec.Header().Get("Content-Disposition")
	want := "filename*=UTF-8''" + "%E4%B8%AD%E6%96%87%20%E6%8A%A5%E5%91%8A.txt"
	if !strings.Contains(cd, want) {
		t.Fatalf("UTF-8 文件名编码缺失: %q", cd)
	}
	if !strings.Contains(cd, `filename="__ __.txt"`) {
		t.Fatalf("ASCII 回退文件名异常: %q", cd)
	}

	// 0 字节文件：total_chunks=0，直接 complete，sha256 为空串哈希
	emptySum := sha256.Sum256(nil)
	emptyHash := hex.EncodeToString(emptySum[:])
	sess := initTestUpload(t, h, token, 0, "empty.txt", 0, emptyHash, emptyHash)
	if sess.TotalChunks != 0 || len(sess.Uploaded) != 0 {
		t.Fatalf("空文件分片规划异常: %+v", sess)
	}
	recAPI, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, recAPI, env)
	emptyFile := mustData[testFileDTO](t, env)
	if emptyFile.Size != 0 || emptyFile.SHA256 != emptyHash {
		t.Fatalf("空文件元数据异常: %+v", emptyFile)
	}
	// 空文件再次秒传命中
	recAPI, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "empty2.txt", "size": 0, "sha256": emptyHash,
	}, token)
	expectOK(t, recAPI, env)
	inst := mustData[testInstantResult](t, env)
	if !inst.Instant || inst.File.ID == emptyFile.ID {
		t.Fatalf("空文件秒传异常: %+v", inst)
	}
	recEmpty := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", emptyFile.ID), nil, token, nil)
	mustRawOK(t, recEmpty)
	if recEmpty.Body.Len() != 0 {
		t.Fatalf("空文件下载应返回 0 字节")
	}

	// 文件夹不支持直接下载
	folder := createTestFolder(t, h, token, 0, "dir")
	recAPI, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", folder.ID), nil, token)
	expectErr(t, recAPI, env, http.StatusBadRequest, 30005)

	// 危险类型（html）也强制 attachment
	htmlFile := uploadTestFile(t, h, token, 0, "x.html", []byte("<script>alert(1)</script>"))
	if htmlFile.MimeType != "text/html" {
		t.Fatalf("html MIME 异常: %s", htmlFile.MimeType)
	}
	recHTML := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", htmlFile.ID), nil, token, nil)
	mustRawOK(t, recHTML)
	if recHTML.Header().Get("Content-Disposition") == "" || !strings.HasPrefix(recHTML.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("html 下载必须为 attachment")
	}
	if recHTML.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("下载应带 CSP sandbox 头")
	}
}

// ---------- 上传校验 / 会话过期 / 取消 / 隔离 ----------

func TestUploadValidationFailuresAndSessionLifecycle(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	// 秒传参数校验
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{"name": "a.txt", "size": 1, "sha256": strings.Repeat("a", 64)}, token)
	expectErr(t, rec, env, http.StatusNotFound, 40004)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{"name": "a.txt", "size": 1, "sha256": "not-a-hash"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{"name": "a.txt", "size": -1, "sha256": strings.Repeat("a", 64)}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 超出单文件上限（默认策略 10GB）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "huge.bin", "size": int64(11) << 30}, token)
	expectErr(t, rec, env, http.StatusRequestEntityTooLarge, 40003)
	// 非法文件名 / 父目录不存在 / 父目录是文件
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "a/b", "size": 1}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"parent_id": 99999, "name": "a.txt", "size": 1}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 大小写 SHA-256 被规范化
	payload := []byte("0123456789")
	sum := sha256.Sum256(payload)
	upperHash := strings.ToUpper(hex.EncodeToString(sum[:]))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "num.txt", "size": len(payload), "sha256": upperHash}, token)
	expectOK(t, rec, env)
	sess := mustData[testUploadSession](t, env)
	if sess.TotalChunks != 1 {
		t.Fatalf("10 字节文件应为 1 个分片: %+v", sess)
	}

	// 分片上传后取消会话：记录与临时目录清理
	mustRawOK(t, putTestPart(t, h, token, sess.SessionID, 0, payload))
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/uploads/"+sess.SessionID, nil, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sess.SessionID, nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 40001)
	if _, err := os.Stat(filepath.Join(srv.cfg.Upload.TempDir, "uploads", sess.SessionID)); !os.IsNotExist(err) {
		t.Fatalf("取消后临时目录应被清理: %v", err)
	}

	// 哈希校验失败：complete 返回 40002，会话置为 failed，临时分片清理，不能继续上传/合并
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "bad.txt", "size": len(payload), "sha256": strings.Repeat("0", 64)}, token)
	expectOK(t, rec, env)
	sessBad := mustData[testUploadSession](t, env)
	mustRawOK(t, putTestPart(t, h, token, sessBad.SessionID, 0, payload))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sessBad.SessionID+"/complete", map[string]any{}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 40002)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sessBad.SessionID, nil, token)
	expectOK(t, rec, env)
	failed := mustData[testUploadSession](t, env)
	if failed.Status != model.UploadStatusFailed {
		t.Fatalf("校验失败后会话状态 = %s, want failed", failed.Status)
	}
	if _, err := os.Stat(filepath.Join(srv.cfg.Upload.TempDir, "uploads", sessBad.SessionID)); !os.IsNotExist(err) {
		t.Fatalf("校验失败后临时分片目录应清理: %v", err)
	}
	badPut := putTestPart(t, h, token, sessBad.SessionID, 0, payload)
	if envPut := rawEnvelope(t, badPut); envPut.Code != 40001 {
		t.Fatalf("失败会话继续上传应返回 40001, got %d", envPut.Code)
	}
	// 缺失分片直接合并 → 40002
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "missing.bin", "size": 1024*1024 + 10}, token)
	expectOK(t, rec, env)
	sessMissing := mustData[testUploadSession](t, env)
	if sessMissing.TotalChunks != 2 {
		t.Fatalf("total_chunks = %d, want 2", sessMissing.TotalChunks)
	}
	mustRawOK(t, putTestPart(t, h, token, sessMissing.SessionID, 0, patternData(1024*1024, 9)))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sessMissing.SessionID+"/complete", map[string]any{}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 40002)
	if !strings.Contains(env.Message, "缺少分片 1") {
		t.Fatalf("缺失分片错误信息异常: %q", env.Message)
	}

	// 会话过期
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "expired.txt", "size": len(payload)}, token)
	expectOK(t, rec, env)
	sessExp := mustData[testUploadSession](t, env)
	if err := srv.db.Exec("UPDATE upload_sessions SET expires_at = ? WHERE id = ?", time.Now().Add(-time.Hour), sessExp.SessionID).Error; err != nil {
		t.Fatalf("回填过期时间失败: %v", err)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sessExp.SessionID, nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 40001)
	expPut := putTestPart(t, h, token, sessExp.SessionID, 0, payload)
	if envPut := rawEnvelope(t, expPut); envPut.Code != 40001 {
		t.Fatalf("过期会话上传应返回 40001, got %d", envPut.Code)
	}

	// 跨用户隔离：bob 无法查询 / 上传 / 合并 / 取消 alice 的会话
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "secret.txt", "size": len(payload)}, token)
	expectOK(t, rec, env)
	sessSec := mustData[testUploadSession](t, env)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sessSec.SessionID, nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 40001)
	if envPut := rawEnvelope(t, putTestPart(t, h, bob.AccessToken, sessSec.SessionID, 0, payload)); envPut.Code != 40001 {
		t.Fatalf("跨用户上传分片应返回 40001, got %d", envPut.Code)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sessSec.SessionID+"/complete", map[string]any{}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 40001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/uploads/"+sessSec.SessionID, nil, bob.AccessToken)
	expectOK(t, rec, env) // 幂等且不影响 alice
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/uploads/"+sessSec.SessionID, nil, token)
	expectOK(t, rec, env)
}

// ---------- 秒传 / 去重 / 同名冲突策略 ----------

func TestInstantUploadDedupAndConflictPolicies(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	data := []byte("dedup-content-0123456789")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	origin := uploadTestFile(t, h, token, 0, "origin.txt", data)
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("上传后应有 1 个物理对象")
	}
	if got := quotaUsed(t, h, token); got != int64(len(data)) {
		t.Fatalf("上传后 used = %d", got)
	}

	// 秒传命中：新建元数据、复用同一物理对象、逻辑配额累加
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "copy.txt", "size": len(data), "sha256": hash,
	}, token)
	expectOK(t, rec, env)
	res := mustData[testInstantResult](t, env)
	if !res.Instant || res.File.ID == origin.ID || res.File.Name != "copy.txt" || res.File.SHA256 != hash || res.File.Size != int64(len(data)) {
		t.Fatalf("秒传结果异常: %+v", res)
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("秒传命中不应新增物理对象")
	}
	if got := quotaUsed(t, h, token); got != int64(len(data)*2) {
		t.Fatalf("秒传后 used = %d, want %d", got, len(data)*2)
	}

	// 同名默认 rename → origin(1).txt
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "origin.txt", "size": len(data), "sha256": hash,
	}, token)
	expectOK(t, rec, env)
	renamed := mustData[testInstantResult](t, env)
	if renamed.File.Name != "origin(1).txt" {
		t.Fatalf("同名秒传应自动重命名: %+v", renamed.File)
	}
	if got := quotaUsed(t, h, token); got != int64(len(data)*3) {
		t.Fatalf("used = %d, want %d", got, len(data)*3)
	}

	// conflict=skip：同名已存在 → 返回已有文件，不新建、不扣配额
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "origin.txt", "size": len(data), "sha256": hash, "conflict": "skip",
	}, token)
	expectOK(t, rec, env)
	skipped := mustData[testInstantResult](t, env)
	if skipped.File.ID != origin.ID || skipped.File.Name != "origin.txt" {
		t.Fatalf("skip 应返回已存在文件: %+v", skipped)
	}
	if got := quotaUsed(t, h, token); got != int64(len(data)*3) {
		t.Fatalf("skip 不应改变配额: %d", got)
	}

	// conflict=overwrite：同名旧文件进回收站，新文件接管名称
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "origin.txt", "size": len(data), "sha256": hash, "conflict": "overwrite",
	}, token)
	expectOK(t, rec, env)
	overwritten := mustData[testInstantResult](t, env)
	if overwritten.File.Name != "origin.txt" || overwritten.File.ID == origin.ID {
		t.Fatalf("overwrite 结果异常: %+v", overwritten)
	}
	// 旧文件已进入回收站
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/trash", nil, token)
	expectOK(t, rec, env)
	tr := mustData[struct {
		Items []testFileDTO `json:"items"`
		Total int64         `json:"total"`
	}](t, env)
	if tr.Total != 1 || tr.Items[0].ID != origin.ID {
		t.Fatalf("overwrite 后旧文件应进入回收站: %+v", tr)
	}
	if got := quotaUsed(t, h, token); got != int64(len(data)*4) {
		t.Fatalf("overwrite 后 used = %d, want %d（回收站仍计入配额）", got, len(data)*4)
	}
	// 非法 conflict
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "z.txt", "size": len(data), "sha256": hash, "conflict": "weird",
	}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 大小不匹配 → 未命中
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "wrongsize.txt", "size": len(data) + 1, "sha256": hash,
	}, token)
	expectErr(t, rec, env, http.StatusNotFound, 40004)

	// 完整分片上传同一内容（不经过秒传）：complete 复用已存在的物理对象
	fullData := []byte("full-path-dedup-content-abcdef")
	fullSum := sha256.Sum256(fullData)
	fullHash := hex.EncodeToString(fullSum[:])
	sess := initTestUpload(t, h, token, 0, "full.txt", len(fullData), fullHash, fullHash)
	mustRawOK(t, putTestPart(t, h, token, sess.SessionID, 0, fullData))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, rec, env)
	fullFile := mustData[testFileDTO](t, env)
	if fullFile.SHA256 != fullHash || fullFile.Size != int64(len(fullData)) {
		t.Fatalf("完整上传文件异常: %+v", fullFile)
	}
	if countStoredObjects(t, srv) != 2 { // origin 内容 + full 内容
		t.Fatalf("同内容重复上传不应新增物理对象, objects=%d", countStoredObjects(t, srv))
	}
	// 相同内容的另一个文件：走分片路径再次上传 → 对象数仍为 2
	sess2 := initTestUpload(t, h, token, 0, "full-again.txt", len(fullData), fullHash, fullHash)
	mustRawOK(t, putTestPart(t, h, token, sess2.SessionID, 0, fullData))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess2.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, rec, env)
	if countStoredObjects(t, srv) != 2 {
		t.Fatalf("去重失效：objects=%d", countStoredObjects(t, srv))
	}
	// 同名 complete 默认 rename
	sess3 := initTestUpload(t, h, token, 0, "full.txt", len(fullData), fullHash, fullHash)
	mustRawOK(t, putTestPart(t, h, token, sess3.SessionID, 0, fullData))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess3.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, rec, env)
	conflictFile := mustData[testFileDTO](t, env)
	if conflictFile.Name != "full(1).txt" {
		t.Fatalf("complete 同名冲突应自动重命名: %+v", conflictFile)
	}
	// complete 同名 skip：不新建、不扣配额
	usedBeforeSkip := quotaUsed(t, h, token)
	sess4 := initTestUpload(t, h, token, 0, "full.txt", len(fullData), fullHash, fullHash)
	mustRawOK(t, putTestPart(t, h, token, sess4.SessionID, 0, fullData))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess4.SessionID+"/complete", map[string]any{"conflict": "skip"}, token)
	expectOK(t, rec, env)
	skipFile := mustData[testFileDTO](t, env)
	if skipFile.ID != fullFile.ID {
		t.Fatalf("complete skip 应返回已存在文件: %+v", skipFile)
	}
	if got := quotaUsed(t, h, token); got != usedBeforeSkip {
		t.Fatalf("complete skip 不应改变配额: %d vs %d", got, usedBeforeSkip)
	}
}

// ---------- 配额校验 ----------

func TestQuotaEnforcementAcrossOperations(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	admin := adminLogin(t, srv, h)

	policyID := alice.User.DefaultPolicyID
	if policyID == 0 {
		policyID = srv.Services().Bootstrap.DefaultPolicyID
	}
	rec, env := callAPI(t, h, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/quota", alice.User.ID), map[string]any{
		"policy_id": policyID, "quota_bytes": 1000,
	}, admin.AccessToken)
	expectOK(t, rec, env)

	// 上传 600 字节 → 成功
	data600 := patternData(600, 11)
	f600 := uploadTestFile(t, h, token, 0, "a.bin", data600)
	if got := quotaUsed(t, h, token); got != 600 {
		t.Fatalf("used = %d, want 600", got)
	}
	// 复制（+600）超限 → 20003，且已用配额不变
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/copy", map[string]any{"ids": []uint64{f600.ID}, "target_parent_id": 0}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 20003)
	if got := quotaUsed(t, h, token); got != 600 {
		t.Fatalf("复制失败后 used 应回滚为 600, got %d", got)
	}
	// 初始化 500 字节 → 预检查超限
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "big.bin", "size": 500}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 20003)
	// 上传 300 字节 → 成功（900/1000）
	data300 := patternData(300, 12)
	sum300 := sha256.Sum256(data300)
	hash300 := hex.EncodeToString(sum300[:])
	uploadTestFile(t, h, token, 0, "b.bin", data300)
	if got := quotaUsed(t, h, token); got != 900 {
		t.Fatalf("used = %d, want 900", got)
	}
	// 秒传 300 字节同内容 → 预检查超限（900+300 > 1000）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "b-copy.bin", "size": 300, "sha256": hash300,
	}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 20003)
	// 彻底删除 600 字节文件释放配额：used 900 → 300
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{f600.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{f600.ID}}, token)
	expectOK(t, rec, env)
	if got := quotaUsed(t, h, token); got != 300 {
		t.Fatalf("释放后 used = %d, want 300", got)
	}
	// f300 的物理对象仍被引用 → 秒传成功（300+300 = 600）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "b-copy.bin", "size": 300, "sha256": hash300,
	}, token)
	expectOK(t, rec, env)
	if got := quotaUsed(t, h, token); got != 600 {
		t.Fatalf("秒传后 used = %d, want 600", got)
	}
	// 再上传 500 字节 → 预检查超限；上传 400 字节 → 恰好用满 1000
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "c.bin", "size": 500}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 20003)
	uploadTestFile(t, h, token, 0, "d.bin", patternData(400, 13))
	if got := quotaUsed(t, h, token); got != 1000 {
		t.Fatalf("used = %d, want 1000", got)
	}
	// 配额已满：同名 overwrite 秒传在预检查阶段即被拒绝（不产生任何副作用）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"name": "b-copy.bin", "size": 300, "sha256": hash300, "conflict": "overwrite",
	}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 20003)
	if got := quotaUsed(t, h, token); got != 1000 {
		t.Fatalf("拒绝后 used 应保持 1000, got %d", got)
	}
}

// ---------- ZIP 流式打包 / 异步打包 ----------

func TestZipStreamingAndAsyncTask(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	a := uploadTestFile(t, h, token, 0, "a.txt", []byte("hello a"))
	sub := createTestFolder(t, h, token, 0, "sub")
	b := uploadTestFile(t, h, token, sub.ID, "b.txt", []byte("hello b"))
	deep := createTestFolder(t, h, token, sub.ID, "deep")
	c := uploadTestFile(t, h, token, deep.ID, "c.md", []byte("hello c"))
	_ = b
	_ = c

	// 同步流式 ZIP
	rec := rawRequest(t, h, http.MethodPost, "/api/v1/files/zip", []byte(fmt.Sprintf(`{"ids":[%d,%d]}`, a.ID, sub.ID)), token, map[string]string{"Content-Type": "application/json"})
	mustRawOK(t, rec)
	if rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, ".zip") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	zipBytes := rec.Body.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("返回内容不是合法 ZIP: %v", err)
	}
	files := map[string]string{}
	dirs := map[string]bool{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			dirs[f.Name] = true
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("打开 ZIP 条目 %s: %v", f.Name, err)
		}
		content, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("读取 ZIP 条目 %s: %v", f.Name, err)
		}
		files[f.Name] = string(content)
	}
	wantFiles := map[string]string{
		"a.txt":         "hello a",
		"sub/b.txt":     "hello b",
		"sub/deep/c.md": "hello c",
	}
	if len(files) != len(wantFiles) {
		t.Fatalf("ZIP 文件条目 = %v", files)
	}
	for name, want := range wantFiles {
		if files[name] != want {
			t.Fatalf("ZIP 条目 %s 内容 = %q, want %q", name, files[name], want)
		}
	}
	if !dirs["sub/"] || !dirs["sub/deep/"] {
		t.Fatalf("ZIP 缺少目录条目: %v", dirs)
	}

	// 空选择 / 他人文件
	recAPI, env := callAPI(t, h, http.MethodPost, "/api/v1/files/zip", map[string]any{"ids": []uint64{}}, token)
	expectErr(t, recAPI, env, http.StatusBadRequest, 90001)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	recAPI, env = callAPI(t, h, http.MethodPost, "/api/v1/files/zip", map[string]any{"ids": []uint64{a.ID}}, bob.AccessToken)
	expectErr(t, recAPI, env, http.StatusNotFound, 30001)

	// 异步打包：入队 → worker 处理 → 下载归档
	recAPI, env = callAPI(t, h, http.MethodPost, "/api/v1/files/zip", map[string]any{"ids": []uint64{a.ID, sub.ID}, "async": true}, token)
	expectOK(t, recAPI, env)
	asyncRes := mustData[struct {
		Async  bool   `json:"async"`
		TaskID uint64 `json:"task_id"`
	}](t, env)
	if !asyncRes.Async || asyncRes.TaskID == 0 {
		t.Fatalf("异步打包响应异常: %+v", asyncRes)
	}
	// 未完成前下载 → 409/90001
	recAPI, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/zip/%d", asyncRes.TaskID), nil, token)
	expectErr(t, recAPI, env, http.StatusConflict, 90001)

	processed, err := srv.Services().Tasks.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("worker 处理异步打包任务失败: processed=%v err=%v", processed, err)
	}
	recZip := rawRequest(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/zip/%d", asyncRes.TaskID), nil, token, nil)
	mustRawOK(t, recZip)
	zr2, err := zip.NewReader(bytes.NewReader(recZip.Body.Bytes()), int64(recZip.Body.Len()))
	if err != nil {
		t.Fatalf("异步打包归档不是合法 ZIP: %v", err)
	}
	if len(zr2.File) < 3 {
		t.Fatalf("异步 ZIP 条目不足: %d", len(zr2.File))
	}
	// 其他用户不能下载（404/90001）
	recAPI, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/zip/%d", asyncRes.TaskID), nil, bob.AccessToken)
	expectErr(t, recAPI, env, http.StatusNotFound, 90001)
	// 不存在的任务
	recAPI, env = callAPI(t, h, http.MethodGet, "/api/v1/files/zip/999999", nil, token)
	expectErr(t, recAPI, env, http.StatusNotFound, 90001)
}

// ---------- 后台任务：purge_trash / clean_uploads / recompute_quota / 重试 ----------

func TestWorkerTasksAndPoolLifecycle(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	ctx := context.Background()
	pool := srv.Services().Tasks

	// 1. purge_trash：只清理超过保留天数的回收站条目
	oldData := patternData(1234, 21)
	oldFile := uploadTestFile(t, h, token, 0, "old.bin", oldData)
	rec, env := callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{oldFile.ID}}, token)
	expectOK(t, rec, env)
	if err := srv.db.Exec("UPDATE files SET deleted_at = ? WHERE id = ?", time.Now().Add(-40*24*time.Hour), oldFile.ID).Error; err != nil {
		t.Fatalf("回填 deleted_at 失败: %v", err)
	}
	if _, err := pool.Enqueue(ctx, model.TaskTypePurgeTrash, map[string]any{"scheduled": true}, 0); err != nil {
		t.Fatalf("入队 purge_trash 失败: %v", err)
	}
	processed, err := pool.ProcessOne(ctx)
	if err != nil || !processed {
		t.Fatalf("执行 purge_trash 失败: %v", err)
	}
	var cnt int64
	srv.db.Unscoped().Model(&model.File{}).Where("id = ?", oldFile.ID).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("超期回收站文件应被彻底清理，仍剩 %d 条", cnt)
	}
	if countStoredObjects(t, srv) != 0 || quotaUsed(t, h, token) != 0 {
		t.Fatalf("purge_trash 后对象库 / 配额应归零")
	}
	var purgeTask model.Task
	if err := srv.db.Where("type = ?", model.TaskTypePurgeTrash).Order("id DESC").First(&purgeTask).Error; err != nil || purgeTask.Status != model.TaskStatusDone || purgeTask.Result == nil {
		t.Fatalf("purge_trash 任务记录异常: %+v err=%v", purgeTask, err)
	}

	// 2. clean_uploads：清理过期上传会话、临时分片与超期 ZIP
	payload := []byte("0123456789")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "stale.txt", "size": len(payload)}, token)
	expectOK(t, rec, env)
	stale := mustData[testUploadSession](t, env)
	mustRawOK(t, putTestPart(t, h, token, stale.SessionID, 0, payload))
	if err := srv.db.Exec("UPDATE upload_sessions SET expires_at = ? WHERE id = ?", time.Now().Add(-time.Hour), stale.SessionID).Error; err != nil {
		t.Fatalf("回填会话过期时间失败: %v", err)
	}
	zipsDir := filepath.Join(srv.cfg.Upload.TempDir, "zips")
	if err := os.MkdirAll(zipsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldZip := filepath.Join(zipsDir, "old-pack.zip")
	if err := os.WriteFile(oldZip, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-25 * time.Hour)
	_ = os.Chtimes(oldZip, oldTime, oldTime)
	freshZip := filepath.Join(zipsDir, "fresh-pack.zip")
	if err := os.WriteFile(freshZip, []byte("fresh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Enqueue(ctx, model.TaskTypeCleanUploads, map[string]any{"scheduled": true}, 0); err != nil {
		t.Fatalf("入队 clean_uploads 失败: %v", err)
	}
	processed, err = pool.ProcessOne(ctx)
	if err != nil || !processed {
		t.Fatalf("执行 clean_uploads 失败: %v", err)
	}
	var sessCount int64
	srv.db.Model(&model.UploadSession{}).Where("id = ?", stale.SessionID).Count(&sessCount)
	if sessCount != 0 {
		t.Fatalf("过期会话应被清理")
	}
	var partCount int64
	srv.db.Model(&model.UploadPart{}).Where("session_id = ?", stale.SessionID).Count(&partCount)
	if partCount != 0 {
		t.Fatalf("过期会话分片记录应被清理")
	}
	if _, err := os.Stat(filepath.Join(srv.cfg.Upload.TempDir, "uploads", stale.SessionID)); !os.IsNotExist(err) {
		t.Fatalf("过期会话临时目录应被清理")
	}
	if _, err := os.Stat(oldZip); !os.IsNotExist(err) {
		t.Fatalf("超期 ZIP 应被清理: %v", err)
	}
	if _, err := os.Stat(freshZip); err != nil {
		t.Fatalf("未超期 ZIP 不应被清理: %v", err)
	}

	// 3. recompute_quota：修正 used_bytes 漂移
	liveData := patternData(500, 22)
	liveFile := uploadTestFile(t, h, token, 0, "live.bin", liveData)
	policyID := liveFile.PolicyID
	// 全局存储池的配额统一记在系统配额键 policy_id=0 上
	var quotaPolicyID uint64 = policyID
	if p, perr := srv.Services().Store.Policies.FindByID(ctx, policyID); perr == nil && p.OwnerID == 0 {
		quotaPolicyID = 0
	}
	res := srv.db.Model(&model.UserQuota{}).Where("user_id = ? AND policy_id = ?", alice.User.ID, quotaPolicyID).Update("used_bytes", 999999)
	if res.Error != nil || res.RowsAffected != 1 {
		t.Fatalf("篡改 used_bytes 失败: %v rows=%d", res.Error, res.RowsAffected)
	}
	if _, err := pool.Enqueue(ctx, model.TaskTypeRecomputeQuota, map[string]any{}, 0); err != nil {
		t.Fatalf("入队 recompute_quota 失败: %v", err)
	}
	processed, err = pool.ProcessOne(ctx)
	if err != nil || !processed {
		t.Fatalf("执行 recompute_quota 失败: %v", err)
	}
	if got := quotaUsed(t, h, token); got != int64(len(liveData)) {
		t.Fatalf("重算后 used = %d, want %d", got, len(liveData))
	}

	// 4. 未注册类型任务 → 标记失败
	if _, err := pool.Enqueue(ctx, "no_such_type", nil, 0); err != nil {
		t.Fatalf("入队未知任务失败: %v", err)
	}
	processed, err = pool.ProcessOne(ctx)
	if err != nil || !processed {
		t.Fatalf("执行未知任务失败: %v", err)
	}
	var unknownTask model.Task
	if err := srv.db.Where("type = ?", "no_such_type").Order("id DESC").First(&unknownTask).Error; err != nil {
		t.Fatal(err)
	}
	if unknownTask.Status != model.TaskStatusFailed || !strings.Contains(unknownTask.Error, "未注册") {
		t.Fatalf("未知任务状态异常: %+v", unknownTask)
	}

	// 5. 处理器失败 → 指数退避重试，达到最大次数后 failed
	pool.Handle("test_fail", func(ctx context.Context, payload json.RawMessage) (any, error) {
		return nil, fmt.Errorf("boom")
	})
	if _, err := pool.Enqueue(ctx, "test_fail", map[string]any{"x": 1}, 0); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		processed, err = pool.ProcessOne(ctx)
		if err != nil || !processed {
			t.Fatalf("第 %d 次执行 test_fail 失败: %v", attempt, err)
		}
		var task model.Task
		if err := srv.db.Where("type = ?", "test_fail").Order("id DESC").First(&task).Error; err != nil {
			t.Fatal(err)
		}
		if task.Attempts != attempt {
			t.Fatalf("attempts = %d, want %d", task.Attempts, attempt)
		}
		if attempt < 3 {
			if task.Status != model.TaskStatusPending || task.Error != "boom" || !task.RunAfter.After(time.Now()) {
				t.Fatalf("第 %d 次失败后应 pending + 退避重试: %+v", attempt, task)
			}
			if err := srv.db.Model(&model.Task{}).Where("id = ?", task.ID).Update("run_after", time.Now().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
		} else if task.Status != model.TaskStatusFailed || task.Error != "boom" {
			t.Fatalf("达到最大次数后应 failed: %+v", task)
		}
	}

	// 6. worker pool 启停：Start 后自动消费队列
	pool.SetPeriodicTypes() // 关闭周期调度，避免测试与周期任务互相干扰
	pool.SetIntervals(20*time.Millisecond, time.Hour, time.Minute)
	pool.Handle("test_ok", func(ctx context.Context, payload json.RawMessage) (any, error) {
		return map[string]any{"echo": string(payload)}, nil
	})
	pool.Start(ctx)
	okTask, err := pool.Enqueue(ctx, "test_ok", map[string]any{"hello": "worker"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var got model.Task
		if err := srv.db.First(&got, okTask.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.Status == model.TaskStatusDone {
			if got.Result == nil || !strings.Contains(*got.Result, "worker") {
				t.Fatalf("worker 任务结果异常: %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker 未在限定时间内消费任务: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	pool.Stop()
}
