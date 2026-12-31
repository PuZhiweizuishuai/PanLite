// Package model 定义数据库表模型（docs/03）与跨层复用的数据结构。
package model

import (
	"time"

	"gorm.io/gorm"
)

// 用户状态。
const (
	UserStatusActive   = "active"
	UserStatusDisabled = "disabled"
)

// 主题 / 语言 / 默认视图偏好取值。
const (
	ThemeLight  = "light"
	ThemeDark   = "dark"
	ThemeSystem = "system"

	LanguageZhCN = "zh-CN"
	LanguageEn   = "en"

	ViewList = "list"
	ViewGrid = "grid"
)

// 内置角色名称（docs/01 §3）。
const (
	RoleSuperAdmin = "super_admin"
	RoleAdmin      = "admin"
	RoleUser       = "user"
	RoleGuest      = "guest"
)

// User 用户表（docs/03 §3.1）。
type User struct {
	ID                  uint64         `gorm:"column:id;primaryKey"`
	Username            string         `gorm:"column:username;size:64"`
	Email               *string        `gorm:"column:email;size:255"`
	PasswordHash        string         `gorm:"column:password_hash;size:255"`
	Nickname            string         `gorm:"column:nickname;size:64"`
	Avatar              string         `gorm:"column:avatar;size:512"`
	Bio                 string         `gorm:"column:bio;size:500"`
	Status              string         `gorm:"column:status;size:16"`
	DefaultPolicyID     uint64         `gorm:"column:default_policy_id"`
	Language            string         `gorm:"column:language;size:16"`
	Theme               string         `gorm:"column:theme;size:16"`
	DefaultView         string         `gorm:"column:default_view;size:16"`
	EmailVerifiedAt     *time.Time     `gorm:"column:email_verified_at"`
	MustChangePassword  bool           `gorm:"column:must_change_password"`
	TOTPSecret          *string        `gorm:"column:totp_secret;size:255"`
	TOTPEnabled         bool           `gorm:"column:totp_enabled"`
	Email2FAEnabled     bool           `gorm:"column:email_2fa_enabled"`
	WebDAVEnabled       bool           `gorm:"column:webdav_enabled"`
	LastLoginAt         *time.Time     `gorm:"column:last_login_at"`
	LastLoginIP         string         `gorm:"column:last_login_ip;size:64"`
	LastLoginIPLocation string         `gorm:"column:last_login_ip_location;size:128"`
	CreatedAt           time.Time      `gorm:"column:created_at"`
	UpdatedAt           time.Time      `gorm:"column:updated_at"`
	DeletedAt           gorm.DeletedAt `gorm:"column:deleted_at"`
}

// TableName 指定表名。
func (User) TableName() string { return "users" }

// WebDAVCredential WebDAV 设备凭据表（docs/03）：每台设备一个独立应用密码（仅存哈希），
// 与账号登录密码解耦，可单独吊销；记录最近使用时间 / IP / 设备信息用于管理页展示。
type WebDAVCredential struct {
	ID             uint64     `gorm:"column:id;primaryKey"`
	UserID         uint64     `gorm:"column:user_id"`
	Name           string     `gorm:"column:name;size:64"`
	PasswordHash   string     `gorm:"column:password_hash;size:255"`
	LastUsedAt     *time.Time `gorm:"column:last_used_at"`
	LastIP         string     `gorm:"column:last_ip;size:64"`
	LastIPLocation string     `gorm:"column:last_ip_location;size:128"`
	LastUserAgent  string     `gorm:"column:last_user_agent;size:255"`
	CreatedAt      time.Time  `gorm:"column:created_at"`
	UpdatedAt      time.Time  `gorm:"column:updated_at"`
	RevokedAt      *time.Time `gorm:"column:revoked_at"`
}

// TableName 指定表名。
func (WebDAVCredential) TableName() string { return "webdav_credentials" }

