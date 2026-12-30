package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"panlite/internal/config"
	"panlite/internal/model"
)

// ---------- 文件 / 上传测试辅助 ----------

type testFileDTO struct {
	ID              uint64       `json:"id"`
	ParentID        uint64       `json:"parent_id"`
	PolicyID        uint64       `json:"policy_id"`
	Name            string       `json:"name"`
	Kind            string       `json:"kind"`
	Size            int64        `json:"size"`
	SHA256          string       `json:"sha256"`
	MimeType        string       `json:"mime_type"`
	Extension       string       `json:"extension"`
	HasThumbnail    bool         `json:"has_thumbnail"`
	ThumbnailStatus string       `json:"thumbnail_status"`
	ThumbnailKind   string       `json:"thumbnail_kind"`
	Remark          string       `json:"remark"`
	CoverFileID     *uint64      `json:"cover_file_id"`
	IsStarred       bool         `json:"is_starred"`
	IsPrivacy       bool         `json:"is_privacy"`
	PrivacyLocked   bool         `json:"privacy_locked"`
	DeletedAt       *string      `json:"deleted_at"`
	TrashedParentID *uint64      `json:"trashed_parent_id"`
	Tags            []testTagDTO `json:"tags"`
}

type testBreadcrumb struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
}

type testFileList struct {
	Items         []testFileDTO    `json:"items"`
	Total         int64            `json:"total"`
	Page          int              `json:"page"`
	PageSize      int              `json:"page_size"`
	Breadcrumbs   []testBreadcrumb `json:"breadcrumbs"`
	Parent        *testFileDTO     `json:"parent"`
	PrivacyRootID uint64           `json:"privacy_root_id"`
}

type testFileDetail struct {
	testFileDTO
	Breadcrumbs []testBreadcrumb `json:"breadcrumbs"`
}

type testBatchResult struct {
	Items []testFileDTO `json:"items"`
}

type testUploadSession struct {
	SessionID   string `json:"session_id"`
	FileName    string `json:"file_name"`
	FileSize    int64  `json:"file_size"`
	ChunkSize   int64  `json:"chunk_size"`
	TotalChunks int    `json:"total_chunks"`
	Uploaded    []int  `json:"uploaded"`
	Status      string `json:"status"`
	ExpiresAt   string `json:"expires_at"`
}

type testInstantResult struct {
	Instant bool        `json:"instant"`
	File    testFileDTO `json:"file"`
}

type testPurgeResult struct {
	Files          int   `json:"files"`
	FreedBytes     int64 `json:"freed_bytes"`
	ObjectsRemoved int   `json:"objects_removed"`
}

func newFileTestEnv(t *testing.T, mutate func(*config.Config)) (*Server, http.Handler, testAuthResult) {
	t.Helper()
	srv, h := newAuthTestServer(t, func(cfg *config.Config) {
		cfg.Upload.ChunkSizeMB = 1
		cfg.Upload.TempDir = filepath.Join(t.TempDir(), "tmp")
		if mutate != nil {
			mutate(cfg)
		}
	})
	_, authRes := registerUser(t, h, "alice", testPassword, testInviteCode)
	return srv, h, authRes
}

// rawRequest 发送原始字节请求（分片上传 / Range 下载等非 JSON 信封接口）。
func rawRequest(t *testing.T, h http.Handler, method, path string, body []byte, token string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustRawOK(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 HTTP 200，实际 %d; body=%s", rec.Code, rec.Body.String())
	}
}

func createTestFolder(t *testing.T, h http.Handler, token string, parentID uint64, name string) testFileDTO {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": parentID, "name": name}, token)
	expectOK(t, rec, env)
	return mustData[testFileDTO](t, env)
}

func listTestFiles(t *testing.T, h http.Handler, token string, query string) testFileList {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/files"+query, nil, token)
	expectOK(t, rec, env)
	return mustData[testFileList](t, env)
}

