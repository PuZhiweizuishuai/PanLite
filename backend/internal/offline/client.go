// Package offline 封装离线下载器客户端（aria2 JSON-RPC 与 qBittorrent WebUI API v2）。
// 只负责与下载器交互并归一化状态，不直接操作 PanLite 网盘数据。
package offline

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode"
)

// 支持的下载器类型。
const (
	DownloaderAria2       = "aria2"
	DownloaderQBittorrent = "qbittorrent"
)

// 支持的离线下载来源类型。
const (
	SourceMagnet  = "magnet"
	SourceHTTP    = "http"
	SourceTorrent = "torrent"
)

var (
	// ErrTaskNotFound 表示下载器中已不存在指定任务（被外部移除或已完成记录被清理）。
	ErrTaskNotFound = errors.New("下载器中不存在该任务")
	// ErrInvalidConfig 表示下载器类型或配置无效。
	ErrInvalidConfig = errors.New("下载器配置无效")
)

// Config 是离线下载器连接配置（所有字段明文，敏感字段解密后再传入）。
type Config struct {
	Downloader          string
	Aria2RPCURL         string
	Aria2Secret         string
	QBittorrentURL      string
	QBittorrentUsername string
	QBittorrentPassword string
	DownloadDir         string
}

// Normalize 规范化下载器类型与 URL。
func (c *Config) Normalize() {
	c.Downloader = strings.ToLower(strings.TrimSpace(c.Downloader))
	if c.Downloader == "" {
		c.Downloader = DownloaderAria2
	}
	c.Aria2RPCURL = strings.TrimSpace(c.Aria2RPCURL)
	c.QBittorrentURL = strings.TrimRight(strings.TrimSpace(c.QBittorrentURL), "/")
	c.DownloadDir = strings.TrimSpace(c.DownloadDir)
}

// Validate 校验配置是否可用于创建客户端。
func (c Config) Validate() error {
	switch c.Downloader {
	case DownloaderAria2:
		if c.Aria2RPCURL == "" {
			return fmt.Errorf("%w：缺少 aria2 RPC 地址", ErrInvalidConfig)
		}
		if err := validateHTTPURL(c.Aria2RPCURL); err != nil {
			return fmt.Errorf("%w：aria2 RPC 地址%v", ErrInvalidConfig, err)
		}
	case DownloaderQBittorrent:
		if c.QBittorrentURL == "" {
			return fmt.Errorf("%w：缺少 qBittorrent WebUI 地址", ErrInvalidConfig)
		}
		if err := validateHTTPURL(c.QBittorrentURL); err != nil {
			return fmt.Errorf("%w：qBittorrent WebUI 地址%v", ErrInvalidConfig, err)
		}
	default:
		return fmt.Errorf("%w：不支持的下载器 %q", ErrInvalidConfig, c.Downloader)
	}
	return nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("格式不正确，应为 http(s)://host:port/path")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("仅支持 http 或 https 协议")
	}
	return nil
}

// Supports 判断下载器是否支持指定来源类型（HTTP 直链仅 aria2 支持）。
func (c Config) Supports(sourceType string) bool {
	c.Normalize()
	switch sourceType {
	case SourceMagnet, SourceTorrent:
		return true
	case SourceHTTP:
		return c.Downloader == DownloaderAria2
	default:
		return false
	}
}

// ConfigKey 返回用于判断配置是否变化的缓存键（不含明文敏感值本身，仅用于比较）。
func (c Config) ConfigKey() string {
	return strings.Join([]string{
		c.Downloader, c.Aria2RPCURL, c.Aria2Secret,
		c.QBittorrentURL, c.QBittorrentUsername, c.QBittorrentPassword, c.DownloadDir,
	}, "\x00")
}

// AddRequest 是提交到下载器的任务描述。
type AddRequest struct {
	SourceType  string
	Source      string // magnet 链接或 HTTP(S) 直链
	Torrent     []byte // torrent 文件内容（SourceType=torrent）
	TorrentName string
	Tag         string // 唯一标记（qBittorrent 用于回查 hash）
}

// State 是归一化后的下载状态。
type State string

const (
	StateQueued      State = "queued"
	StateDownloading State = "downloading"
	StateCompleted   State = "completed"
	StateError       State = "error"
)

// FileEntry 是下载完成后待导入网盘的一个本地文件。
type FileEntry struct {
	Path    string // 下载器所在机器上的绝对路径
	RelPath string // 单文件为文件名；多文件为相对根目录的路径
	Size    int64
}

// Status 是下载器返回并归一化后的任务状态。
type Status struct {
	State       State
	Name        string
	Size        int64
	Completed   int64
	Progress    float64 // 0-100
	CurrentFile string
	Error       string
	IsDir       bool
	RootPath    string // IsDir=true 时为下载目录根路径
	Files       []FileEntry
}

// Client 是离线下载器统一接口。
type Client interface {
	// Test 测试连通性并返回下载器版本信息。
	Test(ctx context.Context) (string, error)
	// Add 提交任务，返回下载器侧任务 ID。
	Add(ctx context.Context, req AddRequest) (id string, err error)
	// Status 查询任务状态与进度。
	Status(ctx context.Context, id string) (*Status, error)
	// Cancel 取消并清理下载器侧任务（尽量删除已下载的临时文件）。
	Cancel(ctx context.Context, id string) error
	// Cleanup 在成功导入网盘后清理下载器记录与临时文件。
	Cleanup(ctx context.Context, id string) error
}

// NewClient 按配置创建下载器客户端。
func NewClient(cfg Config) (Client, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	switch cfg.Downloader {
	case DownloaderAria2:
		return newAria2Client(cfg), nil
	case DownloaderQBittorrent:
		return newQBittorrentClient(cfg), nil
	default:
		return nil, ErrInvalidConfig
	}
}

// normalizeSlash 将反斜杠统一为正斜杠并清理多余分隔符，便于跨平台比较路径。
func normalizeSlash(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return ""
	}
	cleaned := path.Clean(p)
	if cleaned == "." {
		return ""
	}
	return cleaned
}

// cleanRelPath 清理相对路径，拒绝绝对路径与向上跳转（返回空串表示非法）。
func cleanRelPath(p string) string {
	p = normalizeSlash(p)
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return ""
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
	}
	return p
}

// CleanPathPart 清理标题/名称中的路径分隔符与控制字符（供上层生成任务名 / 目录名）。
func CleanPathPart(name string) string { return cleanTorrentPathPart(name) }

// CleanRelPath 清理相对路径，非法时返回空串。
func CleanRelPath(p string) string { return cleanRelPath(p) }

// cleanTorrentPathPart 清理标题/名称中的路径分隔符与控制字符，避免目录注入。
func cleanTorrentPathPart(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == 0 || unicode.IsControl(r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	out = strings.Trim(out, ".")
	if len(out) > 200 {
		out = out[:200]
	}
	return strings.TrimSpace(out)
}
