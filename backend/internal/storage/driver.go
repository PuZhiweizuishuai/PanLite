// Package storage 定义存储驱动接口、能力声明与注册表（docs/06 §2）。
//
// 所有驱动均以「内容寻址、原始字节」方式保存对象：不加密、不修改文件内容。
// 对象键由服务端按内容 SHA-256 生成，绝不拼接用户输入路径。
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// 驱动层哨兵错误；service 层按需转换为业务错误码。
var (
	// ErrNotFound 对象不存在。
	ErrNotFound = errors.New("storage: 对象不存在")
	// ErrInvalidKey 对象键非法（空、绝对路径、包含 .. 或反斜杠等）。
	ErrInvalidKey = errors.New("storage: 对象键非法")
	// ErrSizeMismatch 写入字节数与声明大小不一致。
	ErrSizeMismatch = errors.New("storage: 对象大小与声明不一致")
	// ErrUnsupported 驱动未实现该可选能力。
	ErrUnsupported = errors.New("storage: 驱动不支持该能力")
	// ErrDriverNotFound 驱动未注册。
	ErrDriverNotFound = errors.New("storage: 存储驱动未注册")
)

// ObjectInfo 描述一个物理对象。
type ObjectInfo struct {
	Key      string
	Size     int64
	ETag     string
	Modified time.Time
}

// Caps 声明驱动能力（docs/06 §2.1）。
type Caps struct {
	DirectLink bool // 直链 / 预签名，客户端直连
	Multipart  bool // 分片直传
	ServerCopy bool // 服务端复制（免下载再上传）
	Redirect   bool // 下载重定向（如 OpenList raw_url）
}

// Driver 是所有存储驱动必须实现的接口（对象不可变，无需 rename / mkdir）。
type Driver interface {
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, keys []string) error
	Stat(ctx context.Context, key string) (*ObjectInfo, error)
	Caps() Caps
}

// Part 是 S3 分片上传完成时提交的分片信息。
type Part struct {
	PartNumber int
	ETag       string
}

// Presigner 可选能力：预签名直传 / 直下。
type Presigner interface {
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// Multipart 可选能力：分片直传。
type Multipart interface {
	InitMultipart(ctx context.Context, key string) (uploadID string, err error)
	PresignPart(ctx context.Context, key, uploadID string, part int, ttl time.Duration) (string, error)
	CompleteMultipart(ctx context.Context, key, uploadID string, parts []Part) error
	AbortMultipart(ctx context.Context, key, uploadID string) error
}

// Copier 可选能力：服务端复制。
type Copier interface {
	Copy(ctx context.Context, srcKey, dstKey string) error
}

// Redirector 可选能力：下载重定向。
type Redirector interface {
	DownloadURL(ctx context.Context, key string) (string, error)
}

// Tester 可选能力：连通性测试（管理端 / 用户存储配置「测试连接」）。
type Tester interface {
	Test(ctx context.Context) error
}

// MountEntry 描述挂载存储中的一个远程条目（目录或既有文件）。
// Path 始终是相对挂载根目录的 POSIX 路径（不含前导 /）。
type MountEntry struct {
	Name     string
	Path     string
	IsDir    bool
	Size     int64
	Modified time.Time
}

// MountBrowser 可选能力：直接浏览挂载存储中的既有内容（如 OpenList 目录、S3 桶前缀下的对象）。
// 与内容寻址对象库无关，直接操作远端数据。
type MountBrowser interface {
	// ListDir 列出 dir（相对挂载根，空串表示根目录）下的直接子目录与文件。
	ListDir(ctx context.Context, dir string) ([]MountEntry, error)
	// StatMount 查询 path（相对挂载根）对应文件 / 目录的信息；不存在时返回 ErrNotFound。
	StatMount(ctx context.Context, path string) (*MountEntry, error)
	// OpenMount 打开 path（相对挂载根）对应文件的读取流，并返回文件完整大小。
	OpenMount(ctx context.Context, path string) (io.ReadCloser, int64, error)
}

// MountUploader 可选能力：向挂载存储指定相对路径直接写入文件（保持原文件名与目录，不做重命名 / 改路径）。
type MountUploader interface {
	// PutMount 将 r 写入 rel（相对挂载根，如 docs/a.txt）；目标已存在时由上层拦截，本方法语义为写入 / 覆盖。
	PutMount(ctx context.Context, rel string, r io.Reader, size int64) error
}

// CapacityInfo 描述存储介质的容量信息（字节）。
type CapacityInfo struct {
	TotalBytes int64
	FreeBytes  int64 // 当前可用空间（普通用户 / 服务进程可写）
}

// CapacityReporter 可选能力：上报存储池容量（本地磁盘池实现，管理后台展示剩余可用空间与写满切换）。
type CapacityReporter interface {
	Capacity(ctx context.Context) (*CapacityInfo, error)
}

// PolicyConfig 是实例化驱动所需的策略配置（来自 storage_policies 表）。
type PolicyConfig struct {
	PolicyID uint64
	Driver   string
	RootPath string
	Config   map[string]any
}

// Factory 按策略配置创建驱动实例。
type Factory func(cfg PolicyConfig) (Driver, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

// Register 注册存储驱动工厂（由各驱动包 init 调用）。
func Register(name string, factory Factory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[strings.ToLower(strings.TrimSpace(name))] = factory
}

// NewDriver 按策略配置实例化驱动。
func NewDriver(cfg PolicyConfig) (Driver, error) {
	registryMu.RLock()
	factory, ok := registry[strings.ToLower(strings.TrimSpace(cfg.Driver))]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrDriverNotFound, cfg.Driver)
	}
	return factory(cfg)
}

