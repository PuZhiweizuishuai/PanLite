package model

import "time"

// Tag 用户级标签（docs/03 §3.7），名称 + 颜色，同一用户下唯一。
type Tag struct {
	ID        uint64    `gorm:"column:id;primaryKey"`
	UserID    uint64    `gorm:"column:user_id"`
	Name      string    `gorm:"column:name;size:64"`
	Color     string    `gorm:"column:color;size:16"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Tag) TableName() string { return "tags" }

// FileTag 文件与标签的多对多绑定（docs/03 §3.7）。
type FileTag struct {
	FileID    uint64    `gorm:"column:file_id;primaryKey"`
	TagID     uint64    `gorm:"column:tag_id;primaryKey"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName 指定表名。
func (FileTag) TableName() string { return "file_tags" }
