package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"panlite/internal/model"
	"panlite/internal/service"
)

func basicAuthHeader(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func webdavRequest(t *testing.T, h http.Handler, method, target, auth string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// enableWebDAVForTest 通过个人中心接口开启 WebDAV 并创建一个测试设备，返回 Basic 认证头。
func enableWebDAVForTest(t *testing.T, h http.Handler, accessToken string) string {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/users/me/webdav", map[string]any{"enabled": true}, accessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/webdav/devices", map[string]any{"name": "测试设备"}, accessToken)
	expectOK(t, rec, env)
	res := mustData[service.WebDAVCreateResult](t, env)
	if res.Username == "" || !strings.HasPrefix(res.Password, "plwd_") {
		t.Fatalf("创建设备返回不符合预期: %+v", res)
	}
	return basicAuthHeader(res.Username, res.Password)
}

func TestWebDAVAuth(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)

	// 未携带凭据 → 401 + Basic 质询
	rec := webdavRequest(t, h, "OPTIONS", "/webdav", "", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未认证 OPTIONS 状态码 = %d，期望 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic ") {
		t.Fatalf("缺少 Basic 质询头: %q", got)
	}

	// 错误密码 → 401
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", basicAuthHeader("alice", "wrong-password"), nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("错误密码状态码 = %d，期望 401", rec.Code)
	}

	// 未开启 WebDAV：账号密码与设备凭据均不可用
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", basicAuthHeader("alice", testPassword), nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未开启 WebDAV 时账号密码状态码 = %d，期望 401", rec.Code)
	}
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", "Bearer "+alice.AccessToken, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未开启 WebDAV 时 Bearer 状态码 = %d，期望 401", rec.Code)
	}

	// 开启并创建设备凭据
	auth := enableWebDAVForTest(t, h, alice.AccessToken)
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("OPTIONS 状态码 = %d，期望 200; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("DAV"), "1") || !strings.Contains(rec.Header().Get("DAV"), "2") {
		t.Fatalf("DAV 头不符合预期: %q", rec.Header().Get("DAV"))
	}
	if !strings.Contains(rec.Header().Get("Allow"), "PROPFIND") {
		t.Fatalf("Allow 头缺少 PROPFIND: %q", rec.Header().Get("Allow"))
	}

	// 账号登录密码不再可用于 WebDAV（即使用户已开启）
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", basicAuthHeader("alice", testPassword), nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("账号密码状态码 = %d，期望 401", rec.Code)
	}

	// Bearer access token 同样可用
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", "Bearer "+alice.AccessToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Bearer OPTIONS 状态码 = %d，期望 200", rec.Code)
	}

	// 认证缓存不得绕过禁用：禁用账号后下一次请求立即 401
	if err := srv.db.Model(&model.User{}).Where("username = ?", "alice").
		Update("status", model.UserStatusDisabled).Error; err != nil {
		t.Fatalf("禁用账号失败: %v", err)
	}
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("禁用账号状态码 = %d，期望 401", rec.Code)
	}
	if err := srv.db.Model(&model.User{}).Where("username = ?", "alice").
		Update("status", model.UserStatusActive).Error; err != nil {
		t.Fatalf("恢复账号失败: %v", err)
	}

	// 认证缓存不得绕过关闭开关：关闭后立即 401，重新开启后恢复可用
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/users/me/webdav", map[string]any{"enabled": false}, alice.AccessToken)
	expectOK(t, rec, env)
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("关闭 WebDAV 后状态码 = %d，期望 401", rec.Code)
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/webdav", map[string]any{"enabled": true}, alice.AccessToken)
	expectOK(t, rec, env)
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("重新开启 WebDAV 后状态码 = %d，期望 200", rec.Code)
	}
}

func TestWebDAVAuthRevokedCredentialCacheInvalidated(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	auth := enableWebDAVForTest(t, h, alice.AccessToken)
	// 预热认证缓存
	rec := webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("预热请求状态码 = %d，期望 200", rec.Code)
	}
	var cred model.WebDAVCredential
	if err := srv.db.Where("user_id = ?", alice.User.ID).First(&cred).Error; err != nil {
		t.Fatalf("查询设备凭据失败: %v", err)
	}
	rec, env := callAPI(t, h, http.MethodDelete, "/api/v1/users/me/webdav/devices/"+strconv.FormatUint(cred.ID, 10), nil, alice.AccessToken)
	expectOK(t, rec, env)
	// 命中缓存也必须立即失效
	rec = webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("吊销后状态码 = %d，期望 401", rec.Code)
	}
}

