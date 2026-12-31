package model

import (
	"time"

	"gorm.io/gorm"
)

// 文件节点类型（files.kind）。
const (
	FileKindDir  = "dir"
	FileKindFile = "file"
)

// 上传会话状态（upload_sessions.status）。
const (
	UploadStatusInit      = "init"
	UploadStatusUploading = "uploading"
	UploadStatusMerging   = "merging"
	UploadStatusDone      = "done"
	UploadStatusExpired   = "expired"
	UploadStatusFailed    = "failed"
)

// 后台任务状态（tasks.status）。
const (
	TaskStatusPending = "pending"
	TaskStatusRunning = "running"
	TaskStatusDone    = "done"
	TaskStatusFailed  = "failed"
)

// 后台任务类型（tasks.type，docs/03 §3.12；新增 thumbnail 异步生成缩略图，
// purge_history 按保留期清理审计日志与已结束任务记录）。
const (
	TaskTypeZip            = "zip"
	TaskTypePurgeTrash     = "purge_trash"
	TaskTypeCleanUploads   = "clean_uploads"
	TaskTypeMigrate        = "migrate"
	TaskTypeRecomputeQuota = "recompute_quota"
	TaskTypeThumbnail      = "thumbnail"
	TaskTypePurgeHistory   = "purge_history"
)

// 文件缩略图 / 封面状态（files.thumbnail_status）。
// 空串表示无缩略图需求；pending 表示已入队等待后台生成；ready 表示缩略图就绪；failed 表示生成失败。
const (
	ThumbnailStatusNone    = ""
	ThumbnailStatusPending = "pending"
	ThumbnailStatusReady   = "ready"
	ThumbnailStatusFailed  = "failed"
)

// File 虚拟文件系统节点（docs/03 §3.6）。
// 目录无物理对象（kind=dir）；文件通过 object_key / sha256 指向内容寻址对象。
// parent_id = 0 表示根目录；deleted_at 非空表示在回收站中。
type File struct {
	ID        uint64  `gorm:"column:id;primaryKey"`
	UserID    uint64  `gorm:"column:user_id"`
	PolicyID  uint64  `gorm:"column:policy_id"`
	ParentID  uint64  `gorm:"column:parent_id"`
	Name      string  `gorm:"column:name;size:255"`
	Kind      string  `gorm:"column:kind;size:8"`
	Size      int64   `gorm:"column:size"`
	SHA256    *string `gorm:"column:sha256;size:64"`
	ObjectKey string  `gorm:"column:object_key;size:512"`
	// ThumbnailKey 缩略图 / 封面对象键（图片缩略图、后续视频封面共用，与源对象同目录保存）。
	ThumbnailKey string `gorm:"column:thumbnail_key;size:512"`
	// ThumbnailStatus 缩略图生成状态：空串无 / pending 生成中 / ready 就绪 / failed 失败。
	ThumbnailStatus string         `gorm:"column:thumbnail_status;size:16"`
	MimeType        string         `gorm:"column:mime_type;size:128"`
	Extension       string         `gorm:"column:extension;size:32"`
	Remark          *string        `gorm:"column:remark"`
	CoverFileID     *uint64        `gorm:"column:cover_file_id"`
	IsStarred       bool           `gorm:"column:is_starred"`
	IsSystem        bool           `gorm:"column:is_system"`
	DeletedAt       gorm.DeletedAt `gorm:"column:deleted_at"`
	TrashedParentID *uint64        `gorm:"column:trashed_parent_id"`
	LastAccessedAt  *time.Time     `gorm:"column:last_accessed_at"`
	CreatedAt       time.Time      `gorm:"column:created_at"`
	UpdatedAt       time.Time      `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (File) TableName() string { return "files" }

// UploadSession 分片上传会话（docs/03 §3.11）。
// file_id 记录 complete 成功后生成的 files.id，用于幂等重放。
type UploadSession struct {
	ID          string    `gorm:"column:id;primaryKey;size:36"`
	UserID      uint64    `gorm:"column:user_id"`
	PolicyID    uint64    `gorm:"column:policy_id"`
	ParentID    uint64    `gorm:"column:parent_id"`
	FileName    string    `gorm:"column:file_name;size:255"`
	FileSize    int64     `gorm:"column:file_size"`
	SHA256      *string   `gorm:"column:sha256;size:64"`
	ChunkSize   int64     `gorm:"column:chunk_size"`
	TotalChunks int       `gorm:"column:total_chunks"`
	Status      string    `gorm:"column:status;size:16"`
	ObjectKey   string    `gorm:"column:object_key;size:512"`
	FileID      *uint64   `gorm:"column:file_id"`
	ExpiresAt   time.Time `gorm:"column:expires_at"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (UploadSession) TableName() string { return "upload_sessions" }

// UploadPart 已上传分片（local 驱动落临时文件；S3 驱动记录 ETag）。
type UploadPart struct {
	SessionID  string    `gorm:"column:session_id;primaryKey;size:36"`
	PartIndex  int       `gorm:"column:part_index;primaryKey"`
	Size       int64     `gorm:"column:size"`
	ETag       string    `gorm:"column:etag;size:64"`
	UploadedAt time.Time `gorm:"column:uploaded_at"`
}

// TableName 指定表名。
func (UploadPart) TableName() string { return "upload_parts" }

// Task 后台任务（docs/03 §3.12），由进程内 worker pool 消费。
type Task struct {
	ID          uint64     `gorm:"column:id;primaryKey"`
	Type        string     `gorm:"column:type;size:32"`
	Payload     *string    `gorm:"column:payload"`
	Result      *string    `gorm:"column:result"`
	Status      string     `gorm:"column:status;size:16"`
	Priority    int        `gorm:"column:priority"`
	Attempts    int        `gorm:"column:attempts"`
	MaxAttempts int        `gorm:"column:max_attempts"`
	LockedBy    string     `gorm:"column:locked_by;size:64"`
	LockedAt    *time.Time `gorm:"column:locked_at"`
	RunAfter    time.Time  `gorm:"column:run_after"`
	Error       string     `gorm:"column:error"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
	UpdatedAt   time.Time  `gorm:"column:updated_at"`
}

// TableName 指定表名。
func (Task) TableName() string { return "tasks" }
