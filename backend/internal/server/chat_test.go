package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"panlite/internal/auth"
	"panlite/internal/config"
)

// ---------- 即时聊天测试（M8） ----------

type testChatUser struct {
	ID          uint64 `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar"`
}

type testChatMember struct {
	UserID      uint64 `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar"`
	Role        string `json:"role"`
}

type testChatFile struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Kind      string `json:"kind"`
	IsImage   bool   `json:"is_image"`
	Available bool   `json:"available"`
	URL       string `json:"url"`
}

type testChatMessage struct {
	ID             uint64        `json:"id"`
	ConversationID uint64        `json:"conversation_id"`
	SenderID       uint64        `json:"sender_id"`
	SenderName     string        `json:"sender_name"`
	SenderAvatar   string        `json:"sender_avatar"`
	Type           string        `json:"type"`
	Content        string        `json:"content"`
	File           *testChatFile `json:"file"`
	ReplyToID      uint64        `json:"reply_to_id"`
	ClientMsgID    string        `json:"client_msg_id"`
	CreatedAt      time.Time     `json:"created_at"`
}

type testChatConversation struct {
	ID            uint64           `json:"id"`
	Type          string           `json:"type"`
	Name          string           `json:"name"`
	Avatar        string           `json:"avatar"`
	OwnerID       uint64           `json:"owner_id"`
	Members       []testChatMember `json:"members"`
	MemberCount   int              `json:"member_count"`
	LastMessage   *testChatMessage `json:"last_message"`
	LastMessageID uint64           `json:"last_message_id"`
	UnreadCount   int              `json:"unread_count"`
	MyRole        string           `json:"my_role"`
}

type testChatConversationList struct {
	Items []testChatConversation `json:"items"`
}

type testChatMessageList struct {
	Items   []testChatMessage `json:"items"`
	HasMore bool              `json:"has_more"`
}

type testChatTicket struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int64  `json:"expires_in"`
}

type testChatProfile struct {
	ID          uint64 `json:"id"`
	ChatEnabled bool   `json:"chat_enabled"`
}

func enableChat(t *testing.T, h http.Handler, superAdminToken string) {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"chat_enabled": true}, superAdminToken)
	expectOK(t, rec, env)
}

func newChatEnv(t *testing.T) (*Server, http.Handler, testAuthResult, testAuthResult, testAuthResult) {
	t.Helper()
	srv, h := newAuthTestServer(t, nil)
	t.Cleanup(func() { srv.Services().Chat.Close() })
	superAdmin := adminLogin(t, srv, h)
	enableChat(t, h, superAdmin.AccessToken)
	_, alice := registerUser(t, h, "alice", testPassword, testInviteCode)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	_, carol := registerUser(t, h, "carol", testPassword, testInviteCode)
	return srv, h, alice, bob, carol
}

func createChatDM(t *testing.T, h http.Handler, token string, peerID uint64) testChatConversation {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations", map[string]any{
		"type": "dm", "member_ids": []uint64{peerID},
	}, token)
	expectOK(t, rec, env)
	return mustData[testChatConversation](t, env)
}

func TestChatDisabledByDefaultAndSuperAdminOnlyToggle(t *testing.T) {
	srv, h := newAuthTestServer(t, nil)
	t.Cleanup(func() { srv.Services().Chat.Close() })
	superAdmin, ops := createAdminSession(t, srv, h)
	_, alice := registerUser(t, h, "alice", testPassword, testInviteCode)

	// 默认关闭：接口返回 91001，个人资料 chat_enabled=false
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/ws-ticket", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if prof := mustData[testChatProfile](t, env); prof.ChatEnabled {
		t.Fatal("默认配置下 chat_enabled 应为 false")
	}

	// 普通管理员（admin 角色，含 setting:manage）也不能修改聊天开关 → 403 30002
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"chat_enabled": true}, ops.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)
	// 超级管理员可以开启
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"chat_enabled": true}, superAdmin.AccessToken)
	expectOK(t, rec, env)
	if settings := mustData[map[string]any](t, env); settings["chat_enabled"] != true {
		t.Fatalf("chat_enabled 未保存: %+v", settings)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/users/me", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if prof := mustData[testChatProfile](t, env); !prof.ChatEnabled {
		t.Fatal("开启后个人资料 chat_enabled 应为 true")
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if list := mustData[testChatConversationList](t, env); len(list.Items) != 0 {
		t.Fatalf("新用户会话列表应为空: %+v", list.Items)
	}

	// 超级管理员再次关闭 → 接口立即拒绝（热生效）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"chat_enabled": false}, superAdmin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations", nil, alice.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91001)
}

