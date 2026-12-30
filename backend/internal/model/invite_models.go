package model

import "time"

// 邀请码状态。
const (
	InviteCodeStatusUnused = "unused"
	InviteCodeStatusUsed   = "used"
)

// InviteCode 邀请码表（独立于 settings，一码一用）。
// 新生成的邀请码为 UUID；使用后记录使用人、使用时间与来源 IP，保留历史记录。
type InviteCode struct {
	ID             uint64     `gorm:"column:id;primaryKey"`
	Code           string     `gorm:"column:code;size:64"`
	Status         string     `gorm:"column:status;size:16"`
	CreatedBy      uint64     `gorm:"column:created_by"`
	UsedBy         *uint64    `gorm:"column:used_by"`
	UsedAt         *time.Time `gorm:"column:used_at"`
	UsedIP         string     `gorm:"column:used_ip;size:64"`
	UsedIPLocation string     `gorm:"column:used_ip_location;size:128"`
	Note           string     `gorm:"column:note;size:255"`
	CreatedAt      time.Time  `gorm:"column:created_at"`
	UpdatedAt      time.Time  `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (InviteCode) TableName() string { return "invite_codes" }
