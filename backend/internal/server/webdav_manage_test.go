package server

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	errs "panlite/internal/pkg/errors"
	"panlite/internal/service"
)

func TestWebDAVManagementAPI(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)

	// 默认关闭、设备列表为空数组
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/users/me/webdav", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ov := mustData[service.WebDAVOverview](t, env)
	if ov.Enabled || ov.Username != "alice" || ov.Path != "/webdav" || ov.Devices == nil || len(ov.Devices) != 0 {
		t.Fatalf("默认 overview 不符合预期: %+v", ov)
	}

	// 未开启时不能创建设备
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/webdav/devices", map[string]any{"name": "MacBook"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)

	// 开启
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/webdav", map[string]any{"enabled": true}, alice.AccessToken)
	expectOK(t, rec, env)
	ov = mustData[service.WebDAVOverview](t, env)
	if !ov.Enabled {
		t.Fatal("开启后 enabled 应为 true")
	}
	// 缺少 enabled 参数
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/webdav", map[string]any{}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)

	// 空名称 / 超长名称
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/webdav/devices", map[string]any{"name": "   "}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/webdav/devices", map[string]any{"name": strings.Repeat("长", 65)}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)

	// 创建设备：返回一次性密码令牌，列表 / overview 不回显密码
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/webdav/devices", map[string]any{"name": "MacBook"}, alice.AccessToken)
	expectOK(t, rec, env)
	created := mustData[service.WebDAVCreateResult](t, env)
	if created.Username != "alice" || !strings.HasPrefix(created.Password, "plwd_") || created.Device.ID == 0 || created.Device.Name != "MacBook" {
		t.Fatalf("创建结果不符合预期: %+v", created)
	}
	if strings.Contains(string(env.Data), "password_hash") {
		t.Fatalf("响应不应包含密码哈希: %s", string(env.Data))
	}

	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/webdav", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ov = mustData[service.WebDAVOverview](t, env)
	if len(ov.Devices) != 1 || ov.Devices[0].Name != "MacBook" {
		t.Fatalf("设备列表不符合预期: %+v", ov.Devices)
	}
	if strings.Contains(string(env.Data), created.Password) || strings.Contains(string(env.Data), "password_hash") {
		t.Fatalf("overview 不应回显凭据: %s", string(env.Data))
	}

	// 设备凭据用于 WebDAV 后记录最近使用信息
	auth := basicAuthHeader(created.Username, created.Password)
	if rec := webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("设备凭据 OPTIONS 状态码 = %d，期望 200", rec.Code)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/webdav", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ov = mustData[service.WebDAVOverview](t, env)
	if ov.Devices[0].LastUsedAt == nil {
		t.Fatalf("使用后应记录 last_used_at: %+v", ov.Devices[0])
	}

	// 重命名
	devicePath := "/api/v1/users/me/webdav/devices/" + strconv.FormatUint(created.Device.ID, 10)
	rec, env = callAPI(t, h, http.MethodPatch, devicePath, map[string]any{"name": "书房台式机"}, alice.AccessToken)
	expectOK(t, rec, env)
	renamed := mustData[service.WebDAVDeviceDTO](t, env)
	if renamed.Name != "书房台式机" {
		t.Fatalf("重命名结果不符合预期: %+v", renamed)
	}

	// 其他用户不可见也不可操作该设备
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me/webdav", nil, bob.AccessToken)
	expectOK(t, rec, env)
	if bobOv := mustData[service.WebDAVOverview](t, env); len(bobOv.Devices) != 0 {
		t.Fatalf("bob 不应看到 alice 的设备: %+v", bobOv.Devices)
	}
	rec, env = callAPI(t, h, http.MethodPatch, devicePath, map[string]any{"name": "劫持"}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, errs.CodeWebDAVDeviceNotFound)
	rec, env = callAPI(t, h, http.MethodDelete, devicePath, nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, errs.CodeWebDAVDeviceNotFound)

	// 吊销：立即失效，重复吊销 404，重命名 404
	rec, env = callAPI(t, h, http.MethodDelete, devicePath, nil, alice.AccessToken)
	expectOK(t, rec, env)
	if rec := webdavRequest(t, h, "OPTIONS", "/webdav", auth, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("吊销后 OPTIONS 状态码 = %d，期望 401", rec.Code)
	}
	rec, env = callAPI(t, h, http.MethodDelete, devicePath, nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, errs.CodeWebDAVDeviceNotFound)
	rec, env = callAPI(t, h, http.MethodPatch, devicePath, map[string]any{"name": "x"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, errs.CodeWebDAVDeviceNotFound)
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/users/me/webdav/devices/abc", map[string]any{"name": "x"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)

	// 关闭后列表不再显示已吊销设备，且不能新建；重新开启后仍可正常管理
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/users/me/webdav", map[string]any{"enabled": false}, alice.AccessToken)
	expectOK(t, rec, env)
	ov = mustData[service.WebDAVOverview](t, env)
	if ov.Enabled || len(ov.Devices) != 0 {
		t.Fatalf("关闭后 overview 不符合预期: %+v", ov)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/users/me/webdav/devices", map[string]any{"name": "X"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, errs.CodeInvalidParams)
}