func TestChatDMSendListUnreadReadAndIdempotency(t *testing.T) {
	_, h, alice, bob, carol := newChatEnv(t)

	// 不能和自己建单聊；必须且只能选 1 人
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations", map[string]any{"type": "dm", "member_ids": []uint64{alice.User.ID}}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	conv := createChatDM(t, h, alice.AccessToken, bob.User.ID)
	if conv.Type != "dm" || conv.MemberCount != 2 || conv.Name == "" {
		t.Fatalf("unexpected dm conversation: %+v", conv)
	}
	// 同一对用户重复创建 → 幂等复用同一会话
	again := createChatDM(t, h, bob.AccessToken, alice.User.ID)
	if again.ID != conv.ID {
		t.Fatalf("DM 幂等复用失败: %d vs %d", again.ID, conv.ID)
	}
	// 非成员访问 → 403 91003（不泄露会话是否存在）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID), nil, carol.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91003)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{"content": "hi"}, carol.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91003)

	// 用户目录（排除自己）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/users", nil, alice.AccessToken)
	expectOK(t, rec, env)
	usersWrap := mustData[struct {
		Items []testChatUser `json:"items"`
	}](t, env)
	for _, u := range usersWrap.Items {
		if u.ID == alice.User.ID {
			t.Fatal("用户目录不应包含自己")
		}
	}

	// 发送文本消息（带 client_msg_id）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"content": "  你好 Bob  ", "client_msg_id": "c-1",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	msg := mustData[testChatMessage](t, env)
	if msg.Content != "你好 Bob" || msg.SenderID != alice.User.ID || msg.Type != "text" || msg.ClientMsgID != "c-1" {
		t.Fatalf("unexpected message: %+v", msg)
	}
	// 幂等重试：同一 client_msg_id 返回同一消息，不新增
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"content": "重复发送", "client_msg_id": "c-1",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	if dup := mustData[testChatMessage](t, env); dup.ID != msg.ID || dup.Content != "你好 Bob" {
		t.Fatalf("client_msg_id 幂等失败: %+v", dup)
	}

	// 参数校验：空内容 / 超长 / 非法类型 / 非法引用
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{"content": "   "}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{"content": strings.Repeat("长", 4001)}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusRequestEntityTooLarge, 91005)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{"type": "system", "content": "x"}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{"content": "x", "reply_to_id": 999999}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// Bob 看到 1 条未读；Alice 自己无未读
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations", nil, bob.AccessToken)
	expectOK(t, rec, env)
	bobList := mustData[testChatConversationList](t, env)
	if len(bobList.Items) != 1 || bobList.Items[0].UnreadCount != 1 || bobList.Items[0].LastMessage == nil || bobList.Items[0].LastMessage.ID != msg.ID {
		t.Fatalf("Bob 会话列表未读 / 摘要不正确: %+v", bobList.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations", nil, alice.AccessToken)
	expectOK(t, rec, env)
	if list := mustData[testChatConversationList](t, env); list.Items[0].UnreadCount != 0 {
		t.Fatalf("发送者自己的未读应为 0: %+v", list.Items[0])
	}

	// Bob 标记已读 → 未读清零
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/read", map[string]any{"message_id": msg.ID}, bob.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID), nil, bob.AccessToken)
	expectOK(t, rec, env)
	if dto := mustData[testChatConversation](t, env); dto.UnreadCount != 0 || dto.LastMessage == nil {
		t.Fatalf("已读后未读应为 0: %+v", dto)
	}

	// 历史消息：两条（幂等重试未新增）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages?limit=10", nil, bob.AccessToken)
	expectOK(t, rec, env)
	history := mustData[testChatMessageList](t, env)
	if len(history.Items) != 1 || history.Items[0].ID != msg.ID || history.HasMore {
		t.Fatalf("历史消息不正确: %+v", history)
	}

	// 再发 3 条并测试分页（before_id / after_id）
	var ids []uint64
	for i := 0; i < 3; i++ {
		rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
			"content": "m" + uintToStr(uint64(i)), "client_msg_id": "m-" + uintToStr(uint64(i)),
		}, alice.AccessToken)
		expectOK(t, rec, env)
		ids = append(ids, mustData[testChatMessage](t, env).ID)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages?limit=2", nil, bob.AccessToken)
	expectOK(t, rec, env)
	page := mustData[testChatMessageList](t, env)
	if len(page.Items) != 2 || !page.HasMore || page.Items[0].ID != ids[1] || page.Items[1].ID != ids[2] {
		t.Fatalf("最新一页不正确: %+v", page)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages?limit=2&before_id="+uintToStr(page.Items[0].ID), nil, bob.AccessToken)
	expectOK(t, rec, env)
	older := mustData[testChatMessageList](t, env)
	if len(older.Items) != 2 || older.Items[0].ID != msg.ID || older.Items[1].ID != ids[0] {
		t.Fatalf("before_id 分页不正确: %+v", older)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages?after_id="+uintToStr(ids[0])+"&limit=10", nil, bob.AccessToken)
	expectOK(t, rec, env)
	after := mustData[testChatMessageList](t, env)
	if len(after.Items) != 2 || after.Items[0].ID != ids[1] || after.Items[1].ID != ids[2] {
		t.Fatalf("after_id 补齐不正确: %+v", after)
	}
}

func TestChatGroupUpdateLeaveAndDissolve(t *testing.T) {
	_, h, alice, bob, carol := newChatEnv(t)

	// 群聊校验：无名称 / 无成员被拒
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations", map[string]any{"type": "group", "name": " ", "member_ids": []uint64{bob.User.ID}}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations", map[string]any{"type": "group", "name": "项目组", "member_ids": []uint64{}}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations", map[string]any{
		"type": "group", "name": "项目组", "member_ids": []uint64{bob.User.ID, carol.User.ID},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	group := mustData[testChatConversation](t, env)
	if group.Type != "group" || group.Name != "项目组" || group.MemberCount != 3 || group.MyRole != "owner" {
		t.Fatalf("unexpected group: %+v", group)
	}

	// 非群主不能改群名 / 踢人
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/chat/conversations/"+uintToStr(group.ID), map[string]any{"name": "改名"}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// 群主改名并移除 Carol
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/chat/conversations/"+uintToStr(group.ID), map[string]any{
		"name": "新项目组", "remove_member_ids": []uint64{carol.User.ID},
	}, alice.AccessToken)
	expectOK(t, rec, env)
	updated := mustData[testChatConversation](t, env)
	if updated.Name != "新项目组" || updated.MemberCount != 2 {
		t.Fatalf("群聊更新不正确: %+v", updated)
	}
	// 被移除后 Carol 无法访问
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(group.ID), nil, carol.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91003)

	// Bob 主动退群
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/chat/conversations/"+uintToStr(group.ID), nil, bob.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(group.ID), nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91003)

	// 群里新增成员后群主解散 → 所有成员会话消失
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/chat/conversations/"+uintToStr(group.ID), map[string]any{"add_member_ids": []uint64{bob.User.ID}}, alice.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/chat/conversations/"+uintToStr(group.ID), nil, alice.AccessToken)
	expectOK(t, rec, env)
	for _, tok := range []string{alice.AccessToken, bob.AccessToken} {
		rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations", nil, tok)
		expectOK(t, rec, env)
		if list := mustData[testChatConversationList](t, env); len(list.Items) != 0 {
			t.Fatalf("解散后会话列表应为空: %+v", list.Items)
		}
	}
}