func uploadTestFile(t *testing.T, h http.Handler, token string, parentID uint64, name string, data []byte) testFileDTO {
	t.Helper()
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"parent_id": parentID, "name": name, "size": len(data), "sha256": hash,
	}, token)
	if env.Code == 0 {
		res := mustData[testInstantResult](t, env)
		if !res.Instant {
			t.Fatalf("秒传命中应返回 instant=true")
		}
		return res.File
	}
	expectErr(t, rec, env, http.StatusNotFound, 40004)

	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{
		"parent_id": parentID, "name": name, "size": len(data), "sha256": hash,
	}, token)
	expectOK(t, rec, env)
	sess := mustData[testUploadSession](t, env)
	for i := 0; i < sess.TotalChunks; i++ {
		start := int64(i) * sess.ChunkSize
		end := start + sess.ChunkSize
		if end > int64(len(data)) {
			end = int64(len(data))
		}
		partRec := rawRequest(t, h, http.MethodPut, fmt.Sprintf("/api/v1/uploads/%s/parts/%d", sess.SessionID, i), data[start:end], token, nil)
		mustRawOK(t, partRec)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/"+sess.SessionID+"/complete", map[string]any{}, token)
	expectOK(t, rec, env)
	return mustData[testFileDTO](t, env)
}

// countStoredObjects 统计本地对象库中的物理对象文件数。
func countStoredObjects(t *testing.T, srv *Server) int {
	t.Helper()
	root := srv.cfg.Storage.LocalRoot
	count := 0
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	}); err != nil && !os.IsNotExist(err) {
		t.Fatalf("遍历对象库失败: %v", err)
	}
	return count
}

func objectFilePath(srv *Server, policyID uint64, hash, ext string) string {
	name := hash
	if ext != "" {
		name = hash + "." + ext
	}
	return filepath.Join(srv.cfg.Storage.LocalRoot, filepath.FromSlash(
		fmt.Sprintf("%d/objects/%s/%s/%s", policyID, hash[0:2], hash[2:4], name)))
}

func quotaUsed(t *testing.T, h http.Handler, token string) int64 {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/users/me/quota", nil, token)
	expectOK(t, rec, env)
	sum := mustData[testQuotaSummary](t, env)
	return sum.TotalUsedBytes
}

func patternData(n int, seed byte) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte((i*31 + int(seed)*17 + i/251) % 251)
	}
	return data
}

// ---------- 目录 / 列表 / 树 / 权限 ----------

