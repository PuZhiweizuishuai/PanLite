package model

import "time"

// 分享类型（shares.kind）。
const (
	ShareKindPublic   = "public"
	ShareKindInternal = "internal"
	// ShareKindDirect 直链分享（对象存储风格）：访问直链地址直接返回文件内容，无落地页。
	ShareKindDirect = "direct"
)

// 分享状态（shares.status）。
const (
	ShareStatusActive  = "active"
	ShareStatusRevoked = "revoked"
)

// 分享目标类型（share_targets.target_type）。
const (
	ShareTargetUser = "user"
	ShareTargetRole = "role"
)

// 分享目标权限（share_targets.permission）。
const (
	SharePermissionView = "view"
	SharePermissionEdit = "edit"
)

// 分享访问动作（share_access_logs.action）。
const (
	ShareActionView     = "view"
	ShareActionDownload = "download"
	ShareActionUnlock   = "unlock"
	// ShareActionDirect 直链访问（对象存储风格直链接口每次成功响应记录一次）。
	ShareActionDirect = "direct"
)

// Share 分享记录（docs/03 §3.9）。
// kind=public 为公开链接分享；kind=internal 为内部分享（目标见 share_targets）；
// kind=direct 为直链分享（仅单文件，需独立权限 share:direct 且管理后台开启）。
type Share struct {
	ID            uint64     `gorm:"column:id;primaryKey"`
	Token         string     `gorm:"column:token;size:32"`
	UserID        uint64     `gorm:"column:user_id"`
	FileID        uint64     `gorm:"column:file_id"`
	Kind          string     `gorm:"column:kind;size:16"`
	PasswordHash  *string    `gorm:"column:password_hash;size:255"`
	ExpiresAt     *time.Time `gorm:"column:expires_at"`
	MaxDownloads  int        `gorm:"column:max_downloads"`
	DownloadCount int        `gorm:"column:download_count"`
	ViewCount     int        `gorm:"column:view_count"`
	AllowPreview  bool       `gorm:"column:allow_preview"`
	AllowDownload bool       `gorm:"column:allow_download"`
	Status        string     `gorm:"column:status;size:16"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Share) TableName() string { return "shares" }

// ShareTarget 内部分享目标（用户 / 角色 + 权限，docs/03 §3.9）。
type ShareTarget struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	ShareID    uint64    `gorm:"column:share_id"`
	TargetType string    `gorm:"column:target_type;size:16"`
	TargetID   uint64    `gorm:"column:target_id"`
	Permission string    `gorm:"column:permission;size:16"`
	CreatedAt  time.Time `gorm:"column:created_at"`
}

// TableName 指定表名。
func (ShareTarget) TableName() string { return "share_targets" }

// ShareAccessLog 分享访问审计（docs/03 §3.9）。
type ShareAccessLog struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	ShareID    uint64    `gorm:"column:share_id"`
	IP         string    `gorm:"column:ip;size:64"`
	IPLocation string    `gorm:"column:ip_location;size:128"`
	UA         string    `gorm:"column:ua;size:255"`
	Action     string    `gorm:"column:action;size:16"`
	CreatedAt  time.Time `gorm:"column:created_at"`
}

// TableName 指定表名。
func (ShareAccessLog) TableName() string { return "share_access_logs" }
