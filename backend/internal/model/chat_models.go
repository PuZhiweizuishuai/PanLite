package model

import "time"

// 会话类型（conversations.type）。
const (
	ChatConversationDM    = "dm"    // 单聊：成员恰为 2 人，pair_key 唯一防重复建会话
	ChatConversationGroup = "group" // 群聊
)

// 会话成员角色（conversation_members.role）。
const (
	ChatMemberRoleOwner  = "owner"
	ChatMemberRoleAdmin  = "admin"
	ChatMemberRoleMember = "member"
)

// 消息类型（messages.type）。
const (
	ChatMessageTypeText   = "text"
	ChatMessageTypeFile   = "file"
	ChatMessageTypeSystem = "system"
)

// Conversation 聊天会话（docs/03 §3.11 聊天）。
// dm 单聊通过 pair_key = "minUid:maxUid" 的唯一索引保证同一对用户只有一个会话；
// last_message_id / last_message_at 为列表排序与摘要冗余字段（消息落库时同步更新）。
type Conversation struct {
	ID            uint64     `gorm:"column:id;primaryKey"`
	Type          string     `gorm:"column:type;size:16"`
	Name          string     `gorm:"column:name;size:128"`
	OwnerID       uint64     `gorm:"column:owner_id"`
	PairKey       *string    `gorm:"column:pair_key;size:64"`
	LastMessageID uint64     `gorm:"column:last_message_id"`
	LastMessageAt *time.Time `gorm:"column:last_message_at"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Conversation) TableName() string { return "conversations" }

// ConversationMember 会话成员（conversation_members）。
// left_at 非空表示已退群 / 被移除：历史消息仍可追溯，但不再接收新消息与出现在会话列表。
type ConversationMember struct {
	ConversationID    uint64     `gorm:"column:conversation_id;primaryKey"`
	UserID            uint64     `gorm:"column:user_id;primaryKey"`
	Role              string     `gorm:"column:role;size:16"`
	LastReadMessageID uint64     `gorm:"column:last_read_message_id"`
	Muted             bool       `gorm:"column:muted"`
	JoinedAt          time.Time  `gorm:"column:joined_at"`
	LeftAt            *time.Time `gorm:"column:left_at"`
}

// TableName 指定表名。
func (ConversationMember) TableName() string { return "conversation_members" }

// Message 聊天消息（messages）。
// id 自增即会话内排序 seq；client_msg_id 为客户端幂等键（同会话同发送者维度唯一）。
// deleted_at 非空表示已撤回 / 删除（内容不再返回）。
type Message struct {
	ID             uint64     `gorm:"column:id;primaryKey"`
	ConversationID uint64     `gorm:"column:conversation_id"`
	SenderID       uint64     `gorm:"column:sender_id"`
	Type           string     `gorm:"column:type;size:16"`
	Content        *string    `gorm:"column:content"`
	FileID         *uint64    `gorm:"column:file_id"`
	ReplyToID      *uint64    `gorm:"column:reply_to_id"`
	CallID         *uint64    `gorm:"column:call_id"`
	ClientMsgID    *string    `gorm:"column:client_msg_id;size:64"`
	CreatedAt      time.Time  `gorm:"column:created_at"`
	EditedAt       *time.Time `gorm:"column:edited_at"`
	DeletedAt      *time.Time `gorm:"column:deleted_at"`
}

// TableName 指定表名。
func (Message) TableName() string { return "messages" }