func TestFileFolderListTreeAndCRUD(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	a := createTestFolder(t, h, token, 0, "文档")
	b := createTestFolder(t, h, token, 0, "图片")
	a1 := createTestFolder(t, h, token, a.ID, "子目录")
	if a1.ParentID != a.ID || a1.Kind != "dir" {
		t.Fatalf("子目录元数据异常: %+v", a1)
	}

	// 同名冲突
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": 0, "name": "文档"}, token)
	expectErr(t, rec, env, http.StatusConflict, 30003)
	// 非法名称
	for _, bad := range []string{"a/b", "a\\b", "..", " ", "bad\nname"} {
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": 0, "name": bad}, token)
		expectErr(t, rec, env, http.StatusBadRequest, 90001)
	}
	// 父目录是文件 / 不存在
	file := uploadTestFile(t, h, token, a.ID, "说明.txt", []byte("hello panlite"))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": file.ID, "name": "x"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30004)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": 999999, "name": "x"}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 根目录列表：目录优先 + 名称升序
	root := listTestFiles(t, h, token, "")
	if root.Total != 2 || len(root.Items) != 2 {
		t.Fatalf("根目录应有 2 个文件夹, 实际 total=%d items=%d", root.Total, len(root.Items))
	}
	if root.Items[0].Name != "图片" || root.Items[1].Name != "文档" || root.Items[0].Kind != "dir" {
		t.Fatalf("根目录排序异常: %+v", root.Items)
	}
	if root.Parent != nil || len(root.Breadcrumbs) != 0 {
		t.Fatalf("根目录不应有 parent / breadcrumbs: %+v", root)
	}

	// 分页
	page := listTestFiles(t, h, token, "?page=2&page_size=1")
	if page.Total != 2 || page.Page != 2 || page.PageSize != 1 || len(page.Items) != 1 || page.Items[0].Name != "文档" {
		t.Fatalf("分页异常: %+v", page)
	}
	// 目录内列表：包含子目录与文件，且带面包屑与当前目录
	aList := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d", a.ID))
	if aList.Total != 2 || aList.Parent == nil || aList.Parent.ID != a.ID {
		t.Fatalf("目录内列表异常: %+v", aList)
	}
	if len(aList.Breadcrumbs) != 1 || aList.Breadcrumbs[0].ID != a.ID {
		t.Fatalf("面包屑异常: %+v", aList.Breadcrumbs)
	}
	if aList.Items[0].Kind != "dir" || aList.Items[0].ID != a1.ID || aList.Items[1].ID != file.ID {
		t.Fatalf("目录内排序异常: %+v", aList.Items)
	}
	if file.MimeType != "text/plain" || file.Extension != "txt" || file.Size != int64(len("hello panlite")) || file.SHA256 == "" {
		t.Fatalf("文件元数据异常: %+v", file)
	}
	// kind 过滤 + 关键字
	filesOnly := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d&kind=file", a.ID))
	if filesOnly.Total != 1 || len(filesOnly.Items) != 1 || filesOnly.Items[0].ID != file.ID {
		t.Fatalf("kind 过滤异常: %+v", filesOnly)
	}
	kw := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d&keyword=说明", a.ID))
	if kw.Total != 1 {
		t.Fatalf("keyword 过滤异常: %+v", kw)
	}

	// 目录树懒加载：仅返回子文件夹
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/tree?parent_id=0", nil, token)
	expectOK(t, rec, env)
	tree := mustData[struct {
		Items []testFileDTO `json:"items"`
	}](t, env)
	if len(tree.Items) != 2 {
		t.Fatalf("根目录树应有 2 个文件夹: %+v", tree.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/tree?parent_id=%d", a.ID), nil, token)
	expectOK(t, rec, env)
	tree = mustData[struct {
		Items []testFileDTO `json:"items"`
	}](t, env)
	if len(tree.Items) != 1 || tree.Items[0].ID != a1.ID {
		t.Fatalf("子目录树异常: %+v", tree.Items)
	}
	_ = b

	// 详情 + 祖先面包屑
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d", a1.ID), nil, token)
	expectOK(t, rec, env)
	detail := mustData[testFileDetail](t, env)
	if len(detail.Breadcrumbs) != 1 || detail.Breadcrumbs[0].ID != a.ID || detail.Name != "子目录" {
		t.Fatalf("详情面包屑异常: %+v", detail)
	}

	// PATCH 元数据：remark / is_starred / 封面
	rec, env = callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", a.ID), map[string]any{"remark": "重要资料", "is_starred": true}, token)
	expectOK(t, rec, env)
	updated := mustData[testFileDTO](t, env)
	if updated.Remark != "重要资料" || !updated.IsStarred {
		t.Fatalf("PATCH 元数据异常: %+v", updated)
	}
	// 封面只能引用本目录图片
	cover := uploadTestFile(t, h, token, a.ID, "cover.png", testPNG)
	rec, env = callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", a.ID), map[string]any{"cover_file_id": cover.ID}, token)
	expectOK(t, rec, env)
	withCover := mustData[testFileDTO](t, env)
	if withCover.CoverFileID == nil || *withCover.CoverFileID != cover.ID {
		t.Fatalf("设置封面失败: %+v", withCover)
	}
	rec, env = callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", a.ID), map[string]any{"cover_file_id": file.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", a.ID), map[string]any{"cover_file_id": 0}, token)
	expectOK(t, rec, env)
	if cleared := mustData[testFileDTO](t, env); cleared.CoverFileID != nil {
		t.Fatalf("清除封面失败: %+v", cleared)
	}
	if cover.MimeType != "image/png" {
		t.Fatalf("PNG MIME 异常: %s", cover.MimeType)
	}

	// 跨用户隔离：bob 看不到 alice 的文件，也不能操作
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d", a.ID), nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files?parent_id=%d", a.ID), nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", file.ID), map[string]any{"name": "hack.txt"}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{file.ID}, "target_parent_id": 0}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d/download", file.ID), nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 未登录
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files", nil, "")
	expectErr(t, rec, env, http.StatusUnauthorized, 10001)
}

