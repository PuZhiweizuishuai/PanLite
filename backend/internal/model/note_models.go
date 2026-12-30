package model

import (
	"time"

	"gorm.io/gorm"
)

// Note Markdown 便签（docs/03 §3.10）。
// content 为 Markdown 原文（数据库列类型为 LONGTEXT，支持长文本）；
// content_plain 为去除 Markdown 语法后的纯文本，用于列表摘要与关键词搜索。
type Note struct {
	ID           uint64         `gorm:"column:id;primaryKey"`
	UserID       uint64         `gorm:"column:user_id"`
	Title        string         `gorm:"column:title;size:255"`
	Content      string         `gorm:"column:content"`
	ContentPlain string         `gorm:"column:content_plain"`
	Pinned       bool           `gorm:"column:pinned"`
	Color        string         `gorm:"column:color;size:16"`
	DeletedAt    gorm.DeletedAt `gorm:"column:deleted_at;index"`
	CreatedAt    time.Time      `gorm:"column:created_at"`
	UpdatedAt    time.Time      `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Note) TableName() string { return "notes" }

// NoteTag 便签与标签的多对多绑定（docs/03 §3.7 note_tags）。
type NoteTag struct {
	NoteID    uint64    `gorm:"column:note_id;primaryKey"`
	TagID     uint64    `gorm:"column:tag_id;primaryKey"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName 指定表名。
func (NoteTag) TableName() string { return "note_tags" }