// Role 角色表（docs/03 §3.2）。
type Role struct {
	ID          uint64    `gorm:"column:id;primaryKey"`
	Name        string    `gorm:"column:name;size:32"`
	DisplayName string    `gorm:"column:display_name;size:64"`
	Description string    `gorm:"column:description;size:255"`
	IsBuiltin   bool      `gorm:"column:is_builtin"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Role) TableName() string { return "roles" }

// UserRole 用户-角色关联表（联合主键）。
type UserRole struct {
	UserID uint64 `gorm:"column:user_id;primaryKey"`
	RoleID uint64 `gorm:"column:role_id;primaryKey"`
}

// TableName 指定表名。
func (UserRole) TableName() string { return "user_roles" }

// StoragePolicy 存储策略表（docs/03 §3.4）。
type StoragePolicy struct {
	ID uint64 `gorm:"column:id;primaryKey"`
	// OwnerID 为 0 表示管理员配置的全局策略；>0 表示用户个人配置的存储（仅 s3 / openlist）。
	OwnerID      uint64 `gorm:"column:owner_id"`
	Name         string `gorm:"column:name;size:64"`
	Driver       string `gorm:"column:driver;size:16"`
	Config       string `gorm:"column:config"`
	RootPath     string `gorm:"column:root_path;size:512"`
	TransferMode string `gorm:"column:transfer_mode;size:16"`
	MaxFileSize  int64  `gorm:"column:max_file_size"`
	ChunkSize    int64  `gorm:"column:chunk_size"`
	Status       string `gorm:"column:status;size:16"`
	IsDefault    bool   `gorm:"column:is_default"`
	// Priority 是系统级存储池的分配顺序（数字越小越优先，默认 0；仅 owner_id=0 全局策略使用）。
	Priority  int       `gorm:"column:priority"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (StoragePolicy) TableName() string { return "storage_policies" }

// 存储策略状态。
const (
	PolicyStatusActive   = "active"
	PolicyStatusDisabled = "disabled"
)

// UserQuota 用户配额表（docs/03 §3.5）：按「用户 × 策略」记录配额与已用。
type UserQuota struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	UserID     uint64    `gorm:"column:user_id"`
	PolicyID   uint64    `gorm:"column:policy_id"`
	QuotaBytes int64     `gorm:"column:quota_bytes"`
	UsedBytes  int64     `gorm:"column:used_bytes"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (UserQuota) TableName() string { return "user_quotas" }

// RefreshToken 刷新令牌表（docs/03 §3.13）：只存哈希，按 family 轮换与整族吊销。
type RefreshToken struct {
	ID         uint64     `gorm:"column:id;primaryKey"`
	UserID     uint64     `gorm:"column:user_id"`
	TokenHash  string     `gorm:"column:token_hash;size:64"`
	FamilyID   string     `gorm:"column:family_id;size:36"`
	ExpiresAt  time.Time  `gorm:"column:expires_at"`
	RevokedAt  *time.Time `gorm:"column:revoked_at"`
	UserAgent  string     `gorm:"column:user_agent;size:255"`
	IP         string     `gorm:"column:ip;size:64"`
	IPLocation string     `gorm:"column:ip_location;size:128"`
	CreatedAt  time.Time  `gorm:"column:created_at"`
	LastUsedAt *time.Time `gorm:"column:last_used_at"`
}

// TableName 指定表名。
func (RefreshToken) TableName() string { return "refresh_tokens" }

// LoginLog 登录日志（docs/03 §3.14）。
type LoginLog struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	UserID     *uint64   `gorm:"column:user_id"`
	Username   string    `gorm:"column:username;size:64"`
	IP         string    `gorm:"column:ip;size:64"`
	IPLocation string    `gorm:"column:ip_location;size:128"`
	UA         string    `gorm:"column:ua;size:255"`
	Success    bool      `gorm:"column:success"`
	Reason     string    `gorm:"column:reason;size:128"`
	CreatedAt  time.Time `gorm:"column:created_at"`
}

// TableName 指定表名。
func (LoginLog) TableName() string { return "login_logs" }

// AuditLog 审计日志（docs/03 §3.14）。
type AuditLog struct {
	ID           uint64    `gorm:"column:id;primaryKey"`
	UserID       uint64    `gorm:"column:user_id"`
	Action       string    `gorm:"column:action;size:64"`
	ResourceType string    `gorm:"column:resource_type;size:32"`
	ResourceID   uint64    `gorm:"column:resource_id"`
	IP           string    `gorm:"column:ip;size:64"`
	IPLocation   string    `gorm:"column:ip_location;size:128"`
	UA           string    `gorm:"column:ua;size:255"`
	Detail       *string   `gorm:"column:detail"`
	CreatedAt    time.Time `gorm:"column:created_at"`
}

// TableName 指定表名。
func (AuditLog) TableName() string { return "audit_logs" }

// Setting 系统设置表（docs/03 §3.14）。
type Setting struct {
	Key       string    `gorm:"column:key;primaryKey;size:64"`
	Value     string    `gorm:"column:value"`
	Group     string    `gorm:"column:group;size:32"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Setting) TableName() string { return "settings" }

// 常用设置键。
// SettingVditorCDN 为 Vditor 运行时资源加载地址：默认 "/vditor"（本地自托管），
// 也可配置为线上 CDN（如 https://unpkg.com/vditor@4.0.1），热生效。
const (
	SettingSiteName       = "site.name"
	SettingSiteLogo       = "site.logo"
	SettingVditorCDN      = "site.vditor_cdn"
	SettingDefaultQuota   = "quota.default_bytes"
	SettingTrashRetention = "trash.retention_days"
	SettingPasswordMinLen = "security.password_min_length"
	// SettingThumbnailEnabled 是否为新上传的图片生成缩略图（默认关闭）。
	SettingThumbnailEnabled = "storage.thumbnail_enabled"
	// SettingStorageAllocation 系统级存储池分配策略（fill_first 顺序填充 / most_available 剩余空间优先）。
	SettingStorageAllocation = "storage.allocation_strategy"
	// SettingChatEnabled 即时聊天功能总开关（仅超级管理员可在管理后台修改，热生效）。
	SettingChatEnabled = "chat.enabled"
	// SettingShareDirectEnabled 直链分享功能总开关（默认关闭，由管理员在管理后台开启，热生效）。
	SettingShareDirectEnabled = "share.direct_enabled"
)

// 系统级存储池分配策略取值。
const (
	// AllocationFillFirst 顺序填充（默认）：按优先级依次写入，当前存储池满了后切换到下一个。
	AllocationFillFirst = "fill_first"
	// AllocationMostAvailable 剩余空间优先：每次选择当前剩余可用空间最多的存储池。
	AllocationMostAvailable = "most_available"
)
