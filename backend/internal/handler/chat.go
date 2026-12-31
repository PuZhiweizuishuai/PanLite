package handler

import (
	"context"
	"strconv"
	"strings"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	errs "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// ChatHandler 是即时聊天 REST / WebSocket 处理器（docs/04 §3.11）。
type ChatHandler struct {
	chat *service.ChatService
}

// NewChatHandler 创建聊天处理器。
func NewChatHandler(chat *service.ChatService) *ChatHandler {
	return &ChatHandler{chat: chat}
}

// ListUsers GET /api/v1/chat/users?keyword=：可发起聊天的用户目录。
func (h *ChatHandler) ListUsers(c *gin.Context) {
	items, err := h.chat.ListUsers(c.Request.Context(), CurrentUser(c).ID, strings.TrimSpace(c.Query("keyword")))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// ListConversations GET /api/v1/chat/conversations
func (h *ChatHandler) ListConversations(c *gin.Context) {
	items, err := h.chat.ListConversations(c.Request.Context(), CurrentUser(c).ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// CreateConversation POST /api/v1/chat/conversations
func (h *ChatHandler) CreateConversation(c *gin.Context) {
	var in service.CreateConversationInput
	if !bindJSON(c, &in) {
		return
	}
	dto, err := h.chat.CreateConversation(c.Request.Context(), CurrentUser(c).ID, in)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// GetConversation GET /api/v1/chat/conversations/:id
func (h *ChatHandler) GetConversation(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	dto, err := h.chat.GetConversation(c.Request.Context(), CurrentUser(c).ID, id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// UpdateConversation PUT /api/v1/chat/conversations/:id
func (h *ChatHandler) UpdateConversation(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var in service.UpdateConversationInput
	if !bindJSON(c, &in) {
		return
	}
	dto, err := h.chat.UpdateConversation(c.Request.Context(), CurrentUser(c).ID, id, in)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// DeleteConversation DELETE /api/v1/chat/conversations/:id：退出会话；群主调用即解散群聊。
func (h *ChatHandler) DeleteConversation(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.chat.LeaveOrDissolve(c.Request.Context(), requestMeta(c), CurrentUser(c).ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ListMessages GET /api/v1/chat/conversations/:id/messages?before_id=&after_id=&limit=
func (h *ChatHandler) ListMessages(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	res, err := h.chat.ListMessages(c.Request.Context(), CurrentUser(c).ID, id, service.ListMessagesQuery{
		BeforeID: parseQueryUint(c, "before_id"),
		AfterID:  parseQueryUint(c, "after_id"),
		Limit:    parseQueryInt(c, "limit", 0),
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// GetMessageContext GET /api/v1/chat/conversations/:id/messages/:message_id/context?limit=：消息上下文（搜索结果跳转定位）。
func (h *ChatHandler) GetMessageContext(c *gin.Context) {
	convID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	messageID, ok := parseIDParam(c, "message_id")
	if !ok {
		return
	}
	res, err := h.chat.GetMessageContext(c.Request.Context(), CurrentUser(c).ID, convID, messageID, parseQueryInt(c, "limit", 0))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// SearchMessages GET /api/v1/chat/messages/search?keyword=&conversation_id=&from=&to=&sender_id=&type=&filename=&file_id=&before_id=&limit=
// 聊天记录搜索 / 筛选（关键词、日期范围、发送者、类型、文件名 / 文件 ID、会话范围）。
func (h *ChatHandler) SearchMessages(c *gin.Context) {
	q := service.ChatMessageSearchQuery{
		Keyword:  c.Query("keyword"),
		Filename: c.Query("filename"),
		SenderID: parseQueryUint(c, "sender_id"),
		Type:     c.Query("type"),
		FileID:   parseQueryUint(c, "file_id"),
		FromRaw:  c.Query("from"),
		ToRaw:    c.Query("to"),
		BeforeID: parseQueryUint(c, "before_id"),
		Limit:    parseQueryInt(c, "limit", 0),
	}
	if raw := strings.TrimSpace(c.Query("conversation_id")); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			response.Fail(c, errs.WithMessage(errs.ErrInvalidParams, "conversation_id 参数无效"))
			return
		}
		q.ConversationID = id
	}
	res, err := h.chat.SearchMessages(c.Request.Context(), CurrentUser(c).ID, q)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, res)
}

// SendMessage POST /api/v1/chat/conversations/:id/messages（REST 通道，与 WS message.send 等价）
func (h *ChatHandler) SendMessage(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var in service.SendMessageInput
	if !bindJSON(c, &in) {
		return
	}
	dto, err := h.chat.SendMessage(c.Request.Context(), CurrentUser(c).ID, id, in)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// MarkRead POST /api/v1/chat/conversations/:id/read
func (h *ChatHandler) MarkRead(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		MessageID uint64 `json:"message_id"`
	}
	if !bindJSON(c, &req) {
		return
	}
	lastRead, err := h.chat.MarkRead(c.Request.Context(), CurrentUser(c).ID, id, req.MessageID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"message_id": lastRead})
}

// CreateWSTicket POST /api/v1/chat/ws-ticket：签发一次性 WS 连接票据（30s 有效）。
func (h *ChatHandler) CreateWSTicket(c *gin.Context) {
	user := CurrentUser(c)
	claims := CurrentClaims(c)
	if user == nil || claims == nil || claims.SessionID == "" {
		response.Fail(c, errs.ErrUnauthorized)
		return
	}
	dto, err := h.chat.IssueWSTicket(c.Request.Context(), user.ID, claims.SessionID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

// WS GET /api/v1/chat/ws?ticket=...：WebSocket 握手（一次性票据鉴权，不走 JWT 中间件）。
// 鉴权依赖一次性 ticket（不依赖 Cookie），因此握手阶段不做同源校验，避免反向代理 / 开发代理改写 Host 导致握手失败。
func (h *ChatHandler) WS(c *gin.Context) {
	ticket := strings.TrimSpace(c.Query("ticket"))
	uid, sid, err := h.chat.ConsumeWSTicket(ticket)
	if err != nil {
		response.Fail(c, err)
		return
	}
	if !h.chat.CanConnect(c.Request.Context(), uid, sid) {
		response.Fail(c, errs.ErrChatDisabled)
		return
	}
	// 升级前确保响应写出器支持 Hijacker（Gin 默认 writer 支持）
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	// 连接生命周期与请求上下文解耦：由 Hub 管理关闭（服务退出 / 会话失效 / 对端关闭）
	h.chat.ServeWS(context.Background(), uid, sid, conn)
}

// RawChatFile GET /api/v1/chat/files/:id?uid=&sig=：聊天文件消息的签名访问（图片 / 视频等内联，其余下载）。
func (h *ChatHandler) RawChatFile(c *gin.Context) {
	fileID, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	uid := parseQueryUint(c, "uid")
	sig := strings.TrimSpace(c.Query("sig"))
	if uid == 0 || !h.chat.VerifyChatFileSignature(uid, fileID, sig) {
		response.Fail(c, errs.WithMessage(errs.ErrUnauthorized, "文件链接无效"))
		return
	}
	info, kind, err := h.chat.PrepareChatFile(c.Request.Context(), uid, fileID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	inline := service.IsRawInlineKind(kind)
	serveDownloadInfo(c, info, inline, kind, "private, max-age=300")
}