// ---------- 重命名 / 移动 / 复制（纯元数据） ----------

func TestFileRenameMoveCopyPureMetadata(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	f1 := createTestFolder(t, h, token, 0, "F1")
	f2 := createTestFolder(t, h, token, 0, "F2")
	content := []byte("metadata only - 重命名移动不搬物理字节")
	sum := sha256.Sum256(content)
	hash := hex.EncodeToString(sum[:])
	orig := uploadTestFile(t, h, token, f1.ID, "notes.txt", content)
	objectPath := objectFilePath(srv, orig.PolicyID, hash, "txt")
	if _, err := os.Stat(objectPath); err != nil {
		t.Fatalf("物理对象应存在: %v", err)
	}
	beforeInfo, _ := os.Stat(objectPath)
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("对象库应有 1 个对象")
	}
	used := quotaUsed(t, h, token)
	if used != int64(len(content)) {
		t.Fatalf("quota used = %d, want %d", used, len(content))
	}

	// 重命名（含中文）
	rec, env := callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", orig.ID), map[string]any{"name": "笔记-最终版.txt"}, token)
	expectOK(t, rec, env)
	renamed := mustData[testFileDTO](t, env)
	if renamed.Name != "笔记-最终版.txt" || renamed.ID != orig.ID || renamed.SHA256 != hash {
		t.Fatalf("重命名结果异常: %+v", renamed)
	}
	// 物理对象位置 / 数量未变
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("重命名不应产生新对象")
	}
	afterInfo, _ := os.Stat(objectPath)
	if afterInfo.Size() != beforeInfo.Size() || afterInfo.ModTime() != beforeInfo.ModTime() {
		t.Fatalf("重命名不应触碰物理对象")
	}

	// 重命名同名冲突（同目录已有同名文件）
	other := uploadTestFile(t, h, token, f1.ID, "other.txt", []byte("other content"))
	rec, env = callAPI(t, h, http.MethodPatch, fmt.Sprintf("/api/v1/files/%d", other.ID), map[string]any{"name": "笔记-最终版.txt"}, token)
	expectErr(t, rec, env, http.StatusConflict, 30003)

	// 移动：只改 parent_id；目标目录同名冲突自动重命名
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{renamed.ID}, "target_parent_id": f2.ID}, token)
	expectOK(t, rec, env)
	moved := mustData[testBatchResult](t, env)
	if len(moved.Items) != 1 || moved.Items[0].ParentID != f2.ID || moved.Items[0].Name != "笔记-最终版.txt" {
		t.Fatalf("移动结果异常: %+v", moved.Items)
	}
	if countStoredObjects(t, srv) != 2 {
		t.Fatalf("移动不应改变对象数量")
	}
	// f1 中现在只剩 other.txt
	f1List := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d", f1.ID))
	if f1List.Total != 1 || f1List.Items[0].ID != other.ID {
		t.Fatalf("移动后源目录列表异常: %+v", f1List.Items)
	}
	// 同名冲突移动：把 other.txt 也移到 F2（F2 中无 other.txt，再复制一次制造冲突）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{other.ID}, "target_parent_id": f2.ID}, token)
	expectOK(t, rec, env)
	otherMoved := uploadTestFile(t, h, token, f1.ID, "other.txt", []byte("another other"))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{otherMoved.ID}, "target_parent_id": f2.ID}, token)
	expectOK(t, rec, env)
	conflictMoved := mustData[testBatchResult](t, env)
	if len(conflictMoved.Items) != 1 || conflictMoved.Items[0].Name != "other(1).txt" || conflictMoved.Items[0].ParentID != f2.ID {
		t.Fatalf("移动同名冲突应自动重命名为 other(1).txt: %+v", conflictMoved.Items)
	}

	// 目标非法：移入自身 / 自身子树
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{f2.ID}, "target_parent_id": f2.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30004)
	sub := createTestFolder(t, h, token, f2.ID, "sub")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{f2.ID}, "target_parent_id": sub.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30004)
	// 目标不是文件夹
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{f1.ID}, "target_parent_id": renamed.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30004)

	// 复制文件到 F1：复用同一物理对象（对象数 +0），配额 +size
	usedBeforeCopy := quotaUsed(t, h, token)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/copy", map[string]any{"ids": []uint64{renamed.ID}, "target_parent_id": f1.ID}, token)
	expectOK(t, rec, env)
	copied := mustData[testBatchResult](t, env)
	if len(copied.Items) != 1 || copied.Items[0].ID == renamed.ID || copied.Items[0].ParentID != f1.ID {
		t.Fatalf("复制结果异常: %+v", copied.Items)
	}
	if copied.Items[0].SHA256 != hash || copied.Items[0].Size != orig.Size || copied.Items[0].MimeType != orig.MimeType {
		t.Fatalf("复制应复用内容寻址元数据: %+v", copied.Items[0])
	}
	if countStoredObjects(t, srv) != 3 { // 三个不同内容：notes / other / another other
		t.Fatalf("复制不应产生新物理对象, objects=%d", countStoredObjects(t, srv))
	}
	if got := quotaUsed(t, h, token); got != usedBeforeCopy+int64(len(content)) {
		t.Fatalf("复制后配额 = %d, want %d", got, usedBeforeCopy+int64(len(content)))
	}

	// 复制目录（递归子树）到根：名字冲突自动重命名；子树节点全部新建、复用对象
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/copy", map[string]any{"ids": []uint64{f2.ID}, "target_parent_id": 0}, token)
	expectOK(t, rec, env)
	copiedDir := mustData[testBatchResult](t, env)
	if len(copiedDir.Items) != 1 || copiedDir.Items[0].Name != "F2(1)" || copiedDir.Items[0].Kind != "dir" || copiedDir.Items[0].ID == f2.ID {
		t.Fatalf("目录复制结果异常: %+v", copiedDir.Items)
	}
	copiedSubList := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d", copiedDir.Items[0].ID))
	if copiedSubList.Total != 4 { // 笔记-最终版.txt / other.txt / other(1).txt / sub
		t.Fatalf("复制目录子项数 = %d, want 4: %+v", copiedSubList.Total, copiedSubList.Items)
	}
	if countStoredObjects(t, srv) != 3 {
		t.Fatalf("目录复制不应产生新物理对象")
	}

	// 复制到自身子树非法
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/copy", map[string]any{"ids": []uint64{f2.ID}, "target_parent_id": sub.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30004)
}