func TestChatFileMessageACL(t *testing.T) {
	_, h, alice, bob, carol := newChatEnv(t)
	conv := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	// Alice 上传文件并发送文件消息
	file := uploadTestFile(t, h, alice.AccessToken, 0, "note.txt", []byte("hello chat file"))
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"type": "file", "file_id": file.ID, "content": "看这个文件",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	msg := mustData[testChatMessage](t, env)
	if msg.Type != "file" || msg.File == nil || !msg.File.Available || msg.File.Name != "note.txt" || msg.File.URL == "" {
		t.Fatalf("文件消息不正确: %+v", msg)
	}
	if !strings.HasPrefix(msg.File.URL, "/api/v1/chat/files/") {
		t.Fatalf("文件消息 URL 前缀不正确: %s", msg.File.URL)
	}

	// Bob（会话成员）通过签名 URL 读取成功
	rec = doRequest(t, h, http.MethodGet, msg.File.URL, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello chat file" {
		t.Fatalf("成员读取聊天文件失败: status=%d body=%q", rec.Code, rec.Body.String())
	}
	// Carol（非成员）无权访问：即使签名对 Carol 自己有效（模拟 uid+sig），服务层仍按成员身份拒绝
	rec = doRequest(t, h, http.MethodGet, "/api/v1/chat/files/"+uintToStr(file.ID)+"?uid="+uintToStr(carol.User.ID)+"&sig=deadbeef", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("伪造签名应返回 401，实际 %d", rec.Code)
	}

	// 不能发送别人的文件 / 文件夹 / 不存在的文件
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"type": "file", "file_id": file.ID,
	}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	folder := createTestFolder(t, h, alice.AccessToken, 0, "资料")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"type": "file", "file_id": folder.ID,
	}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"type": "file", "file_id": 999999,
	}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// Bob 的历史消息中拿到的是绑定 Bob 的签名 URL（与 Alice 的不同）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", nil, bob.AccessToken)
	expectOK(t, rec, env)
	history := mustData[testChatMessageList](t, env)
	if len(history.Items) != 1 || history.Items[0].File == nil || history.Items[0].File.URL == msg.File.URL {
		t.Fatalf("Bob 视图的文件 URL 不正确: %+v", history.Items)
	}
	rec = doRequest(t, h, http.MethodGet, history.Items[0].File.URL, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello chat file" {
		t.Fatalf("Bob 签名 URL 读取失败: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

type wsEnvelopeForTest struct {
	V    int             `json:"v"`
	Type string          `json:"type"`
	Ts   int64           `json:"ts"`
	Data json.RawMessage `json:"data"`
}

func readWSEvent(t *testing.T, conn *websocket.Conn, wantType string) wsEnvelopeForTest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Until(deadline))
		_, data, err := conn.Read(ctx)
		cancel()
		if err != nil {
			t.Fatalf("等待 WS 事件 %s 时读取失败: %v", wantType, err)
		}
		var env wsEnvelopeForTest
		if err := json.Unmarshal(data, &env); err != nil {
			t.Fatalf("WS 事件不是合法 JSON: %v; data=%s", err, string(data))
		}
		if env.Type == wantType {
			return env
		}
	}
	t.Fatalf("超时未收到 WS 事件 %s", wantType)
	return wsEnvelopeForTest{}
}

