package server

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// TestSystemStorageAllocationFillFirst 覆盖：
// - 管理端本地存储池展示真实剩余可用空间；
// - 系统级分配默认顺序填充：当前池满后切换到下一个启用的全局存储池；
// - 所有存储池均满时返回 80005；
// - 普通用户 /storages 仅返回个人存储与系统分配空间，不暴露管理员全局池。
func TestSystemStorageAllocationFillFirst(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	adminToken := admin.AccessToken

	// 默认全局本地池：设置容量上限 100 字节，便于模拟写满
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, adminToken)
	expectOK(t, rec, env)
	list := mustData[testStorageList](t, env)
	if len(list.Items) == 0 {
		t.Fatal("缺少默认全局存储池")
	}
	first := list.Items[0]
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/storages/"+uintToStr(first.ID), map[string]any{
		"config": map[string]any{"capacity_bytes": 100},
	}, adminToken)
	expectOK(t, rec, env)
	updatedFirst := mustData[testStoragePolicy](t, env)
	if updatedFirst.Capacity == nil || updatedFirst.Capacity.LimitBytes != 100 || updatedFirst.FreeBytes != 100 {
		t.Fatalf("容量上限生效异常: %+v", updatedFirst)
	}

	// 第二个全局本地池（优先级 1，容量上限 1000 字节）
	root2 := filepath.ToSlash(filepath.Join(t.TempDir(), "pool2"))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/admin/storages", map[string]any{
		"name": "扩展本地池", "driver": "local", "root_path": root2, "priority": 1,
		"config": map[string]any{"capacity_bytes": 1000},
	}, adminToken)
	expectOK(t, rec, env)
	second := mustData[testStoragePolicy](t, env)
	if second.Priority != 1 || second.FreeBytes <= 0 || second.Capacity == nil || !second.Capacity.Supported {
		t.Fatalf("新本地池信息异常: %+v", second)
	}

	// 第一次上传 60 字节：按顺序落入第一个池
	data60 := patternData(60, 31)
	f1 := uploadTestFile(t, h, alice.AccessToken, 0, "a.bin", data60)
	if f1.PolicyID != first.ID {
		t.Fatalf("首次上传应使用第一个池 %d，实际 %d", first.ID, f1.PolicyID)
	}
	// 第二个 60 字节：第一个池剩余 40 不足以容纳，自动切换到下一个池
	f2 := uploadTestFile(t, h, alice.AccessToken, 0, "b.bin", data60)
	if f2.PolicyID != second.ID {
		t.Fatalf("第一个池满后应切换到第二个池 %d，实际 %d", second.ID, f2.PolicyID)
	}

	// 管理端可见各池已用 / 剩余
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/admin/storages", nil, adminToken)
	expectOK(t, rec, env)
	after := mustData[testStorageList](t, env)
	byID := map[uint64]testStoragePolicy{}
	for _, it := range after.Items {
		byID[it.ID] = it
	}
	if byID[first.ID].UsedBytes != 60 || byID[first.ID].FreeBytes != 40 {
		t.Fatalf("第一池容量统计异常: %+v", byID[first.ID])
	}
	if byID[second.ID].UsedBytes != 60 || byID[second.ID].FreeBytes != 940 {
		t.Fatalf("第二池容量统计异常: %+v", byID[second.ID])
	}

	// 两个池都没有足够空间：拒绝并返回 80005
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/init", map[string]any{"name": "toobig.bin", "size": 950}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusInsufficientStorage, 80005)

	// 普通用户只能看到系统分配空间汇总，不暴露管理员存储池
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/storages", nil, alice.AccessToken)
	expectOK(t, rec, env)
	visible := mustData[testStorageList](t, env)
	if len(visible.Items) != 0 {
		t.Fatalf("普通用户不应看到管理员全局存储池: %+v", visible.Items)
	}
	if strings.Contains(rec.Body.String(), "扩展本地池") || strings.Contains(rec.Body.String(), root2) {
		t.Fatalf("用户存储列表泄露管理员存储池信息: %s", rec.Body.String())
	}

	// 用户可以显式切回系统分配（policy_id=0）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/storages/default", map[string]any{"policy_id": 0}, alice.AccessToken)
	expectOK(t, rec, env)

	// 管理员切换系统级分配策略；非法策略被拒绝
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"allocation_strategy": "most_available"}, adminToken)
	expectOK(t, rec, env)
	settings := mustData[struct {
		AllocationStrategy string `json:"allocation_strategy"`
	}](t, env)
	if settings.AllocationStrategy != "most_available" {
		t.Fatalf("分配策略更新未生效: %+v", settings)
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"allocation_strategy": "bad"}, adminToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
}
