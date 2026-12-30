package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panlite/internal/config"
)

// ---------- 隐私空间与多存储测试 ----------

type testStoragePolicy struct {
	ID           uint64         `json:"id"`
	OwnerID      uint64         `json:"owner_id"`
	Personal     bool           `json:"personal"`
	Name         string         `json:"name"`
	Driver       string         `json:"driver"`
	Config       map[string]any `json:"config"`
	RootPath     string         `json:"root_path"`
	TransferMode string         `json:"transfer_mode"`
	Status       string         `json:"status"`
	IsDefault    bool           `json:"is_default"`
	HasSecret    bool           `json:"has_secret"`
	FileCount    int64          `json:"file_count"`
	Priority     int            `json:"priority"`
	TotalBytes   int64          `json:"total_bytes"`
	FreeBytes    int64          `json:"free_bytes"`
	UsedBytes    int64          `json:"used_bytes"`
	Capacity     *struct {
		Supported  bool  `json:"supported"`
		TotalBytes int64 `json:"total_bytes"`
		FreeBytes  int64 `json:"free_bytes"`
		UsedBytes  int64 `json:"used_bytes"`
		LimitBytes int64 `json:"limit_bytes"`
	} `json:"capacity"`
}

type testSystemAllocation struct {
	QuotaBytes     int64 `json:"quota_bytes"`
	UsedBytes      int64 `json:"used_bytes"`
	AvailableBytes int64 `json:"available_bytes"`
	Unlimited      bool  `json:"unlimited"`
}

type testStorageList struct {
	Items  []testStoragePolicy  `json:"items"`
	System testSystemAllocation `json:"system"`
}

type testPrivacyFolder struct {
	FileID          uint64 `json:"file_id"`
	Name            string `json:"name"`
	Path            string `json:"path"`
	AutoLockMinutes int    `json:"auto_lock_minutes"`
	Locked          bool   `json:"locked"`
	Unlocked        bool   `json:"unlocked"`
}

type testPrivacyList struct {
	Items []testPrivacyFolder `json:"items"`
}

type testPrivacyStatus struct {
	FileID          uint64 `json:"file_id"`
	IsPrivacy       bool   `json:"is_privacy"`
	Locked          bool   `json:"locked"`
	Unlocked        bool   `json:"unlocked"`
	AutoLockMinutes int    `json:"auto_lock_minutes"`
}

type testPrivacyUnlock struct {
	UnlockToken     string `json:"unlock_token"`
	TokenType       string `json:"token_type"`
	FolderID        uint64 `json:"folder_id"`
	AutoLockMinutes int    `json:"auto_lock_minutes"`
}