// ---------- 回收站：删除 / 恢复 / 彻底删除 / 引用计数 ----------

func TestTrashRestorePurgeAndQuota(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	dataA := patternData(4096, 1)
	dataB := patternData(3000, 2)
	a := uploadTestFile(t, h, token, 0, "a.bin", dataA)
	b := uploadTestFile(t, h, token, 0, "b.bin", dataB)
	if got := quotaUsed(t, h, token); got != int64(len(dataA)+len(dataB)) {
		t.Fatalf("初始配额 used = %d", got)
	}

	// 软删除：进入回收站，配额不变（trash.count_in_quota=true）
	rec, env := callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{a.ID}}, token)
	expectOK(t, rec, env)
	if deleted := mustData[struct {
		Deleted int `json:"deleted"`
	}](t, env); deleted.Deleted != 1 {
		t.Fatalf("删除计数异常: %+v", deleted)
	}
	root := listTestFiles(t, h, token, "")
	if root.Total != 1 || root.Items[0].ID != b.ID {
		t.Fatalf("删除后根目录异常: %+v", root.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d", a.ID), nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	if got := quotaUsed(t, h, token); got != int64(len(dataA)+len(dataB)) {
		t.Fatalf("回收站计入配额时 used 不应变化: %d", got)
	}

	// 回收站列表
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/trash", nil, token)
	expectOK(t, rec, env)
	trash := mustData[struct {
		Items []testFileDTO `json:"items"`
		Total int64         `json:"total"`
	}](t, env)
	if trash.Total != 1 || len(trash.Items) != 1 || trash.Items[0].ID != a.ID || trash.Items[0].DeletedAt == nil || trash.Items[0].TrashedParentID == nil {
		t.Fatalf("回收站列表异常: %+v", trash)
	}

	// 恢复
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/trash/restore", map[string]any{"ids": []uint64{a.ID}}, token)
	expectOK(t, rec, env)
	restored := mustData[testBatchResult](t, env)
	if len(restored.Items) != 1 || restored.Items[0].ID != a.ID || restored.Items[0].ParentID != 0 || restored.Items[0].DeletedAt != nil {
		t.Fatalf("恢复结果异常: %+v", restored.Items)
	}
	root = listTestFiles(t, h, token, "")
	if root.Total != 2 {
		t.Fatalf("恢复后根目录应有 2 项: %+v", root.Items)
	}

	// 恢复非回收站节点 / 不存在节点
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/trash/restore", map[string]any{"ids": []uint64{a.ID}}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 再次删除 b 并彻底删除：配额释放，物理对象删除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{b.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{b.ID}}, token)
	expectOK(t, rec, env)
	purged := mustData[testPurgeResult](t, env)
	if purged.Files != 1 || purged.FreedBytes != int64(len(dataB)) || purged.ObjectsRemoved != 1 {
		t.Fatalf("彻底删除结果异常: %+v", purged)
	}
	if got := quotaUsed(t, h, token); got != int64(len(dataA)) {
		t.Fatalf("彻底删除后 used = %d, want %d", got, len(dataA))
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("彻底删除后对象库应剩 1 个对象, got %d", countStoredObjects(t, srv))
	}
	// 已彻底删除的节点无法再恢复 / 再彻底删除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{b.ID}}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	// 重复删除已不在活动列表的节点
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{b.ID}}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 非本人不能恢复 / 彻底删除
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{a.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/trash/restore", map[string]any{"ids": []uint64{a.ID}}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{a.ID}}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
}

