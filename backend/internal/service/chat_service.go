package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

const (
	chatMaxMessageRunes    = 4000
	chatMaxCaptionRunes    = 1000
	chatMaxGroupMembers    = 200
	chatMaxNameRunes       = 64
	chatMaxClientMsgIDLen  = 64
	chatDefaultPageSize    = 30
	chatMaxPageSize        = 100
	chatDefaultSendRateQPS = 10
)

// ---------- DTO ----------

// ChatUserDTO 是可发起聊天的用户简要信息。
type ChatUserDTO struct {
	ID          uint64 `json:"id"`
	Username    string `json:"username"`
	Nickname    string `json:"nickname"`
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar"`
}

// ChatMemberDTO 是会话成员信息。
type ChatMemberDTO struct {
	UserID      uint64    `json:"user_id"`
	Username    string    `json:"username"`
	Nickname    string    `json:"nickname"`
	DisplayName string    `json:"display_name"`
	Avatar      string    `json:"avatar"`
	Role        string    `json:"role"`
	JoinedAt    time.Time `json:"joined_at"`
}

// ChatFileDTO 是消息内的文件快照。
type ChatFileDTO struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	MimeType  string `json:"mime_type"`
	Kind      string `json:"kind"`
	IsImage   bool   `json:"is_image"`
	Available bool   `json:"available"`
	URL       string `json:"url,omitempty"`
}

// ChatMessageDTO 是聊天消息。
type ChatMessageDTO struct {
	ID             uint64       `json:"id"`
	ConversationID uint64       `json:"conversation_id"`
	SenderID       uint64       `json:"sender_id"`
	SenderName     string       `json:"sender_name"`
	SenderAvatar   string       `json:"sender_avatar"`
	Type           string       `json:"type"`
	Content        string       `json:"content"`
	File           *ChatFileDTO `json:"file,omitempty"`
	ReplyToID      uint64       `json:"reply_to_id,omitempty"`
	ClientMsgID    string       `json:"client_msg_id,omitempty"`
	CreatedAt      time.Time    `json:"created_at"`
	EditedAt       *time.Time   `json:"edited_at,omitempty"`
}