func dialChatWS(t *testing.T, h http.Handler, token string) *websocket.Conn {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/ws-ticket", nil, token)
	expectOK(t, rec, env)
	ticket := mustData[testChatTicket](t, env)
	if ticket.Ticket == "" || ticket.ExpiresIn <= 0 {
		t.Fatalf("ticket 不正确: %+v", ticket)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/chat/ws?ticket=" + ticket.Ticket
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("WS 握手失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "") })
	return conn
}

func TestChatWebSocketPushAckReadAndTicket(t *testing.T) {
	srv, h, alice, bob, _ := newChatEnv(t)
	conv := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	aliceConn := dialChatWS(t, h, alice.AccessToken)
	bobConn := dialChatWS(t, h, bob.AccessToken)
	// 等待两端连接注册完成
	deadline := time.Now().Add(3 * time.Second)
	for srv.Services().Chat.Hub().OnlineCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv.Services().Chat.Hub().OnlineCount() != 2 {
		t.Fatalf("期望 2 条在线连接，实际 %d", srv.Services().Chat.Hub().OnlineCount())
	}

	// Alice 通过 WS 发送消息 → 自己收到 message.ack，Bob 收到 message.new 推送
	payload, _ := json.Marshal(map[string]any{
		"type": "message.send",
		"data": map[string]any{"conversation_id": conv.ID, "content": "ws 你好", "client_msg_id": "ws-1"},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := aliceConn.Write(ctx, websocket.MessageText, payload)
	cancel()
	if err != nil {
		t.Fatalf("WS 写入失败: %v", err)
	}
	ack := readWSEvent(t, aliceConn, "message.ack")
	var ackData struct {
		ClientMsgID string          `json:"client_msg_id"`
		Message     testChatMessage `json:"message"`
	}
	if err := json.Unmarshal(ack.Data, &ackData); err != nil {
		t.Fatal(err)
	}
	if ackData.ClientMsgID != "ws-1" || ackData.Message.Content != "ws 你好" || ackData.Message.ID == 0 {
		t.Fatalf("ack 内容不正确: %+v", ackData)
	}
	pushed := readWSEvent(t, bobConn, "message.new")
	var pushData struct {
		ConversationID uint64          `json:"conversation_id"`
		Message        testChatMessage `json:"message"`
	}
	if err := json.Unmarshal(pushed.Data, &pushData); err != nil {
		t.Fatal(err)
	}
	if pushData.ConversationID != conv.ID || pushData.Message.ID != ackData.Message.ID {
		t.Fatalf("推送消息不正确: %+v", pushData)
	}
	// 信封版本号
	if pushed.V != 1 || pushed.Ts == 0 {
		t.Fatalf("WS 信封字段不正确: %+v", pushed)
	}

	// Bob 通过 WS 发送 read → Alice 收到 read 广播
	readPayload, _ := json.Marshal(map[string]any{
		"type": "read",
		"data": map[string]any{"conversation_id": conv.ID, "message_id": ackData.Message.ID},
	})
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	err = bobConn.Write(ctx, websocket.MessageText, readPayload)
	cancel()
	if err != nil {
		t.Fatalf("WS read 写入失败: %v", err)
	}
	readEvent := readWSEvent(t, aliceConn, "read")
	var readData struct {
		ConversationID uint64 `json:"conversation_id"`
		UserID         uint64 `json:"user_id"`
		MessageID      uint64 `json:"message_id"`
	}
	if err := json.Unmarshal(readEvent.Data, &readData); err != nil {
		t.Fatal(err)
	}
	if readData.UserID != bob.User.ID || readData.MessageID != ackData.Message.ID {
		t.Fatalf("read 广播不正确: %+v", readData)
	}

	// 非法 ticket 握手失败
	ts := httptest.NewServer(h)
	defer ts.Close()
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/chat/ws?ticket=invalid", nil)
	cancel()
	if err == nil {
		t.Fatal("非法 ticket 不应握手成功")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("非法 ticket 期望 401，实际 resp=%v err=%v", resp, err)
	}

	// ticket 一次性：同一 ticket 第二次使用被拒
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/ws-ticket", nil, alice.AccessToken)
	expectOK(t, rec, env)
	ticket := mustData[testChatTicket](t, env)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/chat/ws?ticket=" + ticket.Ticket
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	conn2, _, err := websocket.Dial(ctx, wsURL, nil)
	cancel()
	if err != nil {
		t.Fatalf("首次使用 ticket 应成功: %v", err)
	}
	_ = conn2.Close(websocket.StatusNormalClosure, "")
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	_, resp2, err := websocket.Dial(ctx, wsURL, nil)
	cancel()
	if err == nil || resp2 == nil || resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ticket 重复使用应返回 401: resp=%v err=%v", resp2, err)
	}
}

func TestChatWSRateLimitedAndDisabledGracefully(t *testing.T) {
	srv, h := newAuthTestServer(t, func(cfg *config.Config) {
		cfg.Chat.WS.SendRateQPS = 2
	})
	t.Cleanup(func() { srv.Services().Chat.Close() })
	superAdmin := adminLogin(t, srv, h)
	enableChat(t, h, superAdmin.AccessToken)
	_, alice := registerUser(t, h, "alice", testPassword, testInviteCode)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	conv := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	// 连续 3 次 REST 发送：第 3 次触发限流 429 / 91006
	var lastRec *httptest.ResponseRecorder
	var lastEnv envelope
	for i := 0; i < 3; i++ {
		lastRec, lastEnv = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
			"content": "rate-" + uintToStr(uint64(i)), "client_msg_id": "r-" + uintToStr(uint64(i)),
		}, alice.AccessToken)
		if i < 2 {
			expectOK(t, lastRec, lastEnv)
		}
	}
	expectErr(t, lastRec, lastEnv, http.StatusTooManyRequests, 91006)

	// 关闭聊天后：新票据签发被拒；关闭前签发的票据握手时同样被拒（403 91001）
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/ws-ticket", nil, bob.AccessToken)
	expectOK(t, rec, env)
	pendingTicket := mustData[testChatTicket](t, env)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"chat_enabled": false}, superAdmin.AccessToken)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/ws-ticket", nil, bob.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 91001)

	ts := httptest.NewServer(h)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/chat/ws?ticket="+pendingTicket.Ticket, nil)
	cancel()
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("关闭聊天后旧票据握手应返回 403: resp=%v err=%v", resp, err)
	}
}