func TestTrashFolderSubtreeAndSharedObjectRefCount(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	// 相同内容的两份文件 → 同一物理对象（引用计数 2）
	shared := []byte("same bytes shared between two files")
	x := uploadTestFile(t, h, token, 0, "x.txt", shared)
	y := uploadTestFile(t, h, token, 0, "y.txt", shared)
	if x.SHA256 != y.SHA256 {
		t.Fatalf("相同内容应同哈希")
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("去重后对象库应只有 1 个对象, got %d", countStoredObjects(t, srv))
	}
	if got := quotaUsed(t, h, token); got != int64(len(shared)*2) {
		t.Fatalf("配额应按逻辑大小累计 2 倍: %d", got)
	}

	// 彻底删除 x：仍有 y 引用，物理对象保留，配额减半
	rec, env := callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{x.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{x.ID}}, token)
	expectOK(t, rec, env)
	if res := mustData[testPurgeResult](t, env); res.ObjectsRemoved != 0 || res.Files != 1 {
		t.Fatalf("仍有引用时不应删除物理对象: %+v", res)
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("物理对象应保留")
	}
	if got := quotaUsed(t, h, token); got != int64(len(shared)) {
		t.Fatalf("配额应减半: %d", got)
	}
	// 再彻底删除 y：引用归零，物理对象删除，配额归零
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{y.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{y.ID}}, token)
	expectOK(t, rec, env)
	if res := mustData[testPurgeResult](t, env); res.ObjectsRemoved != 1 {
		t.Fatalf("引用归零应删除物理对象: %+v", res)
	}
	if countStoredObjects(t, srv) != 0 {
		t.Fatalf("对象库应为空")
	}
	if got := quotaUsed(t, h, token); got != 0 {
		t.Fatalf("配额应归零: %d", got)
	}

	// 文件夹子树：删除 → 回收站仅显示顶层 → 恢复整棵子树 → 清空回收站
	folder := createTestFolder(t, h, token, 0, "项目")
	inner := createTestFolder(t, h, token, folder.ID, "src")
	f1 := uploadTestFile(t, h, token, folder.ID, "readme.md", []byte("# readme"))
	f2 := uploadTestFile(t, h, token, inner.ID, "main.go", []byte("package main"))
	usedBefore := quotaUsed(t, h, token)

	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{folder.ID}}, token)
	expectOK(t, rec, env)
	// 根目录清空、子节点均不可见
	if root := listTestFiles(t, h, token, ""); root.Total != 0 {
		t.Fatalf("删除文件夹后根目录应为空: %+v", root.Items)
	}
	for _, id := range []uint64{folder.ID, inner.ID, f1.ID, f2.ID} {
		rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/files/%d", id), nil, token)
		expectErr(t, rec, env, http.StatusNotFound, 30001)
	}
	// 回收站只显示顶层文件夹
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/trash", nil, token)
	expectOK(t, rec, env)
	tr := mustData[struct {
		Items []testFileDTO `json:"items"`
		Total int64         `json:"total"`
	}](t, env)
	if tr.Total != 1 || tr.Items[0].ID != folder.ID {
		t.Fatalf("回收站应只显示顶层被删文件夹: %+v", tr)
	}

	// 恢复文件夹 → 整棵子树恢复
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/trash/restore", map[string]any{"ids": []uint64{folder.ID}}, token)
	expectOK(t, rec, env)
	restored := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d", folder.ID))
	if restored.Total != 2 { // src + readme.md
		t.Fatalf("恢复后文件夹子项数 = %d, want 2: %+v", restored.Total, restored.Items)
	}
	innerList := listTestFiles(t, h, token, fmt.Sprintf("?parent_id=%d", inner.ID))
	if innerList.Total != 1 || innerList.Items[0].ID != f2.ID {
		t.Fatalf("恢复后嵌套子目录异常: %+v", innerList.Items)
	}
	if got := quotaUsed(t, h, token); got != usedBefore {
		t.Fatalf("恢复后配额应不变: %d vs %d", got, usedBefore)
	}

	// 再次删除并清空回收站（不带 ids）
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{folder.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", nil, token)
	expectOK(t, rec, env)
	res := mustData[testPurgeResult](t, env)
	if res.Files != 2 || res.ObjectsRemoved != 2 {
		t.Fatalf("清空回收站结果异常: %+v", res)
	}
	if countStoredObjects(t, srv) != 0 || quotaUsed(t, h, token) != 0 {
		t.Fatalf("清空回收站后对象库 / 配额应归零")
	}
	var remaining int64
	srv.db.Unscoped().Model(&model.File{}).Where("user_id = ?", alice.User.ID).Count(&remaining)
	if remaining != 0 {
		t.Fatalf("清空回收站后仍残留 %d 条 files 记录", remaining)
	}
}

