package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"panlite/internal/model"
	"panlite/internal/pkg/cryptoutil"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// driverManager 按存储策略缓存驱动实例（策略配置变化时按签名自动重建）。
type driverManager struct {
	store  *repository.Store
	cipher *cryptoutil.Cipher // 策略敏感字段（secret_key/password/token）解密
	mu     sync.Mutex
	cache  map[uint64]cachedDriver
}

type cachedDriver struct {
	sig    string
	driver storage.Driver
}

func newDriverManager(store *repository.Store) *driverManager {
	return &driverManager{store: store, cache: map[uint64]cachedDriver{}}
}

// ForPolicy 返回策略对应的驱动实例；不检查策略启用状态（读取 / 清理已停用策略的既有对象仍可进行）。
func (m *driverManager) ForPolicy(ctx context.Context, policy *model.StoragePolicy) (storage.Driver, error) {
	if policy == nil {
		return nil, errs.ErrPolicyNotFound
	}
	sig := policy.Driver + "|" + policy.RootPath + "|" + policy.Config
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.cache[policy.ID]; ok && c.sig == sig {
		return c.driver, nil
	}
	cfgMap := decryptPolicyConfig(m.cipher, policy.Config)
	driver, err := storage.NewDriver(storage.PolicyConfig{
		PolicyID: policy.ID,
		Driver:   policy.Driver,
		RootPath: policy.RootPath,
		Config:   cfgMap,
	})
	if err != nil {
		if errors.Is(err, storage.ErrDriverNotFound) {
			return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用", err)
		}
		return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动初始化失败", err)
	}
	m.cache[policy.ID] = cachedDriver{sig: sig, driver: driver}
	return driver, nil
}

var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// normalizeSHA256 规范化并校验 SHA-256 十六进制串；空串返回 ""。
func normalizeSHA256(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", nil
	}
	if !sha256HexPattern.MatchString(s) {
		return "", validationError("sha256 必须为 64 位十六进制字符串")
	}
	return s, nil
}

// cleanEntryName 清洗并校验文件 / 文件夹名称（docs/06 §1.2）：拒绝控制字符、路径分隔符与超长名称。
func cleanEntryName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", validationError("名称不能为空")
	}
	if name == "." || name == ".." {
		return "", validationError("名称非法")
	}
	if utf8.RuneCountInString(name) > 255 {
		return "", validationError("名称长度不能超过 255 个字符")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return "", validationError("名称包含非法字符")
		}
	}
	return name, nil
}

// fileExtension 取小写扩展名（不含点，长度不超过 32）。
func fileExtension(name string) string {
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	ext = strings.ToLower(ext)
	runes := []rune(ext)
	if len(runes) > 32 {
		ext = string(runes[:32])
	}
	return ext
}

// numberedName 生成同名冲突时的候选名称：文件为 name(1).ext，文件夹为 name(1)。
func numberedName(name, kind string, n int) string {
	if kind == model.FileKindDir {
		return fmt.Sprintf("%s(%d)", name, n)
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		return fmt.Sprintf("%s(%d)", name, n)
	}
	return fmt.Sprintf("%s(%d)%s", base, n, ext)
}

