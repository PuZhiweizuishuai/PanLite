package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ---------- 直链分享（对象存储风格）测试 ----------

func setShareDirectEnabled(t *testing.T, h http.Handler, adminToken string, enabled bool) {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"share_direct_enabled": enabled,
	}, adminToken)
	expectOK(t, rec, env)
}

func grantDirectSharePermission(t *testing.T, h http.Handler, adminToken string, userID uint64) {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/admin/roles", map[string]any{
		"name": "direct_share_user", "display_name": "直链分享用户",
		"permissions": []string{"file:read", "file:write", "share:create", "share:read", "share:direct"},
	}, adminToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/roles", userID), map[string]any{
		"roles": []string{"direct_share_user"},
	}, adminToken)
	expectOK(t, rec, env)
}

func createShareDirect(t *testing.T, h http.Handler, token string, body map[string]any) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	return callAPI(t, h, http.MethodPost, "/api/v1/shares", body, token)
}

func TestShareDirectLifecycle(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)

	// 1. 权限目录包含独立权限 share:direct；普通用户默认不具备，资料中直链开关默认关闭。
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/permissions", nil, admin.AccessToken)
	expectOK(t, rec, env)
	perms := mustData[testPermissionList](t, env)
	foundDirect := false
	for _, p := range perms.Items {
		if p.Key() == "share:direct" {
			foundDirect = true
		}
	}
	if !foundDirect {
		t.Fatalf("权限目录缺少 share:direct")
	}

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, alice.AccessToken)
	expectOK(t, rec, env)
	var me struct {
		Permissions        []string `json:"permissions"`
		ShareDirectEnabled bool     `json:"share_direct_enabled"`
	}
	if err := json.Unmarshal(env.Data, &me); err != nil {
		t.Fatalf("解析资料失败: %v", err)
	}
	for _, p := range me.Permissions {
		if p == "share:direct" {
			t.Fatalf("普通用户不应默认拥有 share:direct")
		}
	}
	if me.ShareDirectEnabled {
		t.Fatalf("直链分享总开关默认应为关闭")
	}

	// 准备测试文件：PNG 图片、HTML 文件、文件夹。
	pngData := []byte("\x89PNG\r\n\x1a\n" + "0123456789abcdefghijklmnopqrstuvwxyz")
	img := uploadTestFile(t, h, alice.AccessToken, 0, "photo.png", pngData)
	htmlData := []byte("<html><script>alert(1)</script></html>")
	htmlFile := uploadTestFile(t, h, alice.AccessToken, 0, "evil.html", htmlData)
	folder := createTestFolder(t, h, alice.AccessToken, 0, "docs")

	// 2. 普通用户（有 share:create，无 share:direct）创建直链分享 -> 403/30002。
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": img.ID, "kind": "direct"})
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 3. 管理员在后台开启直链分享开关，普通用户仍无权限。
	setShareDirectEnabled(t, h, admin.AccessToken, true)
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": img.ID, "kind": "direct"})
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 4. 授予角色（含 share:direct）后可创建。
	grantDirectSharePermission(t, h, admin.AccessToken, alice.User.ID)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if err := json.Unmarshal(env.Data, &me); err != nil {
		t.Fatalf("解析资料失败: %v", err)
	}
	if !me.ShareDirectEnabled {
		t.Fatalf("管理员开启后资料中 share_direct_enabled 应为 true")
	}

	// 文件夹 / 密码 / 下载次数限制均被拒绝。
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": folder.ID, "kind": "direct"})
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": img.ID, "kind": "direct", "password": "123456"})
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": img.ID, "kind": "direct", "max_downloads": 5})
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 5. 创建成功：kind=direct、无密码、不限制次数。
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": img.ID, "kind": "direct", "expire_days": 7})
	expectOK(t, rec, env)
	share := mustData[testShareDTO](t, env)
	if share.Kind != "direct" || share.HasPassword || share.MaxDownloads != 0 || share.AllowPreview != true || share.AllowDownload != true {
		t.Fatalf("直链分享字段异常: %+v", share)
	}

	// 6. 直链访问：内联返回原始内容、支持 Range / HEAD / ?download=1。
	directPath := "/api/v1/public/direct/" + share.Token
	res := rawRequest(t, h, http.MethodGet, directPath, nil, "", nil)
	mustRawOK(t, res)
	if !bytes.Equal(res.Body.Bytes(), pngData) {
		t.Fatalf("直链返回内容不一致: %q", res.Body.String())
	}
	if ct := res.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("图片直链 Content-Type 应为 image/png，实际 %q", ct)
	}
	if cd := res.Header().Get("Content-Disposition"); !strings.Contains(cd, "inline") {
		t.Fatalf("图片直链应为 inline，实际 %q", cd)
	}
	if xfo := res.Header().Get("X-Frame-Options"); xfo != "" {
		t.Fatalf("直链内联响应应移除 X-Frame-Options 以支持外部嵌入，实际 %q", xfo)
	}
	if res.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("直链应支持 Range，缺少 Accept-Ranges: bytes")
	}
	if res.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("直链缺少 X-Content-Type-Options: nosniff")
	}

	// Range 断点下载。
	rangeRes := rawRequest(t, h, http.MethodGet, directPath, nil, "", map[string]string{"Range": "bytes=0-3"})
	if rangeRes.Code != http.StatusPartialContent {
		t.Fatalf("Range 请求期望 206，实际 %d; body=%s", rangeRes.Code, rangeRes.Body.String())
	}
	if !bytes.Equal(rangeRes.Body.Bytes(), pngData[:4]) {
		t.Fatalf("Range 返回内容不匹配: %x", rangeRes.Body.Bytes())
	}

	// HEAD 请求仅返回头。
	headRes := rawRequest(t, h, http.MethodHead, directPath, nil, "", nil)
	if headRes.Code != http.StatusOK || headRes.Body.Len() != 0 {
		t.Fatalf("HEAD 期望 200 且无响应体，实际 %d len=%d", headRes.Code, headRes.Body.Len())
	}

	// ?download=1 强制附件下载 + CSP sandbox。
	dlRes := rawRequest(t, h, http.MethodGet, directPath+"?download=1", nil, "", nil)
	mustRawOK(t, dlRes)
	if cd := dlRes.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("?download=1 应为 attachment，实际 %q", cd)
	}
	if csp := dlRes.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("附件下载应带 CSP sandbox，实际 %q", csp)
	}

	// 7. 非安全类型（HTML）直链强制按附件下载，且带 CSP sandbox + nosniff，避免同源执行脚本。
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": htmlFile.ID, "kind": "direct"})
	expectOK(t, rec, env)
	htmlShare := mustData[testShareDTO](t, env)
	htmlRes := rawRequest(t, h, http.MethodGet, "/api/v1/public/direct/"+htmlShare.Token, nil, "", nil)
	mustRawOK(t, htmlRes)
	if cd := htmlRes.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("HTML 直链必须强制 attachment，实际 %q", cd)
	}
	if csp := htmlRes.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("HTML 直链必须带 CSP sandbox，实际 %q", csp)
	}
	if body := htmlRes.Body.String(); body != string(htmlData) {
		t.Fatalf("HTML 直链附件内容不一致: %q", body)
	}

	// 8. 公开分享 token 不能通过直链接口访问；无效 token 返回 404/50001。
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{"file_id": img.ID, "kind": "public"}, alice.AccessToken)
	expectOK(t, rec, env)
	publicShare := mustData[testShareDTO](t, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+publicShare.Token, nil, "")
	expectOK(t, rec, env)
	bad := rawRequest(t, h, http.MethodGet, "/api/v1/public/direct/"+publicShare.Token, nil, "", nil)
	if bad.Code != http.StatusNotFound || !strings.Contains(bad.Body.String(), "50001") {
		t.Fatalf("公开分享 token 走直链接口应 404/50001，实际 %d body=%s", bad.Code, bad.Body.String())
	}
	bad = rawRequest(t, h, http.MethodGet, "/api/v1/public/direct/not-exist-token", nil, "", nil)
	if bad.Code != http.StatusNotFound || !strings.Contains(bad.Body.String(), "50001") {
		t.Fatalf("无效直链 token 应 404/50001，实际 %d body=%s", bad.Code, bad.Body.String())
	}

	// 9. 访问日志记录 direct 动作，下载计数累加（GET + HEAD + Range + ?download=1 等）。
	rec, env = callAPI(t, h, http.MethodGet, fmt.Sprintf("/api/v1/shares/%d/logs", share.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	logs := mustData[testShareLogs](t, env)
	directLogs := 0
	for _, l := range logs.Items {
		if l.Action == "direct" {
			directLogs++
		}
	}
	if directLogs == 0 || directLogs != int(logs.Total) {
		t.Fatalf("直链访问日志应全部为 direct 动作，实际 total=%d direct=%d", logs.Total, directLogs)
	}

	// 10. 修改直链分享：拒绝密码 / 下载次数限制，允许调整有效期。
	rec, env = callAPI(t, h, http.MethodPut, fmt.Sprintf("/api/v1/shares/%d", share.ID), map[string]any{"password": "abc"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, fmt.Sprintf("/api/v1/shares/%d", share.ID), map[string]any{"max_downloads": 3}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, fmt.Sprintf("/api/v1/shares/%d", share.ID), map[string]any{"expire_days": 15}, alice.AccessToken)
	expectOK(t, rec, env)

	// 11. 管理员关闭直链分享开关：已创建的直链立即不可访问，且无法新建；重新开启后恢复。
	setShareDirectEnabled(t, h, admin.AccessToken, false)
	off := rawRequest(t, h, http.MethodGet, directPath, nil, "", nil)
	if off.Code != http.StatusForbidden || !strings.Contains(off.Body.String(), "50006") {
		t.Fatalf("关闭开关后直链访问应 403/50006，实际 %d body=%s", off.Code, off.Body.String())
	}
	rec, env = createShareDirect(t, h, alice.AccessToken, map[string]any{"file_id": img.ID, "kind": "direct"})
	expectErr(t, rec, env, http.StatusForbidden, 50006)
	setShareDirectEnabled(t, h, admin.AccessToken, true)
	reOn := rawRequest(t, h, http.MethodGet, directPath, nil, "", nil)
	mustRawOK(t, reOn)

	// 12. 取消分享后直链立即失效（404/50001）。
	rec, env = callAPI(t, h, http.MethodDelete, fmt.Sprintf("/api/v1/shares/%d", share.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	revoked := rawRequest(t, h, http.MethodGet, directPath, nil, "", nil)
	if revoked.Code != http.StatusNotFound || !strings.Contains(revoked.Body.String(), "50001") {
		t.Fatalf("取消分享后直链应 404/50001，实际 %d body=%s", revoked.Code, revoked.Body.String())
	}
}

func TestShareDirectAdminSettingsExposure(t *testing.T) {
	srv, h, _ := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)

	// GET /admin/settings 应包含 share_direct_enabled，默认 false。
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/settings", nil, admin.AccessToken)
	expectOK(t, rec, env)
	var settings map[string]any
	if err := json.Unmarshal(env.Data, &settings); err != nil {
		t.Fatalf("解析后台设置失败: %v", err)
	}
	v, ok := settings["share_direct_enabled"]
	if !ok {
		t.Fatalf("后台设置响应缺少 share_direct_enabled")
	}
	if v != false {
		t.Fatalf("share_direct_enabled 默认应为 false，实际 %v", v)
	}

	// 开启后回读为 true，且审计日志记录 setting.update。
	setShareDirectEnabled(t, h, admin.AccessToken, true)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/settings", nil, admin.AccessToken)
	expectOK(t, rec, env)
	if err := json.Unmarshal(env.Data, &settings); err != nil {
		t.Fatalf("解析后台设置失败: %v", err)
	}
	if settings["share_direct_enabled"] != true {
		t.Fatalf("share_direct_enabled 开启后应为 true，实际 %v", settings["share_direct_enabled"])
	}
}