func TestTrashNotCountInQuotaMode(t *testing.T) {
	_, h, alice := newFileTestEnv(t, func(cfg *config.Config) { cfg.Trash.CountInQuota = false })
	token := alice.AccessToken
	data := patternData(2048, 7)
	f := uploadTestFile(t, h, token, 0, "n.bin", data)
	if got := quotaUsed(t, h, token); got != int64(len(data)) {
		t.Fatalf("上传后 used = %d", got)
	}
	// 软删除即释放配额
	rec, env := callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{f.ID}}, token)
	expectOK(t, rec, env)
	if got := quotaUsed(t, h, token); got != 0 {
		t.Fatalf("回收站不计配额时软删除后 used = %d, want 0", got)
	}
	// 恢复重新计入配额
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/trash/restore", map[string]any{"ids": []uint64{f.ID}}, token)
	expectOK(t, rec, env)
	if got := quotaUsed(t, h, token); got != int64(len(data)) {
		t.Fatalf("恢复后 used = %d, want %d", got, len(data))
	}
	// 再次删除 + 彻底删除：不再重复扣减
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{f.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{f.ID}}, token)
	expectOK(t, rec, env)
	if got := quotaUsed(t, h, token); got != 0 {
		t.Fatalf("彻底删除后 used = %d, want 0", got)
	}
}