// ChatConversationDTO 是会话（含成员、最后一条消息摘要与未读数）。
type ChatConversationDTO struct {
	ID                uint64          `json:"id"`
	Type              string          `json:"type"`
	Name              string          `json:"name"`
	Avatar            string          `json:"avatar"`
	OwnerID           uint64          `json:"owner_id"`
	Members           []ChatMemberDTO `json:"members"`
	MemberCount       int             `json:"member_count"`
	LastMessage       *ChatMessageDTO `json:"last_message,omitempty"`
	LastMessageID     uint64          `json:"last_message_id"`
	LastMessageAt     *time.Time      `json:"last_message_at,omitempty"`
	LastReadMessageID uint64          `json:"last_read_message_id"`
	UnreadCount       int             `json:"unread_count"`
	Muted             bool            `json:"muted"`
	MyRole            string          `json:"my_role"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// ChatMessageListDTO 是历史消息分页响应。
type ChatMessageListDTO struct {
	Items   []ChatMessageDTO `json:"items"`
	HasMore bool             `json:"has_more"`
}

// ChatWSTicketDTO 是一次性 WebSocket 连接票据。
type ChatWSTicketDTO struct {
	Ticket    string    `json:"ticket"`
	ExpiresIn int64     `json:"expires_in"`
	ExpiresAt time.Time `json:"expires_at"`
}

// CreateConversationInput 是 POST /chat/conversations 的输入。
type CreateConversationInput struct {
	Type      string   `json:"type"`
	Name      string   `json:"name"`
	MemberIDs []uint64 `json:"member_ids"`
}

// UpdateConversationInput 是 PUT /chat/conversations/:id 的输入（nil / 空表示不修改）。
type UpdateConversationInput struct {
	Name            *string  `json:"name"`
	AddMemberIDs    []uint64 `json:"add_member_ids"`
	RemoveMemberIDs []uint64 `json:"remove_member_ids"`
}

// SendMessageInput 是 REST 与 WS 共用的发送消息输入。
type SendMessageInput struct {
	Type        string `json:"type"`
	Content     string `json:"content"`
	FileID      uint64 `json:"file_id"`
	ReplyToID   uint64 `json:"reply_to_id"`
	ClientMsgID string `json:"client_msg_id"`
}

// ListMessagesQuery 是历史消息查询参数。
type ListMessagesQuery struct {
	BeforeID uint64
	AfterID  uint64
	Limit    int
}

// ---------- 服务 ----------

// ChatService 负责即时聊天（M8 文本 / 文件消息）：会话、成员、消息、已读、未读、WS 票据与文件消息 ACL。
type ChatService struct {
	cfg      *config.Config
	store    *repository.Store
	settings *SettingService
	files    *FileService
	signer   *auth.ResourceSigner
	rbac     *auth.RBAC
	logger   *slog.Logger

	hub     *ChatHub
	tickets *ChatTicketManager
	limiter *chatRateLimiter
}

// NewChatService 创建聊天服务并初始化 WS Hub。
// rbac 用于 WS 通道的功能权限复核（REST 路由由 RequirePermission 中间件校验，WS 上行须等价校验，避免只读用户经 WS 越权发消息）。
func NewChatService(cfg *config.Config, store *repository.Store, settings *SettingService, files *FileService, signer *auth.ResourceSigner, rbac *auth.RBAC, logger *slog.Logger) *ChatService {
	if logger == nil {
		logger = slog.Default()
	}
	qps := chatDefaultSendRateQPS
	if cfg != nil && cfg.Chat.WS.SendRateQPS > 0 {
		qps = cfg.Chat.WS.SendRateQPS
	}
	maxConns := 5
	if cfg != nil && cfg.Chat.WS.MaxConnectionsPerUser > 0 {
		maxConns = cfg.Chat.WS.MaxConnectionsPerUser
	}
	s := &ChatService{
		cfg:      cfg,
		store:    store,
		settings: settings,
		files:    files,
		signer:   signer,
		rbac:     rbac,
		logger:   logger,
		hub:      NewChatHub(maxConns, logger),
		tickets:  NewChatTicketManager(),
		limiter:  newChatRateLimiter(float64(qps)),
	}
	s.hub.SetHandlers(s.handleWSMessage, s.validateWSConn)
	return s
}

// hasChatPermission 复核功能权限（rbac 未注入时放行，兼容独立单测构造）。
func (s *ChatService) hasChatPermission(userID uint64, action string) bool {
	if s.rbac == nil {
		return true
	}
	ok, err := s.rbac.Enforce(userID, "chat", action)
	if err != nil {
		s.logger.Warn("聊天权限判定失败", "user_id", userID, "action", action, "error", err)
		return false
	}
	return ok
}

// Hub 返回连接中心（测试 / 关闭使用）。
func (s *ChatService) Hub() *ChatHub { return s.hub }

// Tickets 返回票据管理器（测试使用）。
func (s *ChatService) Tickets() *ChatTicketManager { return s.tickets }

// Close 关闭全部聊天 WebSocket 连接。
func (s *ChatService) Close() {
	if s.hub != nil {
		s.hub.Close()
	}
}

// Enabled 返回聊天功能总开关当前状态。
func (s *ChatService) Enabled(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	return s.settings.ChatEnabled(ctx)
}

func (s *ChatService) ensureEnabled(ctx context.Context) error {
	if !s.Enabled(ctx) {
		return errs.ErrChatDisabled
	}
	return nil
}

// ---------- 用户目录 ----------

// ListUsers 返回可发起聊天的活跃用户（排除自己）。
func (s *ChatService) ListUsers(ctx context.Context, userID uint64, keyword string) ([]ChatUserDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	users, err := s.store.Chat.ListActiveUsers(ctx, userID, keyword, 100)
	if err != nil {
		return nil, err
	}
	items := make([]ChatUserDTO, 0, len(users))
	for i := range users {
		items = append(items, chatUserDTO(&users[i]))
	}
	return items, nil
}

// ---------- 会话 ----------

// ListConversations 返回当前用户参与的会话列表（按最近消息时间倒序）。
func (s *ChatService) ListConversations(ctx context.Context, userID uint64) ([]ChatConversationDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	convs, err := s.store.Chat.ListConversationsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	b := s.newMessageBuilder(ctx)
	items := make([]ChatConversationDTO, 0, len(convs))
	for i := range convs {
		dto, err := s.buildConversationDTO(ctx, userID, &convs[i], b)
		if err != nil {
			return nil, err
		}
		items = append(items, *dto)
	}
	return items, nil
}

// GetConversation 返回单个会话详情（须为有效成员）。
func (s *ChatService) GetConversation(ctx context.Context, userID, convID uint64) (*ChatConversationDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	conv, _, err := s.requireActiveMember(ctx, convID, userID)
	if err != nil {
		return nil, err
	}
	return s.buildConversationDTO(ctx, userID, conv, s.newMessageBuilder(ctx))
}

// CreateConversation 创建单聊或群聊；单聊同一对用户幂等复用已有会话。
func (s *ChatService) CreateConversation(ctx context.Context, userID uint64, in CreateConversationInput) (*ChatConversationDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	convType := strings.ToLower(strings.TrimSpace(in.Type))
	if convType == "" {
		convType = model.ChatConversationDM
	}
	if convType != model.ChatConversationDM && convType != model.ChatConversationGroup {
		return nil, validationError("会话类型仅支持 dm / group")
	}
	memberIDs := dedupeChatIDs(in.MemberIDs, userID)
	now := time.Now()

	if convType == model.ChatConversationDM {
		if len(memberIDs) != 1 {
			return nil, validationError("单聊需要且只能选择 1 位聊天对象")
		}
		target, err := s.findActiveUser(ctx, memberIDs[0])
		if err != nil {
			return nil, err
		}
		pairKey := chatPairKey(userID, target.ID)
		existing, err := s.store.Chat.FindDMByPairKey(ctx, pairKey)
		if err == nil {
			// 复用已有单聊：恢复双方成员身份（不重置已读位置）
			for _, uid := range []uint64{userID, target.ID} {
				if _, mErr := s.store.Chat.FindMember(ctx, existing.ID, uid); mErr != nil {
					if repository.IsNotFound(mErr) {
						if err := s.store.Chat.AddMember(ctx, &model.ConversationMember{
							ConversationID: existing.ID, UserID: uid, Role: model.ChatMemberRoleMember, JoinedAt: now,
						}); err != nil {
							return nil, err
						}
					} else {
						return nil, mErr
					}
				} else if err := s.store.Chat.UpdateMemberFields(ctx, existing.ID, uid, map[string]any{"left_at": nil}); err != nil {
					return nil, err
				}
			}
			dto, err := s.buildConversationDTO(ctx, userID, existing, s.newMessageBuilder(ctx))
			if err != nil {
				return nil, err
			}
			s.pushConversationUpdated(ctx, existing.ID, []uint64{userID, target.ID})
			return dto, nil
		}
		if !repository.IsNotFound(err) {
			return nil, err
		}
		conv := &model.Conversation{
			Type:      model.ChatConversationDM,
			Name:      "",
			OwnerID:   userID,
			PairKey:   &pairKey,
			CreatedAt: now,
			UpdatedAt: now,
		}
		err = s.store.Transaction(ctx, func(tx *repository.Store) error {
			if err := tx.Chat.CreateConversation(ctx, conv); err != nil {
				return err
			}
			if err := tx.Chat.AddMember(ctx, &model.ConversationMember{ConversationID: conv.ID, UserID: userID, Role: model.ChatMemberRoleMember, JoinedAt: now}); err != nil {
				return err
			}
			return tx.Chat.AddMember(ctx, &model.ConversationMember{ConversationID: conv.ID, UserID: target.ID, Role: model.ChatMemberRoleMember, JoinedAt: now})
		})
		if err != nil {
			// 并发创建同一单聊：唯一索引冲突时回读已有会话
			if again, findErr := s.store.Chat.FindDMByPairKey(ctx, pairKey); findErr == nil {
				conv = again
			} else {
				return nil, err
			}
		}
		s.pushConversationUpdated(ctx, conv.ID, []uint64{userID, target.ID})
		return s.buildConversationDTO(ctx, userID, conv, s.newMessageBuilder(ctx))
	}

	// 群聊
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > chatMaxNameRunes {
		return nil, validationError("群聊名称长度需为 1-64 个字符")
	}
	if len(memberIDs) == 0 {
		return nil, validationError("群聊至少需要邀请 1 位成员")
	}
	if len(memberIDs)+1 > chatMaxGroupMembers {
		return nil, validationError(fmt.Sprintf("群聊成员不能超过 %d 人", chatMaxGroupMembers))
	}
	for _, id := range memberIDs {
		if _, err := s.findActiveUser(ctx, id); err != nil {
			return nil, err
		}
	}
	conv := &model.Conversation{
		Type:      model.ChatConversationGroup,
		Name:      name,
		OwnerID:   userID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Chat.CreateConversation(ctx, conv); err != nil {
			return err
		}
		if err := tx.Chat.AddMember(ctx, &model.ConversationMember{ConversationID: conv.ID, UserID: userID, Role: model.ChatMemberRoleOwner, JoinedAt: now}); err != nil {
			return err
		}
		for _, id := range memberIDs {
			if err := tx.Chat.AddMember(ctx, &model.ConversationMember{ConversationID: conv.ID, UserID: id, Role: model.ChatMemberRoleMember, JoinedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	allIDs := append([]uint64{userID}, memberIDs...)
	s.pushConversationUpdated(ctx, conv.ID, allIDs)
	return s.buildConversationDTO(ctx, userID, conv, s.newMessageBuilder(ctx))
}

// UpdateConversation 修改群聊名称 / 增删成员（仅群主或管理员）。
func (s *ChatService) UpdateConversation(ctx context.Context, userID, convID uint64, in UpdateConversationInput) (*ChatConversationDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	conv, member, err := s.requireActiveMember(ctx, convID, userID)
	if err != nil {
		return nil, err
	}
	if conv.Type != model.ChatConversationGroup {
		return nil, validationError("单聊不支持修改会话信息")
	}
	if member.Role != model.ChatMemberRoleOwner && member.Role != model.ChatMemberRoleAdmin {
		return nil, forbiddenError("仅群主或管理员可以修改群聊")
	}
	now := time.Now()
	fields := map[string]any{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || utf8.RuneCountInString(name) > chatMaxNameRunes {
			return nil, validationError("群聊名称长度需为 1-64 个字符")
		}
		fields["name"] = name
	}
	activeMembers, err := s.store.Chat.ListMembers(ctx, convID, true)
	if err != nil {
		return nil, err
	}
	activeSet := make(map[uint64]struct{}, len(activeMembers))
	for _, m := range activeMembers {
		activeSet[m.UserID] = struct{}{}
	}
	addIDs := dedupeChatIDs(in.AddMemberIDs, 0)
	removeIDs := dedupeChatIDs(in.RemoveMemberIDs, 0)

	if len(addIDs) > 0 {
		newCount := len(activeMembers)
		for _, id := range addIDs {
			if _, exists := activeSet[id]; exists {
				continue
			}
			if _, err := s.findActiveUser(ctx, id); err != nil {
				return nil, err
			}
			newCount++
		}
		if newCount > chatMaxGroupMembers {
			return nil, validationError(fmt.Sprintf("群聊成员不能超过 %d 人", chatMaxGroupMembers))
		}
		for _, id := range addIDs {
			if _, exists := activeSet[id]; exists {
				continue
			}
			if err := s.store.Chat.UpsertMemberRole(ctx, convID, id, model.ChatMemberRoleMember, now); err != nil {
				return nil, err
			}
			activeSet[id] = struct{}{}
		}
	}
	if len(removeIDs) > 0 {
		for _, id := range removeIDs {
			if id == conv.OwnerID {
				return nil, validationError("不能移除群主")
			}
			if _, exists := activeSet[id]; !exists {
				continue
			}
			if err := s.store.Chat.UpdateMemberFields(ctx, convID, id, map[string]any{"left_at": now}); err != nil {
				return nil, err
			}
			delete(activeSet, id)
		}
	}
	if len(fields) > 0 {
		fields["updated_at"] = now
		if err := s.store.Chat.UpdateConversationFields(ctx, convID, fields); err != nil {
			return nil, err
		}
	} else if len(addIDs) > 0 || len(removeIDs) > 0 {
		if err := s.store.Chat.UpdateConversationFields(ctx, convID, map[string]any{"updated_at": now}); err != nil {
			return nil, err
		}
	}
	if convAfter, err := s.store.Chat.FindConversationByID(ctx, convID); err == nil {
		conv = convAfter
	}
	remaining := make([]uint64, 0, len(activeSet))
	for id := range activeSet {
		remaining = append(remaining, id)
	}
	s.pushConversationUpdated(ctx, convID, remaining)
	for _, id := range removeIDs {
		if _, still := activeSet[id]; !still {
			s.hub.SendToUser(id, "conversation.updated", map[string]any{"conversation_id": convID, "removed": true})
		}
	}
	return s.buildConversationDTO(ctx, userID, conv, s.newMessageBuilder(ctx))
}

// LeaveOrDissolve 退出会话；群主调用即解散群聊（写入审计 chat.dissolve）。
func (s *ChatService) LeaveOrDissolve(ctx context.Context, meta RequestMeta, userID, convID uint64) error {
	if err := s.ensureEnabled(ctx); err != nil {
		return err
	}
	conv, member, err := s.requireActiveMember(ctx, convID, userID)
	if err != nil {
		return err
	}
	now := time.Now()
	activeIDs, err := s.store.Chat.ListActiveMemberIDs(ctx, convID)
	if err != nil {
		return err
	}
	if conv.Type == model.ChatConversationGroup && member.Role == model.ChatMemberRoleOwner {
		// 群主解散：全部成员标记退群并写审计
		err = s.store.Transaction(ctx, func(tx *repository.Store) error {
			if err := tx.Chat.MarkAllLeft(ctx, convID, now); err != nil {
				return err
			}
			writeAudit(ctx, tx, s.logger, meta, userID, "chat.dissolve", "conversation", convID, map[string]any{
				"name":         conv.Name,
				"member_count": len(activeIDs),
			})
			return nil
		})
		if err != nil {
			return err
		}
		s.hub.SendToUsers(activeIDs, "conversation.updated", map[string]any{"conversation_id": convID, "removed": true, "dissolved": true})
		return nil
	}
	if err := s.store.Chat.UpdateMemberFields(ctx, convID, userID, map[string]any{"left_at": now}); err != nil {
		return err
	}
	s.hub.SendToUser(userID, "conversation.updated", map[string]any{"conversation_id": convID, "removed": true})
	others := withoutChatID(activeIDs, userID)
	s.pushConversationUpdated(ctx, convID, others)
	return nil
}

// ---------- 消息 ----------

// ListMessages 分页查询会话历史消息：
// after_id>0 时按 id 升序返回之后的增量消息（断线补齐）；否则返回 before_id 之前（或最新）的一页，结果按时间升序。
func (s *ChatService) ListMessages(ctx context.Context, userID, convID uint64, q ListMessagesQuery) (*ChatMessageListDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if _, _, err := s.requireActiveMember(ctx, convID, userID); err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = chatDefaultPageSize
	}
	if limit > chatMaxPageSize {
		limit = chatMaxPageSize
	}
	var rows []model.Message
	var hasMore bool
	var err error
	if q.AfterID > 0 {
		rows, err = s.store.Chat.ListMessagesAfter(ctx, convID, q.AfterID, limit+1)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMore = true
			rows = rows[:limit]
		}
	} else {
		rows, err = s.store.Chat.ListMessagesBefore(ctx, convID, q.BeforeID, limit+1)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMore = true
			rows = rows[:limit]
		}
		// 倒序查询结果翻转为时间升序
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	b := s.newMessageBuilder(ctx)
	items := make([]ChatMessageDTO, 0, len(rows))
	for i := range rows {
		dto, err := b.build(&rows[i], userID)
		if err != nil {
			return nil, err
		}
		items = append(items, *dto)
	}
	return &ChatMessageListDTO{Items: items, HasMore: hasMore}, nil
}

// SendMessage 发送消息（REST / WS 共用）：幂等、限流、文件 ACL 校验、落库、向全部有效成员广播 message.new。
func (s *ChatService) SendMessage(ctx context.Context, userID, convID uint64, in SendMessageInput) (*ChatMessageDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if !s.limiter.Allow(userID, time.Now()) {
		return nil, errs.ErrChatRateLimited
	}
	conv, _, err := s.requireActiveMember(ctx, convID, userID)
	if err != nil {
		return nil, err
	}

	msgType := strings.ToLower(strings.TrimSpace(in.Type))
	if msgType == "" {
		msgType = model.ChatMessageTypeText
	}
	if msgType != model.ChatMessageTypeText && msgType != model.ChatMessageTypeFile {
		return nil, validationError("消息类型仅支持 text / file")
	}
	clientMsgID := strings.TrimSpace(in.ClientMsgID)
	if len(clientMsgID) > chatMaxClientMsgIDLen {
		return nil, validationError("client_msg_id 不能超过 64 个字符")
	}
	if clientMsgID != "" {
		if existing, err := s.store.Chat.FindMessageByClientMsgID(ctx, convID, userID, clientMsgID); err == nil {
			return s.newMessageBuilder(ctx).build(existing, userID)
		} else if !repository.IsNotFound(err) {
			return nil, err
		}
	}

	var contentPtr *string
	var content string
	var fileIDPtr *uint64
	switch msgType {
	case model.ChatMessageTypeText:
		content = strings.TrimSpace(in.Content)
		if content == "" {
			return nil, validationError("消息内容不能为空")
		}
		if utf8.RuneCountInString(content) > chatMaxMessageRunes {
			return nil, errs.ErrChatMessageTooBig
		}
	case model.ChatMessageTypeFile:
		if in.FileID == 0 {
			return nil, validationError("请选择要发送的文件")
		}
		if err := s.validateChatFileMessage(ctx, userID, in.FileID); err != nil {
			return nil, err
		}
		content = strings.TrimSpace(in.Content)
		if utf8.RuneCountInString(content) > chatMaxCaptionRunes {
			return nil, validationError("文件说明不能超过 1000 个字符")
		}
		id := in.FileID
		fileIDPtr = &id
	}
	contentPtr = &content

	var replyPtr *uint64
	if in.ReplyToID > 0 {
		replyMsg, err := s.store.Chat.FindMessageByID(ctx, in.ReplyToID)
		if err != nil || replyMsg.ConversationID != convID {
			return nil, validationError("引用的消息不存在")
		}
		id := in.ReplyToID
		replyPtr = &id
	}
	var clientPtr *string
	if clientMsgID != "" {
		c := clientMsgID
		clientPtr = &c
	}

	now := time.Now()
	msg := &model.Message{
		ConversationID: convID,
		SenderID:       userID,
		Type:           msgType,
		Content:        contentPtr,
		FileID:         fileIDPtr,
		ReplyToID:      replyPtr,
		ClientMsgID:    clientPtr,
		CreatedAt:      now,
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Chat.CreateMessage(ctx, msg); err != nil {
			return err
		}
		return tx.Chat.UpdateConversationFields(ctx, convID, map[string]any{
			"last_message_id": msg.ID,
			"last_message_at": now,
			"updated_at":      now,
		})
	})
	if err != nil {
		// 并发重试同一 client_msg_id：唯一索引冲突后回读已存在消息，保持幂等
		if clientMsgID != "" {
			if existing, findErr := s.store.Chat.FindMessageByClientMsgID(ctx, convID, userID, clientMsgID); findErr == nil {
				return s.newMessageBuilder(ctx).build(existing, userID)
			}
		}
		return nil, err
	}

	// 单聊：对端若曾退群，有新消息时自动恢复其成员身份，确保能收到消息
	activeIDs, err := s.store.Chat.ListActiveMemberIDs(ctx, convID)
	if err != nil {
		return nil, err
	}
	if conv.Type == model.ChatConversationDM {
		allMembers, mErr := s.store.Chat.ListMembers(ctx, convID, false)
		if mErr != nil {
			return nil, mErr
		}
		revived := make([]uint64, 0)
		for _, m := range allMembers {
			if m.LeftAt == nil {
				continue
			}
			if err := s.store.Chat.UpdateMemberFields(ctx, convID, m.UserID, map[string]any{"left_at": nil}); err != nil {
				return nil, err
			}
			activeIDs = append(activeIDs, m.UserID)
			revived = append(revived, m.UserID)
		}
		// 曾退出单聊的成员被新消息恢复身份时，推送会话更新，使其会话列表实时出现该会话
		if len(revived) > 0 {
			s.pushConversationUpdated(ctx, convID, revived)
		}
	}

	// 按接收者逐个构建 DTO（文件消息的签名 URL 与查看者绑定）
	b := s.newMessageBuilder(ctx)
	var senderDTO *ChatMessageDTO
	seen := make(map[uint64]struct{}, len(activeIDs))
	for _, uid := range activeIDs {
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		dto, err := b.build(msg, uid)
		if err != nil {
			s.logger.Warn("构建聊天消息 DTO 失败", "message_id", msg.ID, "viewer", uid, "error", err)
			continue
		}
		if uid == userID {
			senderDTO = dto
		}
		s.hub.SendToUser(uid, "message.new", map[string]any{"conversation_id": convID, "message": dto})
	}
	if senderDTO == nil {
		dto, err := b.build(msg, userID)
		if err != nil {
			return nil, err
		}
		senderDTO = dto
	}
	return senderDTO, nil
}

// MarkRead 推进成员已读位置并广播 read 事件（只前进不后退）。
func (s *ChatService) MarkRead(ctx context.Context, userID, convID, messageID uint64) (uint64, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return 0, err
	}
	conv, _, err := s.requireActiveMember(ctx, convID, userID)
	if err != nil {
		return 0, err
	}
	if messageID == 0 {
		messageID = conv.LastMessageID
	}
	if messageID > conv.LastMessageID {
		messageID = conv.LastMessageID
	}
	if messageID > 0 {
		msg, err := s.store.Chat.FindMessageByID(ctx, messageID)
		if err != nil || msg.ConversationID != convID {
			return 0, validationError("消息不存在")
		}
		if err := s.store.Chat.AdvanceLastRead(ctx, convID, userID, messageID); err != nil {
			return 0, err
		}
	}
	if ids, err := s.store.Chat.ListActiveMemberIDs(ctx, convID); err == nil {
		s.hub.SendToUsers(withoutChatID(ids, userID), "read", map[string]any{
			"conversation_id": convID,
			"user_id":         userID,
			"message_id":      messageID,
		})
	}
	return messageID, nil
}

// ---------- WebSocket ----------

// IssueWSTicket 签发一次性 WS 连接票据（须已开启聊天）。
func (s *ChatService) IssueWSTicket(ctx context.Context, userID uint64, sessionID string) (*ChatWSTicketDTO, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	ticket, exp, err := s.tickets.Issue(userID, sessionID)
	if err != nil {
		return nil, err
	}
	return &ChatWSTicketDTO{Ticket: ticket, ExpiresIn: int64(time.Until(exp).Seconds()), ExpiresAt: exp}, nil
}

// ConsumeWSTicket 校验并消费一次性票据。
func (s *ChatService) ConsumeWSTicket(token string) (uint64, string, error) {
	uid, sid, ok := s.tickets.Consume(token)
	if !ok {
		return 0, "", errs.ErrChatTicketInvalid
	}
	return uid, sid, nil
}

// CanConnect 判断用户当前是否允许建立聊天连接（聊天开启 + 账号正常 + 会话族有效）。
func (s *ChatService) CanConnect(ctx context.Context, userID uint64, sessionID string) bool {
	return s.validateWSConn(ctx, userID, sessionID)
}

// ServeWS 接管已升级的 WebSocket 连接。
func (s *ChatService) ServeWS(ctx context.Context, userID uint64, sessionID string, conn *websocket.Conn) {
	s.hub.Serve(ctx, userID, sessionID, conn)
}

func (s *ChatService) validateWSConn(ctx context.Context, userID uint64, sessionID string) bool {
	if !s.Enabled(ctx) {
		return false
	}
	if !s.hasChatPermission(userID, "read") {
		return false
	}
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil || u.Status != model.UserStatusActive {
		return false
	}
	if sessionID != "" {
		active, err := s.store.Tokens.ListActive(ctx, userID, time.Now())
		if err != nil {
			return false
		}
		sessionOK := false
		for _, t := range active {
			if t.FamilyID == sessionID {
				sessionOK = true
				break
			}
		}
		if !sessionOK {
			return false
		}
	}
	return true
}

func (s *ChatService) handleWSMessage(ctx context.Context, client *ChatClient, payload []byte) {
	var in struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &in); err != nil {
		s.hub.SendToClient(client, "error", map[string]any{"code": errs.CodeInvalidParams, "message": "消息格式不正确"})
		return
	}
	reqCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch in.Type {
	case "ping":
		s.hub.SendToClient(client, "pong", map[string]any{"ts": time.Now().UnixMilli()})
	case "message.send":
		var req struct {
			ConversationID uint64 `json:"conversation_id"`
			SendMessageInput
		}
		if err := json.Unmarshal(in.Data, &req); err != nil || req.ConversationID == 0 {
			s.hub.SendToClient(client, "error", map[string]any{"code": errs.CodeInvalidParams, "message": "消息参数不正确"})
			return
		}
		// WS 通道等价于 REST 的 RequirePermission(chat, write)：只读用户不得经 WS 发消息
		if !s.hasChatPermission(client.userID, "write") {
			s.sendWSError(client, errs.ErrNoPermission, req.ClientMsgID)
			return
		}
		dto, err := s.SendMessage(reqCtx, client.userID, req.ConversationID, req.SendMessageInput)
		if err != nil {
			s.sendWSError(client, err, req.ClientMsgID)
			return
		}
		s.hub.SendToClient(client, "message.ack", map[string]any{
			"client_msg_id": req.ClientMsgID,
			"message":       dto,
		})
	case "read":
		var req struct {
			ConversationID uint64 `json:"conversation_id"`
			MessageID      uint64 `json:"message_id"`
		}
		if err := json.Unmarshal(in.Data, &req); err != nil || req.ConversationID == 0 {
			s.hub.SendToClient(client, "error", map[string]any{"code": errs.CodeInvalidParams, "message": "已读参数不正确"})
			return
		}
		if _, err := s.MarkRead(reqCtx, client.userID, req.ConversationID, req.MessageID); err != nil {
			s.sendWSError(client, err, "")
		}
	case "typing":
		var req struct {
			ConversationID uint64 `json:"conversation_id"`
			Typing         bool   `json:"typing"`
		}
		if err := json.Unmarshal(in.Data, &req); err != nil || req.ConversationID == 0 {
			return
		}
		if _, _, err := s.requireActiveMember(reqCtx, req.ConversationID, client.userID); err != nil {
			return
		}
		ids, err := s.store.Chat.ListActiveMemberIDs(reqCtx, req.ConversationID)
		if err != nil {
			return
		}
		s.hub.SendToUsers(withoutChatID(ids, client.userID), "typing", map[string]any{
			"conversation_id": req.ConversationID,
			"user_id":         client.userID,
			"typing":          req.Typing,
		})
	default:
		s.hub.SendToClient(client, "error", map[string]any{"code": errs.CodeInvalidParams, "message": "未知的消息类型"})
	}
}

func (s *ChatService) sendWSError(client *ChatClient, err error, clientMsgID string) {
	code := errs.CodeInternal
	message := "内部错误"
	if appErr, ok := errs.As(err); ok {
		code = appErr.Code
		message = appErr.Message
	} else if err != nil {
		s.logger.Error("聊天 WS 处理失败", "error", err)
	}
	data := map[string]any{"code": code, "message": message}
	if clientMsgID != "" {
		data["client_msg_id"] = clientMsgID
	}
	s.hub.SendToClient(client, "error", data)
}

// ---------- 文件消息 ----------

func (s *ChatService) validateChatFileMessage(ctx context.Context, userID, fileID uint64) error {
	f, err := s.store.Files.FindByIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return validationError("只能发送自己网盘中的文件")
		}
		return err
	}
	if f.Kind != model.FileKindFile || f.ObjectKey == "" {
		return validationError("仅支持发送文件，不支持发送文件夹")
	}
	if f.TrashedParentID != nil {
		return validationError("回收站中的文件不能发送")
	}
	if s.files != nil {
		checker, err := s.files.privacyChecker(ctx, userID)
		if err != nil {
			return err
		}
		if checker != nil && checker.InSubtree(ctx, fileID) {
			return validationError("隐私空间中的文件不能发送到聊天")
		}
	}
	return nil
}

// VerifyChatFileSignature 校验聊天文件消息签名。
func (s *ChatService) VerifyChatFileSignature(userID, fileID uint64, sig string) bool {
	if s.signer == nil {
		return false
	}
	return s.signer.VerifyChatFile(userID, fileID, sig)
}

// PrepareChatFile 校验「当前用户仍是引用该文件的某会话有效成员」后，以发送者（文件所有者）身份解析下载信息；
// 文件被移入隐私空间 / 回收站 / 删除后由 PrepareDownload 自动拒绝。
func (s *ChatService) PrepareChatFile(ctx context.Context, viewerID, fileID uint64) (*DownloadInfo, string, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, "", err
	}
	ownerID, ok, err := s.store.Chat.FindFileMessageOwner(ctx, fileID, viewerID)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", forbiddenError("无权访问该聊天文件")
	}
	info, err := s.files.PrepareDownload(ctx, ownerID, fileID)
	if err != nil {
		return nil, "", err
	}
	kind := PreviewKindFor(info.File.Name, info.File.MimeType)
	return info, kind, nil
}

// ---------- 内部辅助 ----------

// requireActiveMember 校验会话存在且用户为有效成员。
func (s *ChatService) requireActiveMember(ctx context.Context, convID, userID uint64) (*model.Conversation, *model.ConversationMember, error) {
	conv, err := s.store.Chat.FindConversationByID(ctx, convID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, nil, errs.ErrChatNotFound
		}
		return nil, nil, err
	}
	member, err := s.store.Chat.FindMember(ctx, convID, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			// 非成员与不存在的会话统一返回「不是会话成员」，避免探测会话 ID 是否存在
			return nil, nil, errs.ErrChatNotMember
		}
		return nil, nil, err
	}
	if member.LeftAt != nil {
		return nil, nil, errs.ErrChatNotMember
	}
	return conv, member, nil
}

func (s *ChatService) findActiveUser(ctx context.Context, userID uint64) (*model.User, error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrChatTargetInvalid
		}
		return nil, err
	}
	if u.Status != model.UserStatusActive {
		return nil, errs.WithMessage(errs.ErrChatTargetInvalid, "目标用户不存在或已被禁用")
	}
	return u, nil
}

func (s *ChatService) pushConversationUpdated(ctx context.Context, convID uint64, userIDs []uint64) {
	conv, err := s.store.Chat.FindConversationByID(ctx, convID)
	if err != nil {
		return
	}
	b := s.newMessageBuilder(ctx)
	seen := make(map[uint64]struct{}, len(userIDs))
	for _, uid := range userIDs {
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		dto, err := s.buildConversationDTO(ctx, uid, conv, b)
		if err != nil {
			continue
		}
		s.hub.SendToUser(uid, "conversation.updated", map[string]any{"conversation": dto})
	}
}

func (s *ChatService) buildConversationDTO(ctx context.Context, viewerID uint64, conv *model.Conversation, b *chatMessageBuilder) (*ChatConversationDTO, error) {
	members, err := s.store.Chat.ListMembers(ctx, conv.ID, true)
	if err != nil {
		return nil, err
	}
	dto := &ChatConversationDTO{
		ID:            conv.ID,
		Type:          conv.Type,
		Name:          conv.Name,
		OwnerID:       conv.OwnerID,
		Members:       make([]ChatMemberDTO, 0, len(members)),
		MemberCount:   len(members),
		LastMessageID: conv.LastMessageID,
		LastMessageAt: conv.LastMessageAt,
		CreatedAt:     conv.CreatedAt,
		UpdatedAt:     conv.UpdatedAt,
	}
	for _, m := range members {
		u := b.user(m.UserID)
		memberDTO := ChatMemberDTO{
			UserID:   m.UserID,
			Role:     m.Role,
			JoinedAt: m.JoinedAt,
		}
		if u != nil {
			memberDTO.Username = u.Username
			memberDTO.Nickname = u.Nickname
			memberDTO.DisplayName = chatDisplayName(u)
			memberDTO.Avatar = avatarURL(u)
		} else {
			memberDTO.DisplayName = "已注销用户"
		}
		dto.Members = append(dto.Members, memberDTO)
		if m.UserID == viewerID {
			dto.LastReadMessageID = m.LastReadMessageID
			dto.Muted = m.Muted
			dto.MyRole = m.Role
		}
		if conv.Type == model.ChatConversationDM && m.UserID != viewerID {
			dto.Name = memberDTO.DisplayName
			dto.Avatar = memberDTO.Avatar
		}
	}
	if conv.Type == model.ChatConversationDM && dto.Name == "" {
		dto.Name = "私聊"
	}
	if viewerID != 0 {
		if dto.LastMessageID > dto.LastReadMessageID {
			unread, err := s.store.Chat.CountUnread(ctx, conv.ID, viewerID, dto.LastReadMessageID)
			if err != nil {
				return nil, err
			}
			dto.UnreadCount = int(unread)
		}
		if conv.LastMessageID > 0 {
			if lastMsg, err := s.store.Chat.FindMessageByID(ctx, conv.LastMessageID); err == nil {
				if msgDTO, err := b.build(lastMsg, viewerID); err == nil {
					dto.LastMessage = msgDTO
				}
			}
		}
	}
	return dto, nil
}

// chatMessageBuilder 在一次 DTO 构建过程中缓存用户与文件元数据，避免 N+1 查询。
type chatMessageBuilder struct {
	s     *ChatService
	ctx   context.Context
	users map[uint64]*model.User
	files map[uint64]*chatFileMeta
}

type chatFileMeta struct {
	file    *model.File
	valid   bool
	kind    string
	missing bool
}

func (s *ChatService) newMessageBuilder(ctx context.Context) *chatMessageBuilder {
	return &chatMessageBuilder{
		s:     s,
		ctx:   ctx,
		users: make(map[uint64]*model.User),
		files: make(map[uint64]*chatFileMeta),
	}
}

func (b *chatMessageBuilder) user(userID uint64) *model.User {
	if u, ok := b.users[userID]; ok {
		return u
	}
	u, err := b.s.store.Users.FindByID(b.ctx, userID)
	if err != nil {
		b.users[userID] = nil
		return nil
	}
	b.users[userID] = u
	return u
}

func (b *chatMessageBuilder) fileMeta(fileID uint64) *chatFileMeta {
	if m, ok := b.files[fileID]; ok {
		return m
	}
	f, err := b.s.store.Files.FindByIDUnscoped(b.ctx, fileID)
	if err != nil {
		meta := &chatFileMeta{missing: true}
		b.files[fileID] = meta
		return meta
	}
	meta := &chatFileMeta{file: f}
	if !f.DeletedAt.Valid && f.TrashedParentID == nil && f.Kind == model.FileKindFile && f.ObjectKey != "" {
		meta.valid = true
		meta.kind = PreviewKindFor(f.Name, f.MimeType)
	}
	b.files[fileID] = meta
	return meta
}

func (b *chatMessageBuilder) build(m *model.Message, viewerID uint64) (*ChatMessageDTO, error) {
	dto := &ChatMessageDTO{
		ID:             m.ID,
		ConversationID: m.ConversationID,
		SenderID:       m.SenderID,
		Type:           m.Type,
		CreatedAt:      m.CreatedAt,
		EditedAt:       m.EditedAt,
	}
	if m.Content != nil {
		dto.Content = *m.Content
	}
	if m.ReplyToID != nil {
		dto.ReplyToID = *m.ReplyToID
	}
	if m.ClientMsgID != nil {
		dto.ClientMsgID = *m.ClientMsgID
	}
	if sender := b.user(m.SenderID); sender != nil {
		dto.SenderName = chatDisplayName(sender)
		dto.SenderAvatar = avatarURL(sender)
	} else {
		dto.SenderName = "已注销用户"
	}
	if m.Type == model.ChatMessageTypeFile && m.FileID != nil {
		meta := b.fileMeta(*m.FileID)
		fileDTO := &ChatFileDTO{ID: *m.FileID, Name: "文件已失效", Available: false}
		if meta.file != nil {
			fileDTO.Name = meta.file.Name
			fileDTO.Size = meta.file.Size
			fileDTO.MimeType = meta.file.MimeType
		}
		if meta.valid && meta.file != nil {
			fileDTO.Available = true
			fileDTO.Kind = meta.kind
			fileDTO.IsImage = meta.kind == PreviewKindImage
			if b.s.signer != nil && viewerID != 0 {
				sig := b.s.signer.SignChatFile(viewerID, *m.FileID)
				fileDTO.URL = fmt.Sprintf("/api/v1/chat/files/%d?uid=%d&sig=%s", *m.FileID, viewerID, url.QueryEscape(sig))
			}
		}
		dto.File = fileDTO
	}
	return dto, nil
}

func chatDisplayName(u *model.User) string {
	if u == nil {
		return "已注销用户"
	}
	if strings.TrimSpace(u.Nickname) != "" {
		return u.Nickname
	}
	return u.Username
}

func chatUserDTO(u *model.User) ChatUserDTO {
	return ChatUserDTO{
		ID:          u.ID,
		Username:    u.Username,
		Nickname:    u.Nickname,
		DisplayName: chatDisplayName(u),
		Avatar:      avatarURL(u),
	}
}

func chatPairKey(a, b uint64) string {
	if a > b {
		a, b = b, a
	}
	return fmt.Sprintf("%d:%d", a, b)
}

func dedupeChatIDs(ids []uint64, exclude uint64) []uint64 {
	out := make([]uint64, 0, len(ids))
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 || id == exclude {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func withoutChatID(ids []uint64, exclude uint64) []uint64 {
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id != exclude {
			out = append(out, id)
		}
	}
	return out
}

// ---------- 简单令牌桶限流（每用户一条消息速率） ----------

type chatRateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[uint64]*chatBucket
}

type chatBucket struct {
	tokens float64
	last   time.Time
}

func newChatRateLimiter(qps float64) *chatRateLimiter {
	if qps <= 0 {
		qps = chatDefaultSendRateQPS
	}
	return &chatRateLimiter{
		rate:    qps,
		burst:   qps,
		buckets: make(map[uint64]*chatBucket),
	}
}

func (l *chatRateLimiter) Allow(userID uint64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[userID]
	if !ok {
		l.buckets[userID] = &chatBucket{tokens: l.burst - 1, last: now}
		return true
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens -= 1
	return true
}
