package repository

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// ChatMessageQuery 是聊天消息搜索 / 筛选（历史查询）的仓储层条件。
// ConversationID>0 限定单个会话；否则按 ViewerID 限定为其当前参与的全部会话（全局搜索）。
// 所有文本条件均为空时等价于「按 id 倒序分页浏览历史」。
type ChatMessageQuery struct {
	ConversationID uint64
	ViewerID       uint64
	Keyword        string // 关键词：匹配消息内容或文件名（不区分大小写，已去首尾空白）
	Filename       string // 文件名关键词：仅在文件消息中匹配文件名
	SenderID       uint64
	Type           string // text / file；空表示全部
	FileID         uint64
	From           *time.Time // created_at >= From
	To             *time.Time // created_at <= To
	BeforeID       uint64     // 游标：仅返回 id < BeforeID 的消息（按 id 倒序翻页）
	Limit          int
}

// escapeLikePattern 将关键词转为 LIKE 模糊匹配模式，使用 '!' 作为转义符
// （SQLite / MySQL / PostgreSQL 通用，避免 MySQL 对反斜杠字符串字面量的特殊处理）。
func escapeLikePattern(keyword string) string {
	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(keyword))
	return "%" + escaped + "%"
}

// ChatRepository 是聊天（conversations / conversation_members / messages）的数据访问层。
type ChatRepository struct {
	db *gorm.DB
}

// CreateConversation 新增会话。
func (r *ChatRepository) CreateConversation(ctx context.Context, c *model.Conversation) error {
	return r.db.WithContext(ctx).Create(c).Error
}

// FindConversationByID 按主键查询会话。
func (r *ChatRepository) FindConversationByID(ctx context.Context, id uint64) (*model.Conversation, error) {
	var c model.Conversation
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// FindDMByPairKey 按 pair_key 查询单聊会话（不存在返回 gorm.ErrRecordNotFound）。
func (r *ChatRepository) FindDMByPairKey(ctx context.Context, pairKey string) (*model.Conversation, error) {
	var c model.Conversation
	if err := r.db.WithContext(ctx).Where("type = ? AND pair_key = ?", model.ChatConversationDM, pairKey).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateConversationFields 局部更新会话字段。
func (r *ChatRepository) UpdateConversationFields(ctx context.Context, id uint64, fields map[string]any) error {
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.Conversation{}).Where("id = ?", id).Updates(fields).Error
}

// AddMember 新增或恢复会话成员（已存在时更新角色并清空 left_at，重新加入会话）。
func (r *ChatRepository) AddMember(ctx context.Context, m *model.ConversationMember) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "conversation_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"role", "left_at", "joined_at"}),
	}).Create(m).Error
}

// UpsertMemberRole 新增成员或恢复已退群成员（只更新角色与 left_at，不重置已读位置与首次加入时间）。
func (r *ChatRepository) UpsertMemberRole(ctx context.Context, convID, userID uint64, role string, joinedAt time.Time) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "conversation_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"role", "left_at"}),
	}).Create(&model.ConversationMember{
		ConversationID: convID,
		UserID:         userID,
		Role:           role,
		JoinedAt:       joinedAt,
	}).Error
}

