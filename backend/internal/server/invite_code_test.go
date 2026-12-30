package server

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

type testInviteCodeDTO struct {
	ID                uint64  `json:"id"`
	Code              string  `json:"code"`
	Status            string  `json:"status"`
	CreatedBy         uint64  `json:"created_by"`
	CreatedByUsername string  `json:"created_by_username"`
	UsedBy            *uint64 `json:"used_by"`
	UsedByUsername    string  `json:"used_by_username"`
	UsedAt            *string `json:"used_at"`
	UsedIP            string  `json:"used_ip"`
	UsedIPLocation    string  `json:"used_ip_location"`
	Note              string  `json:"note"`
}

type testInviteCodePage struct {
	Items []testInviteCodeDTO `json:"items"`
	Total int64               `json:"total"`
}

func TestAdminInviteCodesLifecycle(t *testing.T) {
	srv, handler := newAuthTestServer(t, nil)
	adminSession := adminLogin(t, srv, handler)

	// 按 UUID 批量生成
	rec, env := callAPI(t, handler, http.MethodPost, "/api/v1/admin/invite-codes", map[string]any{
		"count": 2, "note": "活动邀请",
	}, adminSession.AccessToken)
	expectOK(t, rec, env)
	generated := mustData[struct {
		Items []testInviteCodeDTO `json:"items"`
	}](t, env)
	if len(generated.Items) != 2 {
		t.Fatalf("期望生成 2 个邀请码，实际 %d", len(generated.Items))
	}
	codes := make([]string, 0, 2)
	for _, item := range generated.Items {
		if _, err := uuid.Parse(item.Code); err != nil {
			t.Fatalf("邀请码应为 UUID 格式: %q err=%v", item.Code, err)
		}
		if item.Status != "unused" || item.Note != "活动邀请" {
			t.Fatalf("新生成邀请码字段异常: %+v", item)
		}
		codes = append(codes, item.Code)
	}
	if codes[0] == codes[1] {
		t.Fatal("生成的邀请码不应重复")
	}
	first, second := generated.Items[0], generated.Items[1]

	// 列表查询（未使用过滤）
	rec, env = callAPI(t, handler, http.MethodGet, "/api/v1/admin/invite-codes?status=unused&page=1&page_size=20", nil, adminSession.AccessToken)
	expectOK(t, rec, env)
	unused := mustData[testInviteCodePage](t, env)
	foundFirst := false
	for _, item := range unused.Items {
		if item.ID == first.ID {
			foundFirst = true
		}
		if item.Status != "unused" {
			t.Fatalf("unused 过滤返回了非未使用记录: %+v", item)
		}
	}
	if !foundFirst {
		t.Fatal("列表未返回刚生成的邀请码")
	}

	// 非法状态过滤
	rec, env = callAPI(t, handler, http.MethodGet, "/api/v1/admin/invite-codes?status=bad", nil, adminSession.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 单次生成数量上限
	rec, env = callAPI(t, handler, http.MethodPost, "/api/v1/admin/invite-codes", map[string]any{"count": 21}, adminSession.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 切换邀请注册并使用第一个邀请码注册
	rec, env = callAPI(t, handler, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"register_mode": "invite",
	}, adminSession.AccessToken)
	expectOK(t, rec, env)

	_, reg := registerUser(t, handler, "invitee1", testPassword, first.Code)

	// 同一个邀请码不能再次使用
	rec, env = callAPI(t, handler, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"username": "invitee2", "password": testPassword, "invite_code": first.Code,
	}, "")
	expectErr(t, rec, env, http.StatusBadRequest, 10007)

	// 已使用列表记录使用人 / 使用时间 / 使用 IP
	rec, env = callAPI(t, handler, http.MethodGet, "/api/v1/admin/invite-codes?status=used&page=1&page_size=20", nil, adminSession.AccessToken)
	expectOK(t, rec, env)
	used := mustData[testInviteCodePage](t, env)
	var usedItem *testInviteCodeDTO
	for i := range used.Items {
		if used.Items[i].ID == first.ID {
			usedItem = &used.Items[i]
			break
		}
	}
	if usedItem == nil {
		t.Fatal("已使用列表未找到被核销的邀请码")
	}
	if usedItem.Status != "used" || usedItem.UsedBy == nil || *usedItem.UsedBy != reg.User.ID ||
		usedItem.UsedByUsername != "invitee1" || usedItem.UsedAt == nil || usedItem.UsedIP == "" ||
		usedItem.CreatedByUsername != "admin" {
		t.Fatalf("邀请码使用记录异常: %+v", usedItem)
	}

	// 已使用的邀请码不允许删除
	rec, env = callAPI(t, handler, http.MethodDelete, "/api/v1/admin/invite-codes/"+strconv.FormatUint(first.ID, 10), nil, adminSession.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 未使用的邀请码可删除，删除后再次删除返回不存在
	rec, env = callAPI(t, handler, http.MethodDelete, "/api/v1/admin/invite-codes/"+strconv.FormatUint(second.ID, 10), nil, adminSession.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, handler, http.MethodDelete, "/api/v1/admin/invite-codes/"+strconv.FormatUint(second.ID, 10), nil, adminSession.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 90001)

	// 普通用户无 setting:manage 权限
	rec, env = callAPI(t, handler, http.MethodGet, "/api/v1/admin/invite-codes", nil, reg.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)
}