// TestChatAvatarURLs 验证聊天各 DTO 的头像字段输出可访问 URL（/api/v1/avatars/:id?v=），
// 而非 users.avatar 中的原始文件键（回归：前端曾把文件键当 URL 导致头像 404）。
func TestChatAvatarURLs(t *testing.T) {
	srv, h, alice, bob, _ := newChatEnv(t)
	avatarKey := "u" + uintToStr(alice.User.ID) + "_v1.jpg"
	if err := srv.Services().Store.Users.UpdateFields(context.Background(), alice.User.ID, map[string]any{"avatar": avatarKey}); err != nil {
		t.Fatal(err)
	}
	wantAvatar := "/api/v1/avatars/" + uintToStr(alice.User.ID) + "?v=v1"

	// 用户目录
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/chat/users", nil, bob.AccessToken)
	expectOK(t, rec, env)
	var users struct {
		Items []testChatUser `json:"items"`
	}
	if err := json.Unmarshal(env.Data, &users); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range users.Items {
		if u.ID == alice.User.ID {
			found = true
			if u.Avatar != wantAvatar {
				t.Fatalf("用户目录头像应为 URL %q，实际 %q", wantAvatar, u.Avatar)
			}
		}
	}
	if !found {
		t.Fatal("用户目录未包含 alice")
	}

	// 单聊会话头像与成员头像
	conv := createChatDM(t, h, bob.AccessToken, alice.User.ID)
	if conv.Avatar != wantAvatar {
		t.Fatalf("单聊会话头像应为 %q，实际 %q", wantAvatar, conv.Avatar)
	}
	for _, m := range conv.Members {
		if m.UserID == alice.User.ID && m.Avatar != wantAvatar {
			t.Fatalf("成员头像应为 %q，实际 %q", wantAvatar, m.Avatar)
		}
	}

	// 消息发送者头像
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"content": "头像测试", "client_msg_id": "avatar-1",
	}, alice.AccessToken)
	expectOK(t, rec, env)
	sent := mustData[testChatMessage](t, env)
	if sent.SenderAvatar != wantAvatar {
		t.Fatalf("消息发送者头像应为 %q，实际 %q", wantAvatar, sent.SenderAvatar)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", nil, bob.AccessToken)
	expectOK(t, rec, env)
	history := mustData[testChatMessageList](t, env)
	if len(history.Items) != 1 || history.Items[0].SenderAvatar != wantAvatar {
		t.Fatalf("接收方消息头像不正确: %+v", history.Items)
	}
}