// FindMember 查询会话成员（含已退群记录）。
func (r *ChatRepository) FindMember(ctx context.Context, convID, userID uint64) (*model.ConversationMember, error) {
	var m model.ConversationMember
	if err := r.db.WithContext(ctx).Where("conversation_id = ? AND user_id = ?", convID, userID).First(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

// ListMembers 查询会话成员（activeOnly=true 时仅未退群成员），按加入时间升序。
func (r *ChatRepository) ListMembers(ctx context.Context, convID uint64, activeOnly bool) ([]model.ConversationMember, error) {
	q := r.db.WithContext(ctx).Where("conversation_id = ?", convID)
	if activeOnly {
		q = q.Where("left_at IS NULL")
	}
	var list []model.ConversationMember
	if err := q.Order("joined_at ASC, user_id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// ListActiveMemberIDs 返回会话当前未退群的成员 ID 列表。
func (r *ChatRepository) ListActiveMemberIDs(ctx context.Context, convID uint64) ([]uint64, error) {
	var ids []uint64
	err := r.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND left_at IS NULL", convID).
		Pluck("user_id", &ids).Error
	return ids, err
}

// ListConversationsForUser 返回用户当前参与（未退群）的会话，按最近消息时间倒序。
func (r *ChatRepository) ListConversationsForUser(ctx context.Context, userID uint64) ([]model.Conversation, error) {
	var list []model.Conversation
	err := r.db.WithContext(ctx).Model(&model.Conversation{}).
		Joins("JOIN conversation_members cm ON cm.conversation_id = conversations.id").
		Where("cm.user_id = ? AND cm.left_at IS NULL", userID).
		Order("COALESCE(conversations.last_message_at, conversations.created_at) DESC, conversations.id DESC").
		Find(&list).Error
	return list, err
}

// UpdateMemberFields 局部更新会话成员字段。
func (r *ChatRepository) UpdateMemberFields(ctx context.Context, convID, userID uint64, fields map[string]any) error {
	return r.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		Updates(fields).Error
}

// AdvanceLastRead 推进成员已读位置（只前进不后退）。
func (r *ChatRepository) AdvanceLastRead(ctx context.Context, convID, userID, messageID uint64) error {
	return r.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ? AND last_read_message_id < ?", convID, userID, messageID).
		Update("last_read_message_id", messageID).Error
}

// MarkAllLeft 将会话全部成员标记为已退群（群主解散群聊）。
func (r *ChatRepository) MarkAllLeft(ctx context.Context, convID uint64, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND left_at IS NULL", convID).
		Updates(map[string]any{"left_at": at}).Error
}

// CountUnread 统计用户在某会话中未读消息数（排除自己发送的与已删除的）。
func (r *ChatRepository) CountUnread(ctx context.Context, convID, userID, lastReadID uint64) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Message{}).
		Where("conversation_id = ? AND id > ? AND sender_id <> ? AND deleted_at IS NULL", convID, lastReadID, userID).
		Count(&n).Error
	return n, err
}

// CreateMessage 新增消息（id 由数据库自增）。
func (r *ChatRepository) CreateMessage(ctx context.Context, m *model.Message) error {
	return r.db.WithContext(ctx).Create(m).Error
}

// FindMessageByID 按主键查询未删除消息。
func (r *ChatRepository) FindMessageByID(ctx context.Context, id uint64) (*model.Message, error) {
	var m model.Message
	if err := r.db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", id).First(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

// FindMessageByClientMsgID 按幂等键查询消息（同会话 + 同发送者 + client_msg_id）。
func (r *ChatRepository) FindMessageByClientMsgID(ctx context.Context, convID, senderID uint64, clientMsgID string) (*model.Message, error) {
	var m model.Message
	if err := r.db.WithContext(ctx).
		Where("conversation_id = ? AND sender_id = ? AND client_msg_id = ?", convID, senderID, clientMsgID).
		First(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

// ListMessagesAfter 返回 id > afterID 的未删除消息（升序，用于断线重连补齐）。
func (r *ChatRepository) ListMessagesAfter(ctx context.Context, convID, afterID uint64, limit int) ([]model.Message, error) {
	var list []model.Message
	err := r.db.WithContext(ctx).
		Where("conversation_id = ? AND id > ? AND deleted_at IS NULL", convID, afterID).
		Order("id ASC").Limit(limit).Find(&list).Error
	return list, err
}

// ListMessagesBefore 返回 id < beforeID（beforeID=0 时取最新）的未删除消息，按 id 倒序。
func (r *ChatRepository) ListMessagesBefore(ctx context.Context, convID, beforeID uint64, limit int) ([]model.Message, error) {
	q := r.db.WithContext(ctx).Where("conversation_id = ? AND deleted_at IS NULL", convID)
	if beforeID > 0 {
		q = q.Where("id < ?", beforeID)
	}
	var list []model.Message
	err := q.Order("id DESC").Limit(limit).Find(&list).Error
	return list, err
}

// CountMessagesBefore 统计 id < beforeID 的未删除消息数（用于判断是否还有更早历史）。
func (r *ChatRepository) CountMessagesBefore(ctx context.Context, convID, beforeID uint64) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Message{}).
		Where("conversation_id = ? AND id < ? AND deleted_at IS NULL", convID, beforeID).
		Count(&n).Error
	return n, err
}

// ListMessagesByIDs 批量查询消息（按 id 升序；返回未删除的）。
func (r *ChatRepository) ListMessagesByIDs(ctx context.Context, ids []uint64) ([]model.Message, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var list []model.Message
	err := r.db.WithContext(ctx).Where("id IN ? AND deleted_at IS NULL", ids).Order("id ASC").Find(&list).Error
	return list, err
}

// ListMessageContext 返回目标消息及前后各最多 limit 条未删除消息（按 id 升序，目标消息居中）。
// hasMoreBefore / hasMoreAfter 表示两个方向是否还有更早 / 更新的消息。
func (r *ChatRepository) ListMessageContext(ctx context.Context, convID, messageID uint64, limit int) (items []model.Message, hasMoreBefore, hasMoreAfter bool, err error) {
	if limit <= 0 {
		limit = 1
	}
	var target model.Message
	if err = r.db.WithContext(ctx).
		Where("id = ? AND conversation_id = ? AND deleted_at IS NULL", messageID, convID).
		First(&target).Error; err != nil {
		return nil, false, false, err
	}
	var before []model.Message
	if err = r.db.WithContext(ctx).
		Where("conversation_id = ? AND deleted_at IS NULL AND id < ?", convID, messageID).
		Order("id DESC").Limit(limit + 1).Find(&before).Error; err != nil {
		return nil, false, false, err
	}
	if len(before) > limit {
		hasMoreBefore = true
		before = before[:limit]
	}
	// 倒序翻转为升序
	for i, j := 0, len(before)-1; i < j; i, j = i+1, j-1 {
		before[i], before[j] = before[j], before[i]
	}
	var after []model.Message
	if err = r.db.WithContext(ctx).
		Where("conversation_id = ? AND deleted_at IS NULL AND id > ?", convID, messageID).
		Order("id ASC").Limit(limit + 1).Find(&after).Error; err != nil {
		return nil, false, false, err
	}
	if len(after) > limit {
		hasMoreAfter = true
		after = after[:limit]
	}
	items = make([]model.Message, 0, len(before)+1+len(after))
	items = append(items, before...)
	items = append(items, target)
	items = append(items, after...)
	return items, hasMoreBefore, hasMoreAfter, nil
}

// SearchMessages 按条件搜索 / 筛选未删除消息，按 id 倒序返回。
// 调用方负责完成会话成员校验与参数合法性校验；此处仍以 ViewerID 限定当前有效成员会话，
// 防止越权检索到已退出 / 非成员会话的内容。
func (r *ChatRepository) SearchMessages(ctx context.Context, q ChatMessageQuery) ([]model.Message, error) {
	qb := r.db.WithContext(ctx).Table("messages AS m")
	keyword := strings.ToLower(strings.TrimSpace(q.Keyword))
	filename := strings.ToLower(strings.TrimSpace(q.Filename))

	if q.ConversationID > 0 {
		qb = qb.Where("m.conversation_id = ?", q.ConversationID)
	}
	if q.ViewerID > 0 {
		// 仅检索当前用户仍为有效成员的会话（(conversation_id, user_id) 为主键，JOIN 不会产生重复行）
		qb = qb.Joins("JOIN conversation_members cm ON cm.conversation_id = m.conversation_id AND cm.user_id = ? AND cm.left_at IS NULL", q.ViewerID)
	}
	if keyword != "" || filename != "" {
		qb = qb.Joins("LEFT JOIN files f ON f.id = m.file_id")
	}
	qb = qb.Where("m.deleted_at IS NULL")
	if q.SenderID > 0 {
		qb = qb.Where("m.sender_id = ?", q.SenderID)
	}
	if q.Type != "" {
		qb = qb.Where("m.type = ?", q.Type)
	}
	if q.FileID > 0 {
		qb = qb.Where("m.file_id = ?", q.FileID)
	}
	if filename != "" {
		qb = qb.Where("m.file_id IS NOT NULL AND LOWER(COALESCE(f.name, '')) LIKE ? ESCAPE '!'", escapeLikePattern(filename))
	}
	if keyword != "" {
		pattern := escapeLikePattern(keyword)
		qb = qb.Where("(LOWER(COALESCE(m.content, '')) LIKE ? ESCAPE '!' OR (m.file_id IS NOT NULL AND LOWER(COALESCE(f.name, '')) LIKE ? ESCAPE '!'))", pattern, pattern)
	}
	if q.From != nil {
		qb = qb.Where("m.created_at >= ?", *q.From)
	}
	if q.To != nil {
		qb = qb.Where("m.created_at <= ?", *q.To)
	}
	if q.BeforeID > 0 {
		qb = qb.Where("m.id < ?", q.BeforeID)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 30
	}
	var list []model.Message
	if err := qb.Select("m.*").Order("m.id DESC").Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// FindFileMessageOwner 判断 fileID 是否被某会话引用且 userID 仍为该会话有效成员；
// 返回发送者（文件所有者）ID，用于校验下载权限。
func (r *ChatRepository) FindFileMessageOwner(ctx context.Context, fileID, userID uint64) (uint64, bool, error) {
	type row struct {
		SenderID uint64
	}
	var out row
	err := r.db.WithContext(ctx).
		Table("messages").
		Select("messages.sender_id AS sender_id").
		Joins("JOIN conversation_members cm ON cm.conversation_id = messages.conversation_id").
		Where("messages.file_id = ? AND messages.deleted_at IS NULL AND cm.user_id = ? AND cm.left_at IS NULL", fileID, userID).
		Order("messages.id DESC").
		Limit(1).
		Scan(&out).Error
	if err != nil {
		return 0, false, err
	}
	return out.SenderID, out.SenderID != 0, nil
}

// ListActiveUsers 查询可发起聊天的活跃用户（排除自己），按用户名 / 昵称模糊匹配。
func (r *ChatRepository) ListActiveUsers(ctx context.Context, excludeID uint64, keyword string, limit int) ([]model.User, error) {
	q := r.db.WithContext(ctx).Model(&model.User{}).
		Where("status = ? AND id <> ?", model.UserStatusActive, excludeID)
	if kw := strings.ToLower(strings.TrimSpace(keyword)); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("(LOWER(username) LIKE ? OR LOWER(nickname) LIKE ?)", like, like)
	}
	var list []model.User
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	err := q.Order("id ASC").Limit(limit).Find(&list).Error
	return list, err
}