func TestStoragePoliciesAdminAndPersonal(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	adminToken := admin.AccessToken

	// 管理员查看全局策略：至少存在默认本地策略
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, adminToken)
	expectOK(t, rec, env)
	globalList := mustData[testStorageList](t, env)
	if len(globalList.Items) < 1 {
		t.Fatalf("expected default global storage policy, got %+v", globalList)
	}
	defaultGlobal := globalList.Items[0]
	if defaultGlobal.Driver != "local" || !defaultGlobal.IsDefault || defaultGlobal.OwnerID != 0 {
		t.Fatalf("unexpected default global policy: %+v", defaultGlobal)
	}
	// 本地存储池应返回真实剩余可用空间与总容量
	if defaultGlobal.Capacity == nil || !defaultGlobal.Capacity.Supported || defaultGlobal.FreeBytes <= 0 || defaultGlobal.TotalBytes <= 0 {
		t.Fatalf("本地存储池应返回剩余可用空间: %+v", defaultGlobal)
	}
	// 全局本地策略连通性测试
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages/"+uintToStr(defaultGlobal.ID)+"/test", nil, adminToken)
	expectOK(t, rec, env)

	// 普通用户无权访问管理端存储接口
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 管理员创建全局 S3 策略（密钥脱敏，不返回 secret_key）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "团队 S3", "driver": "s3", "transfer_mode": "direct", "status": "active",
		"config": map[string]any{
			"endpoint": "https://s3.example.com", "region": "us-east-1", "bucket": "panlite",
			"access_key": "AK123", "secret_key": "SK-SECRET", "path_prefix": "data", "path_style": true,
		},
	}, adminToken)
	expectOK(t, rec, env)
	s3Policy := mustData[testStoragePolicy](t, env)
	if s3Policy.Driver != "s3" || !s3Policy.HasSecret || s3Policy.Config["secret_key"] != "" || s3Policy.TransferMode != "direct" {
		t.Fatalf("unexpected s3 policy dto: %+v", s3Policy)
	}

	// 管理员创建全局 OpenList 策略
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "团队 OpenList", "driver": "openlist",
		"config": map[string]any{"base_url": "https://ol.example.com", "token": "OL-TOKEN", "mount_path": "/pan"},
	}, adminToken)
	expectOK(t, rec, env)
	olPolicy := mustData[testStoragePolicy](t, env)
	if olPolicy.Driver != "openlist" || olPolicy.TransferMode != "redirect" || !olPolicy.HasSecret || olPolicy.Config["token"] != "" {
		t.Fatalf("unexpected openlist policy dto: %+v", olPolicy)
	}

	// 参数校验：S3 缺少 endpoint / bucket
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "坏 S3", "driver": "s3", "config": map[string]any{"bucket": "b"},
	}, adminToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 更新 S3：secret_key 留空表示保留旧值，bucket 变更生效
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/storages/"+uintToStr(s3Policy.ID), map[string]any{
		"name": "团队 S3 新", "config": map[string]any{"bucket": "panlite2", "secret_key": ""},
	}, adminToken)
	expectOK(t, rec, env)
	updated := mustData[testStoragePolicy](t, env)
	if updated.Name != "团队 S3 新" || !updated.HasSecret || updated.Config["bucket"] != "panlite2" || updated.Config["endpoint"] != "https://s3.example.com" {
		t.Fatalf("unexpected updated policy: %+v", updated)
	}
	// 验证数据库里旧密钥仍被保留
	rawPolicy, err := srv.Services().Store.Policies.FindByID(context.Background(), s3Policy.ID)
	if err != nil || !strings.Contains(rawPolicy.Config, "SK-SECRET") {
		t.Fatalf("secret_key not preserved after blank update: %+v err=%v", rawPolicy, err)
	}

	// 用户查看可见策略：仅本人个人存储 + 系统分配空间，不暴露管理员全局存储池
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/storages", nil, alice.AccessToken)
	expectOK(t, rec, env)
	visible := mustData[testStorageList](t, env)
	if len(visible.Items) != 0 {
		t.Fatalf("普通用户不应看到管理员配置的全局存储池，也不应看到未创建的个人存储: %+v", visible)
	}
	if !visible.System.Unlimited || visible.System.QuotaBytes != 0 {
		t.Fatalf("应返回系统分配可用空间汇总: %+v", visible.System)
	}

	// 用户不能创建 local / 不能带 is_default / 不能创建缺少配置的策略
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "本地个人", "driver": "local", "config": map[string]any{},
	}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "坏 OpenList", "driver": "openlist", "config": map[string]any{"base_url": "https://ol.example.com"},
	}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 用户创建个人 S3 存储
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "我的 S3", "driver": "s3", "is_default": true,
		"config": map[string]any{
			"endpoint": "https://my-s3.example.com", "bucket": "me", "access_key": "AKME", "secret_key": "SKME", "region": "auto",
		},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	personal := mustData[testStoragePolicy](t, env)
	if !personal.Personal || personal.OwnerID != alice.User.ID || personal.IsDefault || !personal.HasSecret || personal.Config["secret_key"] != "" {
		t.Fatalf("unexpected personal policy: %+v", personal)
	}

	// 用户创建个人 OpenList 存储（账号密码）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages", map[string]any{
		"name": "我的 OpenList", "driver": "openlist",
		"config": map[string]any{"base_url": "https://my-ol.example.com", "username": "u1", "password": "p1", "mount_path": "/mnt/pan"},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	personalOL := mustData[testStoragePolicy](t, env)
	if personalOL.Driver != "openlist" || personalOL.RootPath != "/mnt/pan" || !personalOL.HasSecret {
		t.Fatalf("unexpected personal openlist: %+v", personalOL)
	}

	// 其他用户不能修改 / 删除 / 测试 alice 的个人存储
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "bob", "password": "BobPass!234", "roles": []string{"user"},
	}, adminToken)
	expectOK(t, rec, env)
	rec, env = loginUser(t, h, "bob", "BobPass!234")
	expectOK(t, rec, env)
	bob := mustData[testAuthResult](t, env)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/storages/"+uintToStr(personal.ID), map[string]any{"name": "被篡改"}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/storages/"+uintToStr(personal.ID), nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages/"+uintToStr(personal.ID)+"/test", nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)
	// bob 也不能把 alice 的个人存储设为默认
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages/default", map[string]any{"policy_id": personal.ID}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 80001)

	// alice 将个人 S3 设为默认存储；之后不能直接删除默认个人存储
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages/default", map[string]any{"policy_id": personal.ID}, alice.AccessToken)
	expectOK(t, rec, env)
	profile := mustData[testUserProfile](t, env)
	if profile.DefaultPolicyID != personal.ID {
		t.Fatalf("default policy not updated: %+v", profile)
	}
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/storages/"+uintToStr(personal.ID), nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	// 切回全局默认策略后删除个人存储
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages/default", map[string]any{"policy_id": defaultGlobal.ID}, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/storages/"+uintToStr(personal.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/storages/"+uintToStr(personalOL.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)

	// 全局默认策略不能停用 / 不能删除；管理员可以切换默认策略
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/storages/"+uintToStr(defaultGlobal.ID), map[string]any{"status": "disabled"}, adminToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/storages/"+uintToStr(defaultGlobal.ID), nil, adminToken)
	if rec.Code == http.StatusOK {
		t.Fatalf("default global policy should not be deletable")
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages/"+uintToStr(s3Policy.ID)+"/default", nil, adminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("set s3 default failed: HTTP %d %s", rec.Code, rec.Body.String())
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, adminToken)
	expectOK(t, rec, env)
	defaultList := mustData[testStorageList](t, env)
	defaultCount := 0
	for _, it := range defaultList.Items {
		if it.IsDefault {
			defaultCount++
		}
	}
	if defaultCount != 1 {
		t.Fatalf("expected exactly one default global policy, got %d", defaultCount)
	}
	// 删除未被引用的非默认策略（s3 还是默认，删 openlist）
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/admin/storages/"+uintToStr(olPolicy.ID), nil, adminToken)
	expectOK(t, rec, env)
}