func TestWebDAVFileLifecycle(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	auth := enableWebDAVForTest(t, h, alice.AccessToken)
	token := alice.AccessToken

	// 根目录 PROPFIND
	rec := webdavRequest(t, h, "PROPFIND", "/webdav", auth, nil, map[string]string{"Depth": "1"})
	if rec.Code != 207 {
		t.Fatalf("PROPFIND 根目录状态码 = %d，期望 207; body=%s", rec.Code, rec.Body.String())
	}

	// MKCOL 创建文件夹；重复创建冲突
	rec = webdavRequest(t, h, "MKCOL", "/webdav/docs", auth, nil, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("MKCOL 状态码 = %d，期望 201; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "MKCOL", "/webdav/docs", auth, nil, nil)
	if rec.Code == http.StatusCreated {
		t.Fatalf("重复 MKCOL 不应成功: %d", rec.Code)
	}

	// PUT 新建文件
	content := []byte("hello world")
	rec = webdavRequest(t, h, "PUT", "/webdav/docs/hello.txt", auth, content, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("PUT 状态码 = %d，期望 201; body=%s", rec.Code, rec.Body.String())
	}
	sum := sha256.Sum256(content)
	wantETag := `"` + hex.EncodeToString(sum[:]) + `"`
	if got := rec.Header().Get("ETag"); got != wantETag {
		t.Fatalf("PUT 返回 ETag = %q，期望 %q", got, wantETag)
	}

	// GET / HEAD / Range
	rec = webdavRequest(t, h, "GET", "/webdav/docs/hello.txt", auth, nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("GET 状态码=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q，期望 text/plain", ct)
	}
	if got := rec.Header().Get("ETag"); got != wantETag {
		t.Fatalf("GET ETag = %q，期望 %q", got, wantETag)
	}
	rec = webdavRequest(t, h, "HEAD", "/webdav/docs/hello.txt", auth, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "11" {
		t.Fatalf("HEAD 状态码=%d len=%d CL=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
	rec = webdavRequest(t, h, "GET", "/webdav/docs/hello.txt", auth, nil, map[string]string{"Range": "bytes=0-4"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "hello" {
		t.Fatalf("Range GET 状态码=%d body=%q", rec.Code, rec.Body.String())
	}

	// PROPFIND 目录
	rec = webdavRequest(t, h, "PROPFIND", "/webdav/docs", auth, nil, map[string]string{"Depth": "1"})
	if rec.Code != 207 {
		t.Fatalf("PROPFIND 目录状态码 = %d; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "hello.txt") || !strings.Contains(body, "11") || !strings.Contains(body, "getetag") {
		t.Fatalf("PROPFIND 响应缺少预期属性: %s", body)
	}

	// 网页端 API 能看到同一个文件
	list := listTestFiles(t, h, token, "?parent_id="+strconv.FormatUint(fileIDByName(t, h, token, 0, "docs"), 10))
	if list.Total != 1 || list.Items[0].Name != "hello.txt" || list.Items[0].Size != 11 {
		t.Fatalf("API 列表与 WebDAV 不一致: %+v", list)
	}
	origID := list.Items[0].ID

	// 覆盖写：原地更新（ID 不变）、配额按差值扣减、旧对象无引用后清理
	updated := []byte("updated!")
	rec = webdavRequest(t, h, "PUT", "/webdav/docs/hello.txt", auth, updated, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("覆盖 PUT 状态码 = %d，期望 201; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", "/webdav/docs/hello.txt", auth, nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), updated) {
		t.Fatalf("覆盖后 GET 状态码=%d body=%q", rec.Code, rec.Body.String())
	}
	list = listTestFiles(t, h, token, "?parent_id="+strconv.FormatUint(fileIDByName(t, h, token, 0, "docs"), 10))
	if list.Total != 1 || list.Items[0].ID != origID || list.Items[0].Size != int64(len(updated)) {
		t.Fatalf("覆盖写后元数据异常: %+v", list.Items)
	}
	if used := quotaUsed(t, h, token); used != int64(len(updated)) {
		t.Fatalf("覆盖写后已用配额 = %d，期望 %d", used, len(updated))
	}

	// 中文文件名
	cnName := "测试文档.txt"
	cnPath := "/webdav/docs/" + url.PathEscape(cnName)
	rec = webdavRequest(t, h, "PUT", cnPath, auth, []byte("中文内容"), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("中文文件名 PUT 状态码 = %d; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", cnPath, auth, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "中文内容" {
		t.Fatalf("中文文件名 GET 状态码=%d body=%q", rec.Code, rec.Body.String())
	}

	// 非法路径段（反斜杠 / 控制字符）不按不存在处理失败
	rec = webdavRequest(t, h, "PUT", "/webdav/docs/a%00b.txt", auth, []byte("x"), nil)
	if rec.Code == http.StatusCreated {
		t.Fatalf("非法路径不应创建成功: %d", rec.Code)
	}

	// 重命名（同目录）
	rec = webdavRequest(t, h, "MOVE", "/webdav/docs/hello.txt", auth, nil, map[string]string{
		"Destination": "http://example.com/webdav/docs/moved.txt",
		"Overwrite":   "T",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("MOVE 状态码 = %d，期望 201; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", "/webdav/docs/hello.txt", auth, nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("旧路径状态码 = %d，期望 404", rec.Code)
	}
	rec = webdavRequest(t, h, "GET", "/webdav/docs/moved.txt", auth, nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), updated) {
		t.Fatalf("新路径 GET 状态码=%d body=%q", rec.Code, rec.Body.String())
	}

	// 跨目录移动
	rec = webdavRequest(t, h, "MKCOL", "/webdav/archive", auth, nil, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("MKCOL archive 状态码 = %d", rec.Code)
	}
	rec = webdavRequest(t, h, "MOVE", "/webdav/docs/moved.txt", auth, nil, map[string]string{
		"Destination": "http://example.com/webdav/archive/final.txt",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("跨目录 MOVE 状态码 = %d; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", "/webdav/archive/final.txt", auth, nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), updated) {
		t.Fatalf("跨目录 MOVE 后 GET 状态码=%d body=%q", rec.Code, rec.Body.String())
	}

	// COPY 整个目录（含中文文件）
	rec = webdavRequest(t, h, "COPY", "/webdav/docs", auth, nil, map[string]string{
		"Destination": "http://example.com/webdav/docs-copy",
		"Depth":       "infinity",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("COPY 目录状态码 = %d，期望 201; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", "/webdav/docs-copy/"+url.PathEscape(cnName), auth, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "中文内容" {
		t.Fatalf("COPY 后读取失败 状态码=%d body=%q", rec.Code, rec.Body.String())
	}

	// LOCK / UNLOCK
	lockBody := []byte(`<?xml version="1.0" encoding="utf-8" ?>
<D:lockinfo xmlns:D="DAV:">
  <D:lockscope><D:exclusive/></D:lockscope>
  <D:locktype><D:write/></D:locktype>
  <D:owner><D:href>mailto:alice@example.com</D:href></D:owner>
</D:lockinfo>`)
	rec = webdavRequest(t, h, "LOCK", "/webdav/archive/final.txt", auth, lockBody, map[string]string{"Content-Type": "application/xml"})
	if rec.Code != http.StatusOK {
		t.Fatalf("LOCK 状态码 = %d，期望 200; body=%s", rec.Code, rec.Body.String())
	}
	lockToken := rec.Header().Get("Lock-Token")
	if !strings.HasPrefix(lockToken, "<") || !strings.HasSuffix(lockToken, ">") {
		t.Fatalf("Lock-Token 头异常: %q", lockToken)
	}
	// 持锁期间无 If 头写入应被拒绝
	rec = webdavRequest(t, h, "PUT", "/webdav/archive/final.txt", auth, []byte("blocked"), nil)
	if rec.Code != 423 {
		t.Fatalf("锁定资源无令牌 PUT 状态码 = %d，期望 423", rec.Code)
	}
	rec = webdavRequest(t, h, "UNLOCK", "/webdav/archive/final.txt", auth, nil, map[string]string{"Lock-Token": lockToken})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("UNLOCK 状态码 = %d，期望 204; body=%s", rec.Code, rec.Body.String())
	}

	// DELETE 进入回收站
	rec = webdavRequest(t, h, "DELETE", "/webdav/docs-copy", auth, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE 状态码 = %d，期望 204; body=%s", rec.Code, rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", "/webdav/docs-copy/"+url.PathEscape(cnName), auth, nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("删除后 GET 状态码 = %d，期望 404", rec.Code)
	}
	// 网页端回收站可见被删除的目录
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/trash", nil, token)
	expectOK(t, rec, env)
	if !strings.Contains(string(env.Data), "docs-copy") {
		t.Fatalf("回收站缺少 WebDAV 删除的目录: %s", string(env.Data))
	}

	// DELETE 根目录必须失败
	rec = webdavRequest(t, h, "DELETE", "/webdav", auth, nil, nil)
	if rec.Code == http.StatusNoContent || rec.Code == http.StatusOK {
		t.Fatalf("删除根目录不应成功: %d", rec.Code)
	}
}

func TestWebDAVQuota(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	auth := enableWebDAVForTest(t, h, alice.AccessToken)
	token := alice.AccessToken

	// 配额 10 字节
	if err := srv.Services().Store.Quotas.UpsertQuota(context.Background(), alice.User.ID, 0, 10); err != nil {
		t.Fatalf("设置配额失败: %v", err)
	}
	rec := webdavRequest(t, h, "PUT", "/webdav/big.txt", auth, []byte("0123456789ABCDEF"), nil)
	if rec.Code == http.StatusCreated {
		t.Fatalf("超配额 PUT 不应成功")
	}
	if used := quotaUsed(t, h, token); used != 0 {
		t.Fatalf("超配额失败后已用配额 = %d，期望 0", used)
	}
	rec = webdavRequest(t, h, "GET", "/webdav/big.txt", auth, nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("超配额失败后不应留下文件元数据，GET 状态码 = %d", rec.Code)
	}

	// 配额内写入
	rec = webdavRequest(t, h, "PUT", "/webdav/ok.txt", auth, []byte("0123456789"), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("配额内 PUT 状态码 = %d; body=%s", rec.Code, rec.Body.String())
	}
	if used := quotaUsed(t, h, token); used != 10 {
		t.Fatalf("已用配额 = %d，期望 10", used)
	}
	// 覆盖为更小内容：按差值释放配额
	rec = webdavRequest(t, h, "PUT", "/webdav/ok.txt", auth, []byte("abc"), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("覆盖写小文件状态码 = %d; body=%s", rec.Code, rec.Body.String())
	}
	if used := quotaUsed(t, h, token); used != 3 {
		t.Fatalf("覆盖写后已用配额 = %d，期望 3", used)
	}
}

func TestWebDAVPrivacyHidden(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	auth := enableWebDAVForTest(t, h, alice.AccessToken)
	token := alice.AccessToken

	// 普通目录 outer / inner，把 inner 设为隐私空间
	outer := createTestFolder(t, h, token, 0, "outer")
	inner := createTestFolder(t, h, token, outer.ID, "inner")
	if _, err := srv.Services().Privacy.SetPrivacy(context.Background(), alice.User.ID, service.RequestMeta{}, inner.ID, "Privacy#123", 10); err != nil {
		t.Fatalf("设置隐私空间失败: %v", err)
	}

	// 隐私空间根不显示；其外层的普通目录仍正常可见
	rec := webdavRequest(t, h, "PROPFIND", "/webdav/outer", auth, nil, map[string]string{"Depth": "1"})
	if rec.Code != 207 {
		t.Fatalf("PROPFIND outer 状态码 = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "inner") {
		t.Fatalf("隐私空间根不应出现在 WebDAV 列表: %s", rec.Body.String())
	}
	rec = webdavRequest(t, h, "GET", "/webdav/outer/inner", auth, nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("访问隐私空间状态码 = %d，期望 404", rec.Code)
	}
	rec = webdavRequest(t, h, "PUT", "/webdav/outer/inner/x.txt", auth, []byte("x"), nil)
	if rec.Code == http.StatusCreated || rec.Code == http.StatusNoContent {
		t.Fatalf("不应能向隐私空间写入: %d", rec.Code)
	}
	rec = webdavRequest(t, h, "MKCOL", "/webdav/outer/inner/sub", auth, nil, nil)
	if rec.Code == http.StatusCreated {
		t.Fatalf("不应能在隐私空间内建目录: %d", rec.Code)
	}
	rec = webdavRequest(t, h, "DELETE", "/webdav/outer/inner", auth, nil, nil)
	if rec.Code == http.StatusNoContent {
		t.Fatalf("不应能删除隐私空间: %d", rec.Code)
	}

	// 移动包含隐私子空间的普通目录应被拒绝（避免绕过门禁）
	rec = webdavRequest(t, h, "MOVE", "/webdav/outer", auth, nil, map[string]string{
		"Destination": "http://example.com/webdav/outer2",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("移动包含隐私子空间的目录状态码 = %d，期望 403; body=%s", rec.Code, rec.Body.String())
	}
	// 原目录仍在
	if id := fileIDByName(t, h, token, 0, "outer"); id == 0 {
		t.Fatalf("被拒绝的移动不应改变原目录")
	}
}

func fileIDByName(t *testing.T, h http.Handler, token string, parentID uint64, name string) uint64 {
	t.Helper()
	list := listTestFiles(t, h, token, "?parent_id="+strconv.FormatUint(parentID, 10)+"&page_size=200")
	for _, item := range list.Items {
		if item.Name == name {
			return item.ID
		}
	}
	return 0
}
