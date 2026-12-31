package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"panlite/internal/config"
	"panlite/internal/model"
)

// ---------- 聊天记录搜索 / 筛选 / 上下文测试（M8 历史聊天记录查询增强） ----------

type testChatSearchResult struct {
	Message          testChatMessage `json:"message"`
	ConversationID   uint64          `json:"conversation_id"`
	ConversationName string          `json:"conversation_name"`
	ConversationType string          `json:"conversation_type"`
	Snippet          string          `json:"snippet"`
	MatchedField     string          `json:"matched_field"`
}

type testChatSearchList struct {
	Items   []testChatSearchResult `json:"items"`
	HasMore bool                   `json:"has_more"`
}

type testChatContext struct {
	TargetID      uint64            `json:"target_id"`
	Items         []testChatMessage `json:"items"`
	HasMoreBefore bool              `json:"has_more_before"`
	HasMoreAfter  bool              `json:"has_more_after"`
}

// newChatHistoryEnv 创建带高发送限流阈值的聊天测试环境（便于一次写入多条历史消息）。
func newChatHistoryEnv(t *testing.T) (*Server, http.Handler, testAuthResult, testAuthResult, testAuthResult) {
	t.Helper()
	srv, h := newAuthTestServer(t, func(cfg *config.Config) {
		cfg.Chat.WS.SendRateQPS = 1000
	})
	t.Cleanup(func() { srv.Services().Chat.Close() })
	superAdmin := adminLogin(t, srv, h)
	enableChat(t, h, superAdmin.AccessToken)
	_, alice := registerUser(t, h, "alice", testPassword, testInviteCode)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	_, carol := registerUser(t, h, "carol", testPassword, testInviteCode)
	return srv, h, alice, bob, carol
}

func sendChatText(t *testing.T, h http.Handler, token string, convID uint64, content string) testChatMessage {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(convID)+"/messages", map[string]any{
		"content": content,
	}, token)
	expectOK(t, rec, env)
	return mustData[testChatMessage](t, env)
}

func searchChat(t *testing.T, h http.Handler, token, rawQuery string) testChatSearchList {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/chat/messages/search?"+rawQuery, nil, token)
	expectOK(t, rec, env)
	return mustData[testChatSearchList](t, env)
}

func searchChatErr(t *testing.T, h http.Handler, token, rawQuery string, wantStatus, wantCode int) {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/chat/messages/search?"+rawQuery, nil, token)
	expectErr(t, rec, env, wantStatus, wantCode)
}

func resultIDs(list testChatSearchList) []uint64 {
	ids := make([]uint64, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.Message.ID)
	}
	return ids
}