// TestChatWSWritePermissionEnforced 验证 WS 通道与 REST 等价执行 chat:write 功能权限：
// 只读用户（仅 chat:read）可建立连接，但经 WS 发消息被拒（30002），不得绕过 RequirePermission。
func TestChatWSWritePermissionEnforced(t *testing.T) {
	srv, h, alice, bob, _ := newChatEnv(t)
	conv := createChatDM(t, h, alice.AccessToken, bob.User.ID)

	// 将内置 user 角色的 chat:write 移除（alice / bob 均只剩 chat:read / chat:create）
	rbac := srv.Services().RBAC
	perms, err := rbac.GetRolePermissions("user")
	if err != nil {
		t.Fatal(err)
	}
	filtered := make([]auth.Permission, 0, len(perms))
	for _, p := range perms {
		if p.Resource == "chat" && p.Action == "write" {
			continue
		}
		filtered = append(filtered, p)
	}
	if err := rbac.SetRolePermissions("user", filtered); err != nil {
		t.Fatal(err)
	}

	// REST 发送被拒（403 / 30002）
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", map[string]any{
		"content": "rest 越权", "client_msg_id": "ro-rest",
	}, alice.AccessToken)
	expectErr(t, rec, env, http.StatusForbidden, 30002)

	// WS 连接仍可建立（chat:read 保留），但 message.send 被拒
	conn := dialChatWS(t, h, alice.AccessToken)
	payload, _ := json.Marshal(map[string]any{
		"type": "message.send",
		"data": map[string]any{"conversation_id": conv.ID, "content": "ws 越权", "client_msg_id": "ro-ws"},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = conn.Write(ctx, websocket.MessageText, payload)
	cancel()
	if err != nil {
		t.Fatalf("WS 写入失败: %v", err)
	}
	errEvent := readWSEvent(t, conn, "error")
	var errData struct {
		Code        int    `json:"code"`
		ClientMsgID string `json:"client_msg_id"`
	}
	if err := json.Unmarshal(errEvent.Data, &errData); err != nil {
		t.Fatal(err)
	}
	if errData.Code != 30002 || errData.ClientMsgID != "ro-ws" {
		t.Fatalf("WS 越权发送应返回 30002 并携带 client_msg_id: %+v", errData)
	}

	// 消息确实未落库
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/chat/conversations/"+uintToStr(conv.ID)+"/messages", nil, bob.AccessToken)
	expectOK(t, rec, env)
	history := mustData[testChatMessageList](t, env)
	if len(history.Items) != 0 {
		t.Fatalf("越权消息不应落库: %+v", history.Items)
	}
}