// isNameTaken 判断目录下同名是否已被占用（excludeIDs 中的节点不计入）。
func isNameTaken(ctx context.Context, store *repository.Store, userID, parentID uint64, name string, excludeIDs []uint64) (bool, error) {
	count, err := store.Files.CountByNameExcluding(ctx, userID, parentID, name, excludeIDs)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// resolveAvailableName 返回目录下可用的名称：不冲突则原样返回，否则自动追加 (1)、(2)…（docs/06 §6 同名冲突）。
func resolveAvailableName(ctx context.Context, store *repository.Store, userID, parentID uint64, name, kind string, excludeIDs []uint64) (string, error) {
	taken, err := isNameTaken(ctx, store, userID, parentID, name, excludeIDs)
	if err != nil {
		return "", err
	}
	if !taken {
		return name, nil
	}
	for i := 1; i <= 9999; i++ {
		candidate := numberedName(name, kind, i)
		taken, err := isNameTaken(ctx, store, userID, parentID, candidate, excludeIDs)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", conflictError(errs.CodeNameConflict, "同名文件过多，无法自动重命名")
}

// ---------- 配额 ----------

// quotaKeyForPolicy 将存储策略映射为配额记录键：
// 管理员配置的全局存储池（owner_id=0）合并为系统配额（policy_id=0），
// 这样系统级多存储池切换时用户看到的是一份统一的「系统分配可用空间」，扣减也统一记账；
// 用户个人存储（owner_id>0）仍按自身策略 id 单独记录配额。
func quotaKeyForPolicy(ctx context.Context, store *repository.Store, policyID uint64) (uint64, error) {
	if policyID == 0 {
		return 0, nil
	}
	p, err := store.Policies.FindByID(ctx, policyID)
	if err != nil {
		if repository.IsNotFound(err) {
			return policyID, nil
		}
		return 0, err
	}
	if p.OwnerID == 0 {
		return 0, nil
	}
	return p.ID, nil
}

// quotaAllows 预检查：在策略上再写入 size 字节是否仍在上限内（0 = 不限）。
func quotaAllows(ctx context.Context, store *repository.Store, userID, policyID uint64, size int64) (bool, error) {
	if size <= 0 {
		return true, nil
	}
	key, err := quotaKeyForPolicy(ctx, store, policyID)
	if err != nil {
		return false, err
	}
	q, err := store.Quotas.Find(ctx, userID, key)
	if err != nil {
		if !repository.IsNotFound(err) {
			return false, err
		}
		quota := defaultQuotaBytes(ctx, store)
		return quota == 0 || size <= quota, nil
	}
	if q.QuotaBytes == 0 {
		return true, nil
	}
	return q.UsedBytes+size <= q.QuotaBytes, nil
}

// requireQuota 预检查配额，超限返回 20003。
func requireQuota(ctx context.Context, store *repository.Store, userID, policyID uint64, size int64) error {
	ok, err := quotaAllows(ctx, store, userID, policyID, size)
	if err != nil {
		return err
	}
	if !ok {
		return quotaExceededError(ctx, store, userID, policyID)
	}
	return nil
}

// consumeQuota 在事务内原子扣减配额（条件更新，并发安全）；超限返回 20003。
func consumeQuota(ctx context.Context, tx *repository.Store, userID, policyID uint64, delta int64) error {
	if delta <= 0 {
		return nil
	}
	key, err := quotaKeyForPolicy(ctx, tx, policyID)
	if err != nil {
		return err
	}
	if err := tx.Quotas.Ensure(ctx, userID, key, defaultQuotaBytes(ctx, tx)); err != nil {
		return err
	}
	ok, err := tx.Quotas.TryAddUsed(ctx, userID, key, delta)
	if err != nil {
		return err
	}
	if !ok {
		return quotaExceededError(ctx, tx, userID, policyID)
	}
	return nil
}

// releaseQuota 释放已用配额（软删除不计配额 / 彻底删除时）。
func releaseQuota(ctx context.Context, tx *repository.Store, userID, policyID uint64, delta int64) error {
	if delta <= 0 {
		return nil
	}
	key, err := quotaKeyForPolicy(ctx, tx, policyID)
	if err != nil {
		return err
	}
	return tx.Quotas.AddUsed(ctx, userID, key, -delta)
}

func quotaExceededError(ctx context.Context, store *repository.Store, userID, policyID uint64) error {
	key, err := quotaKeyForPolicy(ctx, store, policyID)
	if err != nil {
		key = policyID
	}
	if q, err := store.Quotas.Find(ctx, userID, key); err == nil && q.QuotaBytes > 0 {
		remain := q.QuotaBytes - q.UsedBytes
		if remain < 0 {
			remain = 0
		}
		return errs.New(errs.CodeQuotaExceeded, http.StatusBadRequest, fmt.Sprintf("存储配额不足，剩余 %d 字节", remain))
	}
	return errs.ErrQuotaExceeded
}

// ---------- 存储策略解析 ----------

// effectiveChunkSize 计算分片大小：策略配置 > 全局配置 > 默认 4MB。
func effectiveChunkSize(cfg *configForUpload, policy *model.StoragePolicy) int64 {
	if policy != nil && policy.ChunkSize > 0 {
		return policy.ChunkSize
	}
	if cfg != nil && cfg.ChunkSizeMB > 0 {
		return int64(cfg.ChunkSizeMB) * 1024 * 1024
	}
	return 4 * 1024 * 1024
}

// effectiveMaxFileSize 计算单文件大小上限：策略配置 > 全局配置 > 默认 10GB。
func effectiveMaxFileSize(cfg *configForUpload, policy *model.StoragePolicy) int64 {
	if policy != nil && policy.MaxFileSize > 0 {
		return policy.MaxFileSize
	}
	if cfg != nil && cfg.MaxFileSizeGB > 0 {
		return int64(cfg.MaxFileSizeGB) * 1024 * 1024 * 1024
	}
	return 10 * 1024 * 1024 * 1024
}

// configForUpload 是上传相关配置的最小视图（避免 helper 直接依赖完整 config 包类型）。
type configForUpload struct {
	ChunkSizeMB   int
	MaxFileSizeGB int
}

// ---------- MIME ----------

var mimeByExt = map[string]string{
	".txt": "text/plain", ".log": "text/plain", ".md": "text/markdown", ".markdown": "text/markdown",
	".json": "application/json", ".xml": "application/xml", ".yaml": "text/yaml", ".yml": "text/yaml",
	".csv": "text/csv", ".html": "text/html", ".htm": "text/html", ".css": "text/css",
	".js": "text/javascript", ".mjs": "text/javascript", ".ts": "text/typescript", ".vue": "text/plain",
	".go": "text/plain", ".py": "text/plain", ".java": "text/plain", ".c": "text/plain", ".h": "text/plain",
	".cpp": "text/plain", ".rs": "text/plain", ".sh": "text/plain", ".sql": "text/plain",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".bmp": "image/bmp", ".svg": "image/svg+xml", ".ico": "image/x-icon",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".flac": "audio/flac", ".m4a": "audio/mp4",
	".mp4": "video/mp4", ".webm": "video/webm", ".mkv": "video/x-matroska", ".mov": "video/quicktime",
	".pdf": "application/pdf", ".zip": "application/zip", ".gz": "application/gzip", ".tar": "application/x-tar",
	".7z": "application/x-7z-compressed", ".rar": "application/vnd.rar",
	".doc": "application/msword", ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls": "application/vnd.ms-excel", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt": "application/vnd.ms-powerpoint", ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

// detectMimeType 推断 MIME 类型：扩展名映射优先，其次按内容嗅探，最后回退 application/octet-stream。
func detectMimeType(name string, sample []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	if mt, ok := mimeByExt[ext]; ok {
		return mt
	}
	if len(sample) > 0 {
		mt := http.DetectContentType(sample)
		if i := strings.Index(mt, ";"); i >= 0 {
			mt = strings.TrimSpace(mt[:i])
		}
		if mt != "" && mt != "application/octet-stream" {
			return mt
		}
	}
	return "application/octet-stream"
}

// isImageName 判断文件名是否为常见图片（文件夹封面校验）。
func isImageName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg":
		return true
	}
	return false
}

// isDangerousMime 判断是否属于浏览器可直接执行的类型（HTML / SVG / JS 等，下载强制 attachment + nosniff）。
func isDangerousMime(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/javascript",
		"application/javascript", "application/x-javascript", "text/xml", "application/xml":
		return true
	}
	return false
}

// jsonString 序列化辅助（任务结果存储）。
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