func TestChatSearchKeywordFiltersAndSnippets(t *testing.T) {
	srv, h, alice, bob, carol := newChatHistoryEnv(t)
	dm := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	// 群聊用于验证会话范围与全局搜索的会话名
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations", map[string]any{
		"type": "group", "name": "项目讨论组", "member_ids": []uint64{bob.User.ID, carol.User.ID},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	group := mustData[testChatConversation](t, env)

	m1 := sendChatText(t, h, alice.AccessToken, dm.ID, "Schedule 会议 明早十点")
	m2 := sendChatText(t, h, bob.AccessToken, dm.ID, "收到，进度 100% 完成")
	m3 := sendChatText(t, h, alice.AccessToken, dm.ID, "进度 100abc 不是百分比")
	m4 := sendChatText(t, h, bob.AccessToken, group.ID, "群里讨论 Schedule 方案")
	m5 := sendChatText(t, h, alice.AccessToken, dm.ID, "这是一条会被撤回的消息")

	// 撤回 / 删除的消息不参与搜索
	if err := srv.Services().Store.DB().Model(&model.Message{}).Where("id = ?", m5.ID).UpdateColumn("deleted_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}

	// 关键词不区分大小写；按 id 倒序；结果为会话内消息
	q := searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("SCHEDULE"))
	if len(q.Items) != 1 || q.Items[0].Message.ID != m1.ID {
		t.Fatalf("关键词搜索应命中 1 条 m1: %+v", q.Items)
	}
	if q.Items[0].Snippet != "Schedule 会议 明早十点" || q.Items[0].MatchedField != "content" {
		t.Fatalf("命中摘要不正确: %+v", q.Items[0])
	}
	if q.Items[0].ConversationID != dm.ID || q.Items[0].ConversationType != "dm" || q.Items[0].ConversationName != "bob" {
		t.Fatalf("结果会话信息不正确: %+v", q.Items[0])
	}

	// LIKE 通配符按字面量处理：搜索 "100%" 只命中 m2，不应命中 "100abc" 的 m3
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("100%"))
	if len(q.Items) != 1 || q.Items[0].Message.ID != m2.ID || q.Items[0].Message.ID == m3.ID {
		t.Fatalf("百分号应按字面量匹配: %+v", q.Items)
	}
	// 下划线同样按字面量处理
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("10_%"))
	if len(q.Items) != 0 {
		t.Fatalf("下划线不应作为通配符: %+v", q.Items)
	}

	// 长消息命中位置偏后时，摘要围绕命中位置截断并带省略号
	longPrefix := strings.Repeat("前", 80)
	long := sendChatText(t, h, alice.AccessToken, dm.ID, longPrefix+"关键结论"+strings.Repeat("后", 120))
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("关键结论"))
	if len(q.Items) != 1 || q.Items[0].Message.ID != long.ID {
		t.Fatalf("长消息搜索不正确: %+v", q.Items)
	}
	snip := q.Items[0].Snippet
	if !strings.HasPrefix(snip, "…") || !strings.HasSuffix(snip, "…") || !strings.Contains(snip, "关键结论") {
		t.Fatalf("摘要应围绕命中截断: %q", snip)
	}
	if len([]rune(snip)) > 90 {
		t.Fatalf("摘要长度应受控: %d", len([]rune(snip)))
	}

	// 发送者筛选：bob 在 DM 中只发过 m2
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&sender_id="+uintToStr(bob.User.ID))
	if ids := resultIDs(q); len(ids) != 1 || ids[0] != m2.ID {
		t.Fatalf("发送者筛选不正确: %v", ids)
	}

	// 全局搜索（不指定会话）：同时命中 DM 与群聊，并带会话名；不包含已撤回消息
	q = searchChat(t, h, alice.AccessToken, "keyword="+url.QueryEscape("schedule"))
	if len(q.Items) != 2 {
		t.Fatalf("全局搜索应命中 2 条: %+v", q.Items)
	}
	names := map[uint64]string{}
	seenM4 := false
	for _, item := range q.Items {
		names[item.ConversationID] = item.ConversationName
		if item.Message.ID == m4.ID {
			seenM4 = true
		}
	}
	if names[dm.ID] != "bob" || names[group.ID] != "项目讨论组" || !seenM4 {
		t.Fatalf("全局搜索会话名 / 群聊命中不正确: %+v names=%v seenM4=%v", q.Items, names, seenM4)
	}
	q = searchChat(t, h, alice.AccessToken, "keyword="+url.QueryEscape("撤回"))
	if len(q.Items) != 0 {
		t.Fatalf("已删除消息不应被搜索到: %+v", q.Items)
	}

	// 非成员 carol：指定 DM 会话搜索 → 403 91003；全局搜索看不到 DM 内容
	searchChatErr(t, h, carol.AccessToken, "conversation_id="+uintToStr(dm.ID), http.StatusForbidden, 91003)
	q = searchChat(t, h, carol.AccessToken, "keyword="+url.QueryEscape("100%"))
	if len(q.Items) != 0 {
		t.Fatalf("非成员不应搜索到其他会话内容: %+v", q.Items)
	}

	// 退出群聊后，全局搜索不再返回该群消息
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/chat/conversations/"+uintToStr(group.ID), nil, bob.AccessToken)
	expectOK(t, rec, env)
	q = searchChat(t, h, bob.AccessToken, "keyword="+url.QueryEscape("schedule"))
	for _, item := range q.Items {
		if item.ConversationID == group.ID {
			t.Fatalf("已退出群聊的消息不应出现在全局搜索: %+v", item)
		}
	}
	searchChatErr(t, h, bob.AccessToken, "conversation_id="+uintToStr(group.ID), http.StatusForbidden, 91003)

	// 纯筛选（无条件）：等价于按 id 倒序浏览历史，包含所有未删除消息（m1-m3 + long = 4 条）
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID))
	if len(q.Items) != 4 {
		t.Fatalf("无条件应返回全部未删除消息（m1-m3 + long）: %+v", resultIDs(q))
	}
	for i := 1; i < len(q.Items); i++ {
		if q.Items[i-1].Message.ID <= q.Items[i].Message.ID {
			t.Fatalf("结果应按 id 倒序: %v", resultIDs(q))
		}
	}
}