// testUserProfile 复用 /users/me 响应中需要的字段。
type testUserProfile struct {
	reducedUser
	DefaultPolicyID uint64 `json:"default_policy_id"`
}

type reducedUser struct{}

func TestPrivacySpaceGateLifecycle(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, func(cfg *config.Config) { cfg.Server.RateLimit.Enabled = false })
	token := alice.AccessToken

	// 准备目录结构：私密/子目录/secret.txt + 公开.txt
	folder := createTestFolder(t, h, token, 0, "私密")
	sub := createTestFolder(t, h, token, folder.ID, "子目录")
	secret := uploadTestFile(t, h, token, sub.ID, "secret.txt", []byte("top secret data"))
	uploadTestFile(t, h, token, 0, "公开.txt", []byte("public data"))
	// 提前标星并访问，用于验证锁定后从收藏 / 最近中隐藏
	rec, env := callAPI(t, h, http.MethodPatch, "/api/v1/files/"+uintToStr(secret.ID), map[string]any{"is_starred": true}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(secret.ID), nil, token)
	expectOK(t, rec, env)

	// 设为隐私空间前创建公开分享（指向文件夹）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{"file_id": folder.ID, "kind": "public"}, token)
	expectOK(t, rec, env)
	preShare := mustData[testShareDTO](t, env)

	// 设为隐私空间：密码过短 / 非文件夹 / 系统目录以外校验
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": folder.ID, "password": "123"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": secret.ID, "password": "1234"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	// 成功设为隐私空间
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": folder.ID, "password": "1234", "auto_lock_minutes": 10}, token)
	expectOK(t, rec, env)
	pf := mustData[testPrivacyFolder](t, env)
	if pf.FileID != folder.ID || !pf.Locked || pf.AutoLockMinutes != 10 || pf.Path != "/私密" {
		t.Fatalf("unexpected privacy folder: %+v", pf)
	}
	// 不能重复设置 / 不能嵌套设置
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": folder.ID, "password": "1234"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": sub.ID, "password": "1234"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 设为隐私空间后，原有分享被立即撤销；再次分享隐私内容被拒绝
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares?kind=public", nil, token)
	expectOK(t, rec, env)
	sl := mustData[testShareList](t, env)
	foundRevoked := false
	for _, sh := range sl.Items {
		if sh.ID == preShare.ID {
			foundRevoked = sh.Status == "revoked"
		}
	}
	if !foundRevoked {
		t.Fatalf("share should be revoked after setting privacy: %+v", sl.Items)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{"file_id": secret.ID, "kind": "public"}, token)
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 隐私列表 / 状态
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/privacy/folders", nil, token)
	expectOK(t, rec, env)
	pl := mustData[testPrivacyList](t, env)
	if len(pl.Items) != 1 || pl.Items[0].FileID != folder.ID || !pl.Items[0].Locked {
		t.Fatalf("unexpected privacy list: %+v", pl)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/privacy/status?file_id="+uintToStr(folder.ID), nil, token)
	expectOK(t, rec, env)
	st := mustData[testPrivacyStatus](t, env)
	if !st.IsPrivacy || !st.Locked || st.Unlocked {
		t.Fatalf("unexpected status: %+v", st)
	}

	// 权限：根目录列表仍显示标签为隐私且锁定的文件夹本身，但不暴露其内部内容
	rootList := listTestFiles(t, h, token, "")
	if rootList.Total != 2 {
		t.Fatalf("root list should keep privacy folder + public file, got %+v", rootList)
	}
	var shownFolder *testFileDTO
	for i := range rootList.Items {
		if rootList.Items[i].ID == folder.ID {
			shownFolder = &rootList.Items[i]
		}
	}
	if shownFolder == nil || !shownFolder.IsPrivacy || !shownFolder.PrivacyLocked {
		t.Fatalf("privacy folder should be visible with lock flag: %+v", rootList.Items)
	}

	// 未解锁：列出隐私空间 / 读取详情 / 下载 / 修改 / 删除 / 创建子目录 均返回 70001
	lockedCases := []struct {
		method string
		path   string
		body   any
		code   int
	}{
		{http.MethodGet, "/api/v1/files?parent_id=" + uintToStr(folder.ID), nil, 70001},
		{http.MethodGet, "/api/v1/files/tree?parent_id=" + uintToStr(folder.ID), nil, 70001},
		{http.MethodGet, "/api/v1/files/" + uintToStr(secret.ID), nil, 70001},
		{http.MethodGet, "/api/v1/files/" + uintToStr(secret.ID) + "/download", nil, 70001},
		{http.MethodGet, "/api/v1/files/" + uintToStr(secret.ID) + "/content", nil, 70001},
		{http.MethodGet, "/api/v1/files/" + uintToStr(secret.ID) + "/preview-url", nil, 70001},
		{http.MethodPatch, "/api/v1/files/" + uintToStr(secret.ID), map[string]any{"remark": "x"}, 70001},
		{http.MethodDelete, "/api/v1/files", nil, 70001}, // 需要 query/body，下面单独处理
		{http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": folder.ID, "name": "新目录"}, 70001},
		{http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{folder.ID}, "target_parent_id": 0}, 70001},
	}
	for _, tc := range lockedCases[:8] {
		var r *httptest.ResponseRecorder
		var e envelope
		if tc.method == http.MethodDelete {
			r, e = callAPI(t, h, tc.method, tc.path, map[string]any{"ids": []uint64{secret.ID}}, token)
		} else {
			r, e = callAPI(t, h, tc.method, tc.path, tc.body, token)
		}
		_ = tc.code
		if r.Code != http.StatusForbidden || e.Code != 70001 {
			t.Fatalf("%s %s expected 403/70001, got HTTP %d code=%d msg=%s", tc.method, tc.path, r.Code, e.Code, e.Message)
		}
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/folder", map[string]any{"parent_id": folder.ID, "name": "新目录"}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{folder.ID}, "target_parent_id": 0}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{secret.ID}}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)

	// 搜索 / 收藏 / 最近不泄露隐私内容
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/search?keyword=secret", nil, token)
	expectOK(t, rec, env)
	sr := mustData[testFileList](t, env)
	if len(sr.Items) != 0 {
		t.Fatalf("search leaked privacy content: %+v", sr.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/starred", nil, token)
	expectOK(t, rec, env)
	star := mustData[testFileList](t, env)
	if len(star.Items) != 0 {
		t.Fatalf("starred leaked privacy content: %+v", star.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/recent", nil, token)
	expectOK(t, rec, env)
	recent := mustData[testFileList](t, env)
	for _, it := range recent.Items {
		if it.ID == secret.ID || it.ID == folder.ID {
			t.Fatalf("recent leaked privacy content: %+v", recent.Items)
		}
	}

	// 错误密码 -> 70002
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": folder.ID, "password": "wrong"}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70002)
	// 正确密码解锁
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": folder.ID, "password": "1234"}, token)
	expectOK(t, rec, env)
	unlock := mustData[testPrivacyUnlock](t, env)
	if unlock.UnlockToken == "" || unlock.TokenType != "X-Privacy-Token" || unlock.FolderID != folder.ID || unlock.AutoLockMinutes != 10 {
		t.Fatalf("unexpected unlock: %+v", unlock)
	}
	if rec.Header().Get("X-Privacy-Token") != unlock.UnlockToken {
		t.Fatalf("unlock response missing X-Privacy-Token header")
	}
	hdrs := map[string]string{"X-Privacy-Token": unlock.UnlockToken}

	// 解锁后：列出隐私目录、读取文件内容、下载、搜索、收藏、状态
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/files?parent_id="+uintToStr(folder.ID), nil, token, hdrs)
	expectOK(t, rec, env)
	inside := mustData[testFileList](t, env)
	if len(inside.Items) != 1 || inside.Items[0].ID != sub.ID {
		t.Fatalf("unexpected unlocked listing: %+v", inside)
	}
	if inside.PrivacyRootID != folder.ID {
		t.Fatalf("unlocked privacy listing should expose privacy_root_id=%d, got %d", folder.ID, inside.PrivacyRootID)
	}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/files?parent_id="+uintToStr(sub.ID), nil, token, hdrs)
	expectOK(t, rec, env)
	insideSub := mustData[testFileList](t, env)
	if len(insideSub.Items) != 1 || insideSub.Items[0].ID != secret.ID {
		t.Fatalf("unexpected unlocked sub listing: %+v", insideSub)
	}
	if insideSub.PrivacyRootID != folder.ID {
		t.Fatalf("nested folder in privacy space should inherit privacy_root_id=%d, got %d", folder.ID, insideSub.PrivacyRootID)
	}
	dl := rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(secret.ID)+"/download", nil, token, hdrs)
	mustRawOK(t, dl)
	if dl.Body.String() != "top secret data" {
		t.Fatalf("download body = %q", dl.Body.String())
	}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/files/search?keyword=secret", nil, token, hdrs)
	expectOK(t, rec, env)
	if sr2 := mustData[testFileList](t, env); len(sr2.Items) != 1 || sr2.Items[0].ID != secret.ID {
		t.Fatalf("unlocked search failed: %+v", sr2)
	}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/privacy/status?file_id="+uintToStr(folder.ID), nil, token, hdrs)
	expectOK(t, rec, env)
	st = mustData[testPrivacyStatus](t, env)
	if !st.Unlocked || st.Locked {
		t.Fatalf("unexpected unlocked status: %+v", st)
	}

	// 无令牌改密被拒；带令牌改密成功，旧令牌立即失效（70004）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/privacy/folders/"+uintToStr(folder.ID)+"/password", map[string]any{"new_password": "5678"}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPIWithHeaders(t, h, http.MethodPut, "/api/v1/privacy/folders/"+uintToStr(folder.ID)+"/password", map[string]any{"new_password": "5678"}, token, hdrs)
	expectOK(t, rec, env)
	changed := mustData[testPrivacyUnlock](t, env)
	if changed.UnlockToken == "" || changed.UnlockToken == unlock.UnlockToken {
		t.Fatalf("password change should issue new token: %+v", changed)
	}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/files?parent_id="+uintToStr(folder.ID), nil, token, hdrs)
	expectErr(t, rec, env, http.StatusForbidden, 70004)

	// 新令牌可访问；手动上锁后令牌失效
	hdrs2 := map[string]string{"X-Privacy-Token": changed.UnlockToken}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/files?parent_id="+uintToStr(folder.ID), nil, token, hdrs2)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/lock", map[string]any{"file_id": folder.ID}, token)
	expectOK(t, rec, env)
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/files?parent_id="+uintToStr(folder.ID), nil, token, hdrs2)
	expectErr(t, rec, env, http.StatusForbidden, 70004)

	// 解除隐私需解锁；解锁后解除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/privacy/folders/"+uintToStr(folder.ID), nil, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": folder.ID, "password": "5678"}, token)
	expectOK(t, rec, env)
	unlock3 := mustData[testPrivacyUnlock](t, env)
	hdrs3 := map[string]string{"X-Privacy-Token": unlock3.UnlockToken}
	rec, env = callAPIWithHeaders(t, h, http.MethodDelete, "/api/v1/privacy/folders/"+uintToStr(folder.ID), nil, token, hdrs3)
	expectOK(t, rec, env)
	// 解除后无需令牌即可访问
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files?parent_id="+uintToStr(folder.ID), nil, token)
	expectOK(t, rec, env)

	// 再次设置隐私 + 管理员重置密码
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": folder.ID, "password": "abcd"}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders/"+uintToStr(folder.ID)+"/reset", map[string]any{"new_password": "resetpw"}, token)
	expectErr(t, rec, env, http.StatusForbidden, 30002)
	admin := adminLogin(t, srv, h)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders/"+uintToStr(folder.ID)+"/reset", map[string]any{"new_password": "resetpw"}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": folder.ID, "password": "abcd"}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70002)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": folder.ID, "password": "resetpw"}, token)
	expectOK(t, rec, env)
	finalUnlock := mustData[testPrivacyUnlock](t, env)
	hdrs4 := map[string]string{"X-Privacy-Token": finalUnlock.UnlockToken}

	// 跨用户隔离：bob 看不到 alice 的隐私列表 / 无法解锁 / 看不到文件
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"username": "carol", "password": "CarolPass!234", "roles": []string{"user"},
	}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, env = loginUser(t, h, "carol", "CarolPass!234")
	expectOK(t, rec, env)
	carol := mustData[testAuthResult](t, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/privacy/folders", nil, carol.AccessToken)
	expectOK(t, rec, env)
	if cl := mustData[testPrivacyList](t, env); len(cl.Items) != 0 {
		t.Fatalf("other user should not see privacy list: %+v", cl)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": folder.ID, "password": "resetpw"}, carol.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(secret.ID), nil, carol.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 回收站：未解锁时删除被拒；解锁后删除成功，回收站列表未解锁不显示
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{secret.ID}}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPIWithHeaders(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{secret.ID}}, token, hdrs4)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/trash", nil, token)
	expectOK(t, rec, env)
	if tr := mustData[testFileList](t, env); len(tr.Items) != 0 {
		t.Fatalf("trash should hide locked privacy items: %+v", tr.Items)
	}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/trash", nil, token, hdrs4)
	expectOK(t, rec, env)
	trashUnlocked := mustData[testFileList](t, env)
	if len(trashUnlocked.Items) != 1 || trashUnlocked.Items[0].ID != secret.ID {
		t.Fatalf("unlocked trash should show privacy item: %+v", trashUnlocked)
	}
	// 未解锁不能彻底删除，解锁后可彻底删除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{secret.ID}}, token)
	expectErr(t, rec, env, http.StatusForbidden, 70001)
	rec, env = callAPIWithHeaders(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{secret.ID}}, token, hdrs4)
	expectOK(t, rec, env)

	// 连续失败冷却：独立文件夹，5 次错误后返回 70003
	cool := createTestFolder(t, h, token, 0, "冷却测试")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": cool.ID, "password": "good"}, token)
	expectOK(t, rec, env)
	for i := 1; i <= 4; i++ {
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": cool.ID, "password": "bad"}, token)
		expectErr(t, rec, env, http.StatusForbidden, 70002)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": cool.ID, "password": "bad"}, token)
	expectErr(t, rec, env, http.StatusTooManyRequests, 70003)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": cool.ID, "password": "good"}, token)
	expectErr(t, rec, env, http.StatusTooManyRequests, 70003)
}