// ParsePolicyConfig 解析 storage_policies.config JSON 为键值映射（空串 / 非法时返回空映射）。
func ParsePolicyConfig(raw string) map[string]any {
	out := map[string]any{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// ObjectKey 按内容寻址规范生成对象键（docs/06 §1.1）：
//
//	{policy_id}/objects/{sha256[0:2]}/{sha256[2:4]}/{sha256}
func ObjectKey(policyID uint64, sha256Hex string) string {
	return ObjectKeyWithExt(policyID, sha256Hex, "")
}

// ObjectKeyWithExt 生成带可读扩展名的内容寻址对象键：
//
//	{policy_id}/objects/{sha256[0:2]}/{sha256[2:4]}/{sha256}.{ext}
//
// 扩展名仅用于在服务器存储介质上直观识别文件类型，不参与寻址与去重；
// 扩展名会被清洗为小写 ASCII 字母数字（1–16 位，可带前导点），
// 为空或不合法时退化为无后缀哈希键。
func ObjectKeyWithExt(policyID uint64, sha256Hex, ext string) string {
	hash := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(hash) < 4 {
		return fmt.Sprintf("%d/objects/%s", policyID, hash)
	}
	base := fmt.Sprintf("%d/objects/%s/%s/%s", policyID, hash[0:2], hash[2:4], hash)
	if e := sanitizeObjectExt(ext); e != "" {
		return base + "." + e
	}
	return base
}

// ExtFromFileName 从文件名提取可安全写入对象键的扩展名（小写 ASCII 字母数字，1–16 位）。
// 无扩展名、点开头的隐藏文件（如 .env）或扩展名含其他字符时返回空串。
func ExtFromFileName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot == len(name)-1 {
		return ""
	}
	if strings.Trim(name[:dot], ".") == "" {
		return ""
	}
	return sanitizeObjectExt(name[dot+1:])
}

func sanitizeObjectExt(ext string) string {
	const maxExtLen = 16
	ext = strings.TrimPrefix(strings.TrimSpace(ext), ".")
	if ext == "" || len(ext) > maxExtLen {
		return ""
	}
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return ""
		}
	}
	return strings.ToLower(ext)
}

// ThumbnailKey 根据对象键推导缩略图对象键：与源对象保存在同一目录，
// 文件名为「{源文件名去扩展名}.thumb.jpg」。空键返回空串。
func ThumbnailKey(objectKey string) string {
	key := strings.TrimSpace(objectKey)
	if key == "" {
		return ""
	}
	dir, base := "", key
	if slash := strings.LastIndex(key, "/"); slash >= 0 {
		dir, base = key[:slash], key[slash+1:]
	}
	stem := base
	if dot := strings.LastIndex(base, "."); dot > 0 {
		stem = base[:dot]
	}
	name := stem + ".thumb.jpg"
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// ValidateKey 校验对象键的基本合法性（拒绝空键、绝对路径、反斜杠、控制字符与 . / .. 路径段）。
func ValidateKey(key string) error {
	if key == "" || len(key) > 512 {
		return ErrInvalidKey
	}
	if strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return ErrInvalidKey
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] == 0x7f {
			return ErrInvalidKey
		}
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return ErrInvalidKey
		}
	}
	return nil
}
