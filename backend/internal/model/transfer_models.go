package model

import "time"

// 传输任务类型（transfer_tasks.type）：
//   - import：挂载空间远端文件 / 文件夹 → 「全部文件」（服务端后台下载，前端「下载任务」）；
//   - export：「全部文件」文件 → 挂载空间远端目录（服务端后台上传，前端「上传任务」）；
//   - offline：离线下载（aria2 / qBittorrent 下载完成后导入「全部文件」，前端「离线下载」）。
const (
	TransferTypeImport  = "import"
	TransferTypeExport  = "export"
	TransferTypeOffline = "offline"
)

// 传输任务状态（transfer_tasks.status）。
const (
	TransferStatusPending  = "pending"
	TransferStatusRunning  = "running"
	TransferStatusDone     = "done"
	TransferStatusFailed   = "failed"
	TransferStatusCanceled = "canceled"
)

// TransferTask 跨服务器传输任务（docs/03 §3.18）：
// 用户点击「保存到我的文件」/「上传到挂载空间」后立即入队返回，由进程内传输 worker 后台执行，
// 前端通过右上角「传输列表」轮询进度，无需停留在页面等待。
// 与 tasks 表（系统级后台任务）分离：传输任务归属用户、带实时进度，支持取消 / 重试 / 清理。
type TransferTask struct {
	ID       uint64 `gorm:"column:id;primaryKey"`
	UserID   uint64 `gorm:"column:user_id"`
	Type     string `gorm:"column:type;size:16"`
	PolicyID uint64 `gorm:"column:policy_id"`
	// PolicyName 入队时快照的挂载空间名称（策略后续改名 / 删除不影响历史记录展示）。
	PolicyName string `gorm:"column:policy_name;size:64"`
	// Name 传输条目名称（文件名 / 文件夹名）。
	Name string `gorm:"column:name;size:255"`
	// RemotePath：import 为远端源路径；export 为目标目录相对路径（空串 = 挂载根目录）。
	RemotePath string `gorm:"column:remote_path;size:1024"`
	// ParentID 仅 import 使用：保存到「全部文件」的目标文件夹 ID（0 = 根目录）。
	ParentID uint64 `gorm:"column:parent_id"`
	// FileID 仅 export 使用：「全部文件」中的源文件 ID。
	FileID   uint64 `gorm:"column:file_id"`
	IsDir    bool   `gorm:"column:is_dir"`
	Conflict string `gorm:"column:conflict;size:16"`
	// Size 单文件传输的总字节数（入队时远端 Stat 探测；0 = 未知；文件夹导入为 0，按文件计数展示进度）。
	Size int64 `gorm:"column:size"`
	// TransferredBytes 已累计传输字节数（文件夹导入为已完成文件字节累计 + 当前文件已读字节）。
	TransferredBytes int64 `gorm:"column:transferred_bytes"`
	// CurrentFile 正在传输的文件名（文件夹导入时展示当前条目）。
	CurrentFile   string `gorm:"column:current_file;size:512"`
	ImportedCount int    `gorm:"column:imported_count"`
	SkippedCount  int    `gorm:"column:skipped_count"`
	FailedCount   int    `gorm:"column:failed_count"`
	Status        string `gorm:"column:status;size:16"`
	Error         string `gorm:"column:error"`
	// Result 成功完成后的 MountTransferResult / OfflineResult JSON（含新建文件 DTO / 统计）。
	Result *string `gorm:"column:result"`
	// SourceType 仅 offline 使用：magnet / http / torrent。
	SourceType string `gorm:"column:source_type;size:16"`
	// Source 仅 offline 使用：磁力链接 / HTTP 直链；种子任务保存原始文件名用于展示。
	Source string `gorm:"column:source;size:2048"`
	// TorrentData 仅 offline 种子任务使用：Base64 编码的 .torrent 文件内容（成功 / 移除后清理）。
	TorrentData *string `gorm:"column:torrent_data"`
	// ExternalID 下载器侧任务 ID（aria2 GID / qBittorrent hash）。
	ExternalID string `gorm:"column:external_id;size:128"`
	// Downloader 提交任务时使用的下载器类型（aria2 / qbittorrent）。
	Downloader string `gorm:"column:downloader;size:16"`
	// Progress 0-100 百分比进度（仅 offline 使用；import / export 仍按字节与计数展示）。
	Progress float64 `gorm:"column:progress"`
	// MetaIP / MetaUA 入队请求元信息：后台执行完成后写审计日志使用。
	MetaIP     string     `gorm:"column:meta_ip;size:64"`
	MetaUA     string     `gorm:"column:meta_ua;size:255"`
	CreatedAt  time.Time  `gorm:"column:created_at"`
	UpdatedAt  time.Time  `gorm:"column:updated_at"`
	StartedAt  *time.Time `gorm:"column:started_at"`
	FinishedAt *time.Time `gorm:"column:finished_at"`
}

// TableName 指定表名。
func (TransferTask) TableName() string { return "transfer_tasks" }