func TestChatSearchPaginationDateFileFilters(t *testing.T) {
	srv, h, alice, bob, _ := newChatHistoryEnv(t)
	dm := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	var msgs []testChatMessage
	for i, text := range []string{"第一条 普通消息", "第二条 普通消息", "第三条 普通消息", "第四条 普通消息", "第五条 普通消息"} {
		msgs = append(msgs, sendChatText(t, h, alice.AccessToken, dm.ID, text+" #"+uintToStr(uint64(i+1))))
	}
	// 文件消息：文件名命中与说明命中
	file := uploadTestFile(t, h, alice.AccessToken, 0, "季度报告.pdf", []byte("pdf-content"))
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages", map[string]any{
		"type": "file", "file_id": file.ID, "content": "请查收附件",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	fileMsg := mustData[testChatMessage](t, env)
	file2 := uploadTestFile(t, h, alice.AccessToken, 0, "会议纪要.docx", []byte("docx-content"))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages", map[string]any{
		"type": "file", "file_id": file2.ID,
	}, alice.AccessToken)
	expectOK(t, rec, env)
	fileMsg2 := mustData[testChatMessage](t, env)

	// 分页：limit=2 按 id 倒序，before_id 游标翻页不重不漏
	page1 := searchChat(t, h, bob.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&limit=2")
	if len(page1.Items) != 2 || !page1.HasMore || page1.Items[0].Message.ID != fileMsg2.ID || page1.Items[1].Message.ID != fileMsg.ID {
		t.Fatalf("第一页不正确: %+v", resultIDs(page1))
	}
	page2 := searchChat(t, h, bob.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&limit=2&before_id="+uintToStr(page1.Items[1].Message.ID))
	if len(page2.Items) != 2 || !page2.HasMore || page2.Items[0].Message.ID != msgs[4].ID || page2.Items[1].Message.ID != msgs[3].ID {
		t.Fatalf("第二页不正确: %+v", resultIDs(page2))
	}
	page3 := searchChat(t, h, bob.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&limit=2&before_id="+uintToStr(page2.Items[1].Message.ID))
	if len(page3.Items) != 2 || !page3.HasMore || page3.Items[0].Message.ID != msgs[2].ID || page3.Items[1].Message.ID != msgs[1].ID {
		t.Fatalf("第三页不正确: %+v has_more=%v", resultIDs(page3), page3.HasMore)
	}
	page4 := searchChat(t, h, bob.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&limit=2&before_id="+uintToStr(page3.Items[1].Message.ID))
	if len(page4.Items) != 1 || page4.HasMore || page4.Items[0].Message.ID != msgs[0].ID {
		t.Fatalf("第四页不正确: %+v", resultIDs(page4))
	}

	// 按日期筛选：直接改写历史消息的 created_at 到不同日期
	db := srv.Services().Store.DB()
	day1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	day2 := time.Date(2026, 12, 5, 9, 30, 0, 0, time.Local)
	day3 := time.Date(2026, 12, 10, 23, 0, 0, 0, time.Local)
	for _, m := range []testChatMessage{msgs[0], msgs[1]} {
		if err := db.Model(&model.Message{}).Where("id = ?", m.ID).UpdateColumn("created_at", day1).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []testChatMessage{msgs[2], msgs[3]} {
		if err := db.Model(&model.Message{}).Where("id = ?", m.ID).UpdateColumn("created_at", day2).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.Message{}).Where("id = ?", msgs[4].ID).UpdateColumn("created_at", day3).Error; err != nil {
		t.Fatal(err)
	}
	// 文件消息固定到更晚的日期，避免测试结果依赖当前系统时间
	day4 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	for _, m := range []testChatMessage{fileMsg, fileMsg2} {
		if err := db.Model(&model.Message{}).Where("id = ?", m.ID).UpdateColumn("created_at", day4).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 仅日期（含当天边界）：2026-12-05 当天命中 msgs[2]、msgs[3]
	q := searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&from=2026-12-05&to=2026-12-05")
	if ids := resultIDs(q); len(ids) != 2 || ids[0] != msgs[3].ID || ids[1] != msgs[2].ID {
		t.Fatalf("按单日筛选不正确: %v", ids)
	}
	// 日期范围 + 关键词：2026-12-01 ~ 2026-12-05 且包含 "#1"
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&from=2026-12-01&to=2026-12-05&keyword="+url.QueryEscape("#1"))
	if ids := resultIDs(q); len(ids) != 1 || ids[0] != msgs[0].ID {
		t.Fatalf("日期范围 + 关键词筛选不正确: %v", ids)
	}
	// RFC3339 时间边界（带时区偏移）
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&from="+url.QueryEscape(day3.Add(-time.Hour).Format(time.RFC3339))+"&to="+url.QueryEscape(day3.Add(time.Hour).Format(time.RFC3339)))
	if ids := resultIDs(q); len(ids) != 1 || ids[0] != msgs[4].ID {
		t.Fatalf("RFC3339 时间边界筛选不正确: %v", ids)
	}

	// 按文件筛选：type=file 仅返回文件消息（按 id 倒序）
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&type=file")
	if ids := resultIDs(q); len(ids) != 2 || ids[0] != fileMsg2.ID || ids[1] != fileMsg.ID {
		t.Fatalf("按类型筛选文件消息不正确: %v", ids)
	}
	// 文件名关键词筛选：仅匹配文件消息的文件名
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&filename="+url.QueryEscape("报告"))
	if len(q.Items) != 1 || q.Items[0].Message.ID != fileMsg.ID || q.Items[0].MatchedField != "filename" || q.Items[0].Snippet != "季度报告.pdf" {
		t.Fatalf("按文件名筛选不正确: %+v", q.Items)
	}
	// 关键词命中文名：matched_field=filename，且文件消息带可用签名 URL
	q = searchChat(t, h, bob.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("纪要"))
	if len(q.Items) != 1 || q.Items[0].Message.ID != fileMsg2.ID || q.Items[0].MatchedField != "filename" {
		t.Fatalf("关键词命中文名不正确: %+v", q.Items)
	}
	if q.Items[0].Message.File == nil || !q.Items[0].Message.File.Available || !strings.HasPrefix(q.Items[0].Message.File.URL, "/api/v1/chat/files/") {
		t.Fatalf("搜索结果中的文件消息应带可用 URL: %+v", q.Items[0].Message.File)
	}
	// 关键词命中文件说明（caption）：matched_field=content
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("附件"))
	if len(q.Items) != 1 || q.Items[0].Message.ID != fileMsg.ID || q.Items[0].MatchedField != "content" {
		t.Fatalf("关键词命中文件说明不正确: %+v", q.Items)
	}
	// 按文件 ID 精确筛选
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&file_id="+uintToStr(file2.ID))
	if len(q.Items) != 1 || q.Items[0].Message.ID != fileMsg2.ID {
		t.Fatalf("按文件 ID 筛选不正确: %+v", q.Items)
	}

	// 参数校验
	searchChatErr(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&type=system", http.StatusBadRequest, 90001)
	searchChatErr(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&type=text&filename="+url.QueryEscape("报告"), http.StatusBadRequest, 90001)
	searchChatErr(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&from=2026-12-10&to=2026-12-01", http.StatusBadRequest, 90001)
	searchChatErr(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&from=not-a-date", http.StatusBadRequest, 90001)
	searchChatErr(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape(strings.Repeat("长", 101)), http.StatusBadRequest, 90001)
	searchChatErr(t, h, alice.AccessToken, "conversation_id=abc", http.StatusBadRequest, 90001)
	searchChatErr(t, h, alice.AccessToken, "conversation_id=0", http.StatusBadRequest, 90001)

	// 关键词命中不存在的文件消息仍正常返回（不 panic）
	q = searchChat(t, h, alice.AccessToken, "conversation_id="+uintToStr(dm.ID)+"&keyword="+url.QueryEscape("#999"))
	if len(q.Items) != 0 {
		t.Fatalf("无匹配时应返回空列表: %+v", q.Items)
	}
}

func TestChatMessageContextAndDisabled(t *testing.T) {
	srv, h, alice, bob, carol := newChatHistoryEnv(t)
	dm := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	var msgs []testChatMessage
	for i := 0; i < 7; i++ {
		msgs = append(msgs, sendChatText(t, h, alice.AccessToken, dm.ID, "ctx-"+uintToStr(uint64(i+1))))
	}
	target := msgs[3]

	// limit=2：目标前后各 2 条（msgs[1..5]），两侧均还有更多
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(target.ID)+"/context?limit=2", nil, bob.AccessToken)
	expectOK(t, rec, env)
	ctx := mustData[testChatContext](t, env)
	if ctx.TargetID != target.ID || len(ctx.Items) != 5 || !ctx.HasMoreBefore || !ctx.HasMoreAfter {
		t.Fatalf("上下文结果不正确: %+v", ctx)
	}
	wantIDs := []uint64{msgs[1].ID, msgs[2].ID, msgs[3].ID, msgs[4].ID, msgs[5].ID}
	for i, id := range wantIDs {
		if ctx.Items[i].ID != id {
			t.Fatalf("上下文顺序不正确: got %d want %d (all=%v)", ctx.Items[i].ID, id, wantIDs)
		}
	}

	// 头部消息：只有 has_more_after
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(msgs[0].ID)+"/context?limit=2", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ctx = mustData[testChatContext](t, env)
	if ctx.HasMoreBefore || !ctx.HasMoreAfter || len(ctx.Items) != 3 || ctx.Items[0].ID != msgs[0].ID || ctx.Items[2].ID != msgs[2].ID {
		t.Fatalf("头部消息上下文不正确: %+v", ctx)
	}

	// 尾部消息：只有 has_more_before
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(msgs[6].ID)+"/context?limit=2", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ctx = mustData[testChatContext](t, env)
	if !ctx.HasMoreBefore || ctx.HasMoreAfter || len(ctx.Items) != 3 || ctx.Items[2].ID != msgs[6].ID {
		t.Fatalf("尾部消息上下文不正确: %+v", ctx)
	}

	// 默认 limit=25 足够覆盖全部 7 条：两侧都无更多
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(target.ID)+"/context", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ctx = mustData[testChatContext](t, env)
	if ctx.HasMoreBefore || ctx.HasMoreAfter || len(ctx.Items) != 7 {
		t.Fatalf("默认 limit 上下文不正确: %+v", ctx)
	}

	// 无效目标：非本会话消息 / 不存在的消息 / 已删除消息 → 404 91002
	other := createChatDM(t, h, alice.AccessToken, carol.User.ID)
	otherMsg := sendChatText(t, h, alice.AccessToken, other.ID, "other")
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(otherMsg.ID)+"/context", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 91002)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/999999/context", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 91002)
	if err := srv.Services().Store.DB().Model(&model.Message{}).Where("id = ?", msgs[2].ID).UpdateColumn("deleted_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(msgs[2].ID)+"/context", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 91002)
	// 已删除消息不出现在其他消息的上下文中
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(target.ID)+"/context", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ctx = mustData[testChatContext](t, env)
	for _, item := range ctx.Items {
		if item.ID == msgs[2].ID {
			t.Fatal("已删除消息不应出现在上下文中")
		}
	}

	// 非成员 / 非法参数
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(target.ID)+"/context", nil, carol.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91003)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/abc/context", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 关闭聊天后搜索与上下文接口即时拒绝（403 91001）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"chat_enabled": false}, adminLogin(t, srv, h).AccessToken)
	expectOK(t, rec, env)
	searchChatErr(t, h, alice.AccessToken, "keyword=ctx", http.StatusForbidden, 91001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(dm.ID)+"/messages/"+uintToStr(target.ID)+"/context", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91001)
}