// TestObjectKeyKeepsExtensionAndDedupReuses 存储对象保留可读扩展名；同内容不同后缀仍复用同一物理对象。
func TestObjectKeyKeepsExtensionAndDedupReuses(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	data := []byte("object key keeps extension content")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	first := uploadTestFile(t, h, token, 0, "照片.封面.JPG", data)
	if first.Extension != "jpg" {
		t.Fatalf("扩展名元数据异常: %q", first.Extension)
	}
	extPath := objectFilePath(srv, first.PolicyID, hash, "jpg")
	if _, err := os.Stat(extPath); err != nil {
		t.Fatalf("带后缀的物理对象应存在 %s: %v", extPath, err)
	}
	if _, err := os.Stat(objectFilePath(srv, first.PolicyID, hash, "")); !os.IsNotExist(err) {
		t.Fatalf("不应再写入无后缀哈希键: %v", err)
	}

	// 同内容、不同扩展名的第二个文件 → 复用已有对象键（保留首次落盘后缀），不新增物理对象
	second := uploadTestFile(t, h, token, 0, "readme.md", data)
	if second.SHA256 != hash || second.Extension != "md" {
		t.Fatalf("第二个文件元数据异常: %+v", second)
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("同内容不同后缀应复用对象，实际对象数 = %d", countStoredObjects(t, srv))
	}
	if _, err := os.Stat(objectFilePath(srv, second.PolicyID, hash, "md")); !os.IsNotExist(err) {
		t.Fatalf("复用已有对象时不应另写 .md 副本: %v", err)
	}

	// 秒传同内容 + 第三种后缀 → 仍复用原对象键
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"parent_id": 0, "name": "副本.BIN", "size": len(data), "sha256": hash,
	}, token)
	expectOK(t, rec, env)
	inst := mustData[testInstantResult](t, env)
	if !inst.Instant || inst.File.ID == first.ID || inst.File.Extension != "bin" {
		t.Fatalf("秒传结果异常: %+v", inst)
	}
	if countStoredObjects(t, srv) != 1 {
		t.Fatalf("秒传后对象数应仍为 1，实际 = %d", countStoredObjects(t, srv))
	}

	// 无扩展名文件退化为无后缀哈希键
	data2 := []byte("content without extension")
	sum2 := sha256.Sum256(data2)
	hash2 := hex.EncodeToString(sum2[:])
	noExt := uploadTestFile(t, h, token, 0, "README", data2)
	if noExt.Extension != "" {
		t.Fatalf("无后缀文件扩展名应为空: %q", noExt.Extension)
	}
	if _, err := os.Stat(objectFilePath(srv, noExt.PolicyID, hash2, "")); err != nil {
		t.Fatalf("无后缀文件应落在无后缀哈希键: %v", err)
	}
	// 已有无后缀对象（模拟历史对象 / 无扩展名首次上传）被同内容带后缀文件复用时，保持原键不另写副本
	legacyCopy := uploadTestFile(t, h, token, 0, "legacy.txt", data2)
	if legacyCopy.SHA256 != hash2 || legacyCopy.Extension != "txt" {
		t.Fatalf("复用无后缀对象的文件元数据异常: %+v", legacyCopy)
	}
	if countStoredObjects(t, srv) != 2 {
		t.Fatalf("复用无后缀对象时对象总数应仍为 2，实际 = %d", countStoredObjects(t, srv))
	}
	if _, err := os.Stat(objectFilePath(srv, legacyCopy.PolicyID, hash2, "txt")); !os.IsNotExist(err) {
		t.Fatalf("复用历史无后缀对象时不应另写 .txt 副本: %v", err)
	}

	// 彻底删除全部引用后，带后缀对象应被清理
	ids := []uint64{first.ID, second.ID, inst.File.ID, noExt.ID, legacyCopy.ID}
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": ids}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": ids}, token)
	expectOK(t, rec, env)
	if res := mustData[testPurgeResult](t, env); res.ObjectsRemoved != 2 {
		t.Fatalf("彻底删除应移除 2 个物理对象: %+v", res)
	}
	if countStoredObjects(t, srv) != 0 {
		t.Fatalf("彻底删除后对象库应为空，实际 = %d", countStoredObjects(t, srv))
	}
}

// 防止未使用导入告警（json 在辅助函数外暂未使用）
var _ = json.Marshal

func truncateForLog(b []byte) string {
	if len(b) > 200 {
		return string(b[:200]) + "..."
	}
	return string(b)
}

var _ = truncateForLog
var _ = strings.Contains
var _ = time.Now
