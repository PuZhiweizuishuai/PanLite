package model

import "time"

// PrivacyFolder 隐私空间门禁记录（docs/03 §3.8）。
// 仅访问门禁：文件仍是明文原始字节，不包含任何加密字段。
type PrivacyFolder struct {
	ID               uint64     `gorm:"column:id;primaryKey"`
	FileID           uint64     `gorm:"column:file_id"`
	UserID           uint64     `gorm:"column:user_id"`
	PasswordVerifier string     `gorm:"column:password_verifier;size:255"`
	KDFParams        string     `gorm:"column:kdf_params"`
	AutoLockMinutes  int        `gorm:"column:auto_lock_minutes"`
	FailedAttempts   int        `gorm:"column:failed_attempts"`
	LockedUntil      *time.Time `gorm:"column:locked_until"`
	TokenVersion     int        `gorm:"column:token_version"`
	CreatedAt        time.Time  `gorm:"column:created_at"`
	UpdatedAt        time.Time  `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (PrivacyFolder) TableName() string { return "privacy_folders" }

// 存储策略驱动类型（docs/03 §3.4 / docs/06）。
const (
	DriverLocal    = "local"
	DriverS3       = "s3"
	DriverOpenList = "openlist"
	DriverWebDAV   = "webdav"
)

// 存储传输模式。
const (
	TransferProxy    = "proxy"
	TransferDirect   = "direct"
	TransferRedirect = "redirect"
)
