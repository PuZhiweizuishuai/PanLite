package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/model"
	"panlite/internal/pkg/cryptoutil"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
	"panlite/internal/storage/local"
)

// 存储策略管理（多存储 + 系统级存储池分配）：
// 管理员维护全局存储池（local / s3 / openlist），按 priority 顺序构成系统级存储池序列；
// 用户只能看到自己的个人存储（s3 / openlist）与系统分配的总可用空间，不能查看/选择管理员配置的具体存储池。
// 注意：文件仍以明文原始字节存放；配置密钥在返回时脱敏，更新时留空表示保留原值。

var policySecretKeys = []string{"access_key", "secret_key", "password", "token"}

// StorageCapacityDTO 是存储策略的容量 / 剩余可用空间信息。
// 本地存储池通过 statfs 读取所在磁盘的真实剩余空间；所有存储池均可在配置中设置 capacity_bytes 容量上限。
type StorageCapacityDTO struct {
	Supported      bool   `json:"supported"`                  // 是否能获取到容量信息
	TotalBytes     int64  `json:"total_bytes"`                // 总容量（本地磁盘容量；若设置容量上限则可能为上限值）
	FreeBytes      int64  `json:"free_bytes"`                 // 剩余可用空间（本地磁盘可用空间，且不超过容量上限剩余）
	UsedBytes      int64  `json:"used_bytes"`                 // 策略内文件逻辑占用（含回收站）
	LimitBytes     int64  `json:"limit_bytes"`                // 容量上限（0 = 不限）
	DiskTotalBytes int64  `json:"disk_total_bytes,omitempty"` // 本地磁盘总容量
	DiskFreeBytes  int64  `json:"disk_free_bytes,omitempty"`  // 本地磁盘原始可用空间
	Error          string `json:"error,omitempty"`
}

// SystemStorageAllocationDTO 是普通用户可见的「系统分配可用空间」汇总（不暴露管理员具体存储池）。
type SystemStorageAllocationDTO struct {
	QuotaBytes     int64 `json:"quota_bytes"`     // 系统分配配额（0 且 Unlimited=true 表示不限）
	UsedBytes      int64 `json:"used_bytes"`      // 已用空间
	AvailableBytes int64 `json:"available_bytes"` // 剩余可用空间（不限时为 0，参考 unlimited）
	Unlimited      bool  `json:"unlimited"`
}

// UserStorageListResult 是 GET /storages 的用户视图：仅包含本人个人存储 + 系统分配空间汇总。
type UserStorageListResult struct {
	Items  []StoragePolicyDTO         `json:"items"`
	System SystemStorageAllocationDTO `json:"system"`
}

// StoragePolicyDTO 是存储策略对外结构（敏感配置脱敏）。
type StoragePolicyDTO struct {
	ID                 uint64              `json:"id"`
	OwnerID            uint64              `json:"owner_id"`
	Personal           bool                `json:"personal"`
	Name               string              `json:"name"`
	Driver             string              `json:"driver"`
	Config             map[string]any      `json:"config"`
	RootPath           string              `json:"root_path"`
	TransferMode       string              `json:"transfer_mode"`
	MaxFileSize        int64               `json:"max_file_size"`
	ChunkSize          int64               `json:"chunk_size"`
	Status             string              `json:"status"`
	IsDefault          bool                `json:"is_default"`
	Browsable          bool                `json:"browsable"` // 是否可作为「挂载空间」直接浏览远端既有文件
	Priority           int                 `json:"priority"`
	HasSecret          bool                `json:"has_secret"`
	FileCount          int64               `json:"file_count"`
	TotalBytes         int64               `json:"total_bytes"`
	FreeBytes          int64               `json:"free_bytes"`
	UsedBytes          int64               `json:"used_bytes"`
	CapacityLimitBytes int64               `json:"capacity_limit_bytes"`
	Capacity           *StorageCapacityDTO `json:"capacity,omitempty"`
	CreatedAt          time.Time           `json:"created_at"`
	UpdatedAt          time.Time           `json:"updated_at"`
}

// StoragePolicyInput 是创建 / 更新存储策略的输入。
type StoragePolicyInput struct {
	Name         string         `json:"name"`
	Driver       string         `json:"driver"`
	Config       map[string]any `json:"config"`
	RootPath     string         `json:"root_path"`
	TransferMode string         `json:"transfer_mode"`
	MaxFileSize  int64          `json:"max_file_size"`
	ChunkSize    int64          `json:"chunk_size"`
	Status       string         `json:"status"`
	IsDefault    bool           `json:"is_default"`
	Priority     *int           `json:"priority"`
}

// StorageService 负责存储策略 CRUD、默认策略与连通性测试。
type StorageService struct {
	store   *repository.Store
	cipher  *cryptoutil.Cipher // 敏感配置字段可选加密（security.master_key 配置时启用）
	logger  *slog.Logger
	drivers *driverManager
	signer  *auth.ResourceSigner
	files   *FileService   // 挂载空间导出（VFS 文件 → 挂载空间）使用
	uploads *UploadService // 挂载空间导入（挂载空间文件 → VFS）使用
}

// decryptPolicyConfig 解析策略配置 JSON 并解密敏感字段（nil cipher 时原样解析，兼容历史明文）。
func decryptPolicyConfig(cipher *cryptoutil.Cipher, raw string) map[string]any {
	cfg := storage.ParsePolicyConfig(raw)
	if cipher != nil {
		cipher.DecryptMap(cfg, policySecretKeys)
	}
	return cfg
}

// encryptPolicyConfig 返回敏感字段已加密的配置副本（未配置 master_key 时原样返回）。
func encryptPolicyConfig(cipher *cryptoutil.Cipher, cfg map[string]any) map[string]any {
	if cipher == nil || cfg == nil {
		return cfg
	}
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	cipher.EncryptMap(out, policySecretKeys)
	return out
}

// NewStorageService 创建存储策略服务。
func NewStorageService(store *repository.Store, cipher *cryptoutil.Cipher, logger *slog.Logger) *StorageService {
	if logger == nil {
		logger = slog.Default()
	}
	drivers := newDriverManager(store)
	drivers.cipher = cipher
	return &StorageService{store: store, cipher: cipher, logger: logger, drivers: drivers}
}

// SetResourceSigner 注入签名器（挂载空间内联预览签名使用）。
func (s *StorageService) SetResourceSigner(signer *auth.ResourceSigner) {
	s.signer = signer
}

// SetFileService 注入文件服务（挂载空间导出读取 VFS 文件使用）。
func (s *StorageService) SetFileService(files *FileService) {
	s.files = files
}

// SetUploadService 注入上传服务（挂载空间导入写入 VFS 使用）。
func (s *StorageService) SetUploadService(uploads *UploadService) {
	s.uploads = uploads
}

// capacityForPolicy 计算策略的容量 / 剩余可用空间信息。
func (s *StorageService) capacityForPolicy(ctx context.Context, p *model.StoragePolicy) *StorageCapacityDTO {
	return computePolicyCapacity(ctx, s.store, p)
}

// computePolicyCapacity 计算策略的容量 / 剩余可用空间信息：
// 本地存储池（driver=local）读取所在磁盘的真实剩余可用空间；配置 capacity_bytes 时同时受容量上限约束。
func computePolicyCapacity(ctx context.Context, store *repository.Store, p *model.StoragePolicy) *StorageCapacityDTO {
	capDTO := &StorageCapacityDTO{}
	if used, err := store.Policies.SumFileSizeByPolicy(ctx, p.ID); err == nil {
		capDTO.UsedBytes = used
	}
	limit := policyCapacityLimit(p)
	capDTO.LimitBytes = limit
	if limit > 0 {
		capDTO.Supported = true
		capDTO.TotalBytes = limit
		free := limit - capDTO.UsedBytes
		if free < 0 {
			free = 0
		}
		capDTO.FreeBytes = free
	}
	if p.Driver == model.DriverLocal {
		info, err := local.DiskCapacity(p.RootPath)
		if err != nil {
			capDTO.Error = "读取本地存储剩余空间失败: " + truncate(err.Error(), 160)
			if !capDTO.Supported {
				capDTO.Supported = true
			}
			return capDTO
		}
		capDTO.Supported = true
		capDTO.DiskTotalBytes = info.TotalBytes
		capDTO.DiskFreeBytes = info.FreeBytes
		usable := info.FreeBytes
		if limit > 0 && capDTO.FreeBytes < usable {
			usable = capDTO.FreeBytes
		}
		capDTO.FreeBytes = usable
		if limit == 0 {
			capDTO.TotalBytes = info.TotalBytes
		}
	}
	return capDTO
}

func (s *StorageService) toDTO(ctx context.Context, p *model.StoragePolicy) StoragePolicyDTO {
	cfg := decryptPolicyConfig(s.cipher, p.Config)
	hasSecret := false
	sanitized := make(map[string]any, len(cfg))
	for k, v := range cfg {
		if isPolicySecretKey(k) {
			if strVal(v) != "" {
				hasSecret = true
			}
			sanitized[k] = ""
			continue
		}
		sanitized[k] = v
	}
	count, _ := s.store.Policies.CountFilesByPolicy(ctx, p.ID)
	capacity := s.capacityForPolicy(ctx, p)
	return StoragePolicyDTO{
		ID: p.ID, OwnerID: p.OwnerID, Personal: p.OwnerID > 0,
		Name: p.Name, Driver: p.Driver, Config: sanitized, RootPath: p.RootPath,
		TransferMode: p.TransferMode, MaxFileSize: p.MaxFileSize, ChunkSize: p.ChunkSize,
		Status: p.Status, IsDefault: p.IsDefault, Priority: p.Priority, HasSecret: hasSecret, FileCount: count,
		Browsable: p.OwnerID > 0 && p.Status == model.PolicyStatusActive &&
			(p.Driver == model.DriverS3 || p.Driver == model.DriverOpenList || p.Driver == model.DriverWebDAV),
		TotalBytes: capacity.TotalBytes, FreeBytes: capacity.FreeBytes, UsedBytes: capacity.UsedBytes,
		CapacityLimitBytes: capacity.LimitBytes, Capacity: capacity,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func isPolicySecretKey(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	for _, s := range policySecretKeys {
		if k == s {
			return true
		}
	}
	return false
}

func strVal(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// normalizePolicyConfig 规范化配置键值（去空白、布尔统一为 bool、未知键保留）。
func normalizePolicyConfig(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" {
			continue
		}
		switch t := v.(type) {
		case string:
			out[key] = strings.TrimSpace(t)
		case bool:
			out[key] = t
		case float64:
			out[key] = t
		default:
			out[key] = t
		}
	}
	return out
}

// mergePolicyConfig 合并旧配置与本次输入：密钥字段本次留空表示保留旧值，其余字段按输入覆盖。
func mergePolicyConfig(existing, incoming map[string]any) map[string]any {
	out := normalizePolicyConfig(existing)
	in := normalizePolicyConfig(incoming)
	for k, v := range in {
		if isPolicySecretKey(k) && strVal(v) == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// validatePolicy 校验策略字段；personal=true 时仅允许 s3 / openlist / webdav。
func validatePolicy(p *model.StoragePolicy, personal bool) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return validationError("策略名称不能为空")
	}
	if utf8.RuneCountInString(p.Name) > 64 {
		return validationError("策略名称不能超过 64 个字符")
	}
	p.Driver = strings.ToLower(strings.TrimSpace(p.Driver))
	switch p.Driver {
	case model.DriverLocal:
		if personal {
			return validationError("个人存储仅支持 S3、OpenList 与 WebDAV")
		}
	case model.DriverS3, model.DriverOpenList:
	case model.DriverWebDAV:
		if !personal {
			return validationError("WebDAV 仅支持个人存储挂载，全局存储仅支持 local / s3 / openlist")
		}
	default:
		return validationError("driver 仅支持 local / s3 / openlist / webdav")
	}
	if p.Status == "" {
		p.Status = model.PolicyStatusActive
	}
	if p.Status != model.PolicyStatusActive && p.Status != model.PolicyStatusDisabled {
		return validationError("status 仅支持 active / disabled")
	}
	if p.MaxFileSize < 0 {
		return validationError("max_file_size 不能为负数")
	}
	if p.ChunkSize < 0 {
		return validationError("chunk_size 不能为负数")
	}
	cfg := storage.ParsePolicyConfig(p.Config)
	p.RootPath = filepath.ToSlash(strings.TrimSpace(p.RootPath))
	if strings.Contains(p.RootPath, "..") || strings.Contains(p.RootPath, "\\") {
		return validationError("根路径 / 挂载路径包含非法字符")
	}
	switch p.Driver {
	case model.DriverLocal:
		if p.RootPath == "" {
			p.RootPath = "./data/storage"
		}
		p.TransferMode = model.TransferProxy
	case model.DriverS3:
		if strVal(cfg["endpoint"]) == "" {
			return validationError("S3 配置缺少 endpoint")
		}
		if strVal(cfg["bucket"]) == "" {
			return validationError("S3 配置缺少 bucket")
		}
		if strVal(cfg["access_key"]) == "" || strVal(cfg["secret_key"]) == "" {
			return validationError("S3 配置缺少 access_key / secret_key")
		}
		if p.TransferMode == "" {
			p.TransferMode = model.TransferDirect
		}
		switch p.TransferMode {
		case model.TransferProxy, model.TransferDirect, model.TransferRedirect:
		default:
			return validationError("S3 传输模式仅支持 proxy / direct / redirect")
		}
		if p.RootPath == "" {
			p.RootPath = strVal(cfg["path_prefix"])
		}
	case model.DriverOpenList:
		base := strVal(cfg["base_url"])
		if base == "" || (!strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://")) {
			return validationError("OpenList base_url 必须为 http(s) 地址")
		}
		if strVal(cfg["token"]) == "" && (strVal(cfg["username"]) == "" || strVal(cfg["password"]) == "") {
			return validationError("OpenList 配置需要 token 或 username / password")
		}
		if p.TransferMode == "" {
			p.TransferMode = model.TransferRedirect
		}
		switch p.TransferMode {
		case model.TransferProxy, model.TransferRedirect:
		default:
			return validationError("OpenList 传输模式仅支持 proxy / redirect")
		}
		if p.RootPath == "" {
			p.RootPath = strVal(cfg["mount_path"])
		}
	case model.DriverWebDAV:
		base := strVal(cfg["base_url"])
		if base == "" || (!strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://")) {
			return validationError("WebDAV base_url 必须为 http(s) 地址")
		}
		if strVal(cfg["username"]) == "" || strVal(cfg["password"]) == "" {
			return validationError("WebDAV 配置需要 username 与 password")
		}
		// 客户端标识（User-Agent）：可选，留空使用驱动默认值 Go-http-client/1.1;panlite
		if cfg != nil {
			if rawUA, ok := cfg["user_agent"]; ok {
				ua := strings.TrimSpace(strVal(rawUA))
				if ua == "" {
					delete(cfg, "user_agent")
				} else {
					if utf8.RuneCountInString(ua) > 255 || strings.ContainsAny(ua, "\r\n") {
						return validationError("WebDAV 客户端标识非法（最长 255 个字符，不能包含换行）")
					}
					for _, r := range ua {
						if r < 0x20 || r == 0x7f {
							return validationError("WebDAV 客户端标识不能包含控制字符")
						}
					}
					cfg["user_agent"] = ua
				}
			}
		}
		if p.TransferMode == "" {
			p.TransferMode = model.TransferProxy
		}
		if p.TransferMode != model.TransferProxy {
			return validationError("WebDAV 传输模式仅支持 proxy")
		}
		if p.RootPath == "" {
			p.RootPath = strVal(cfg["mount_path"])
		}
	}
	return nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (s *StorageService) findPolicy(ctx context.Context, id, ownerID uint64) (*model.StoragePolicy, error) {
	p, err := s.store.Policies.FindByIDForOwner(ctx, id, ownerID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrPolicyNotFound
		}
		return nil, err
	}
	return p, nil
}

func (s *StorageService) buildPolicy(ctx context.Context, ownerID uint64, in StoragePolicyInput, existing *model.StoragePolicy) (*model.StoragePolicy, error) {
	p := &model.StoragePolicy{OwnerID: ownerID}
	cfg := normalizePolicyConfig(in.Config)
	if existing != nil {
		p.ID = existing.ID
		p.CreatedAt = existing.CreatedAt
		p.IsDefault = existing.IsDefault
		p.Name = existing.Name
		p.Driver = existing.Driver
		p.RootPath = existing.RootPath
		p.TransferMode = existing.TransferMode
		p.MaxFileSize = existing.MaxFileSize
		p.ChunkSize = existing.ChunkSize
		p.Status = existing.Status
		p.Priority = existing.Priority
		cfg = mergePolicyConfig(storage.ParsePolicyConfig(existing.Config), in.Config)
		if in.Config == nil && existing.Config != "" {
			// 未传 config 时保留原配置（包括密钥）
			raw := map[string]any{}
			_ = json.Unmarshal([]byte(existing.Config), &raw)
			cfg = raw
		}
	}
	if in.Name != "" {
		p.Name = in.Name
	}
	if in.Driver != "" {
		p.Driver = in.Driver
	}
	if in.RootPath != "" {
		p.RootPath = in.RootPath
	}
	if in.TransferMode != "" {
		p.TransferMode = in.TransferMode
	}
	if in.MaxFileSize > 0 {
		p.MaxFileSize = in.MaxFileSize
	}
	if in.ChunkSize > 0 {
		p.ChunkSize = in.ChunkSize
	}
	if in.Status != "" {
		p.Status = in.Status
	}
	if existing == nil && in.IsDefault {
		p.IsDefault = true
	}
	if in.Priority != nil {
		if *in.Priority < 0 {
			return nil, validationError("分配顺序 priority 不能为负数")
		}
		if ownerID == 0 {
			p.Priority = *in.Priority
		}
	}
	p.Config = mustJSON(cfg)
	if err := validatePolicy(p, ownerID > 0); err != nil {
		return nil, err
	}
	// 验证通过后对敏感字段加密入库（未配置 master_key 时保持明文）
	p.Config = mustJSON(encryptPolicyConfig(s.cipher, cfg))
	return p, nil
}

// ---------- 管理员全局策略 ----------

// ListGlobal 返回全部全局策略。
func (s *StorageService) ListGlobal(ctx context.Context) ([]StoragePolicyDTO, error) {
	list, err := s.store.Policies.ListByOwner(ctx, 0)
	if err != nil {
		return nil, err
	}
	out := make([]StoragePolicyDTO, 0, len(list))
	for i := range list {
		out = append(out, s.toDTO(ctx, &list[i]))
	}
	return out, nil
}

// CreateGlobal 新建全局策略。
func (s *StorageService) CreateGlobal(ctx context.Context, meta RequestMeta, actorID uint64, in StoragePolicyInput) (*StoragePolicyDTO, error) {
	p, err := s.buildPolicy(ctx, 0, in, nil)
	if err != nil {
		return nil, err
	}
	if p.IsDefault {
		if err := s.store.Policies.ClearDefault(ctx); err != nil {
			return nil, err
		}
	}
	if err := s.store.Policies.Create(ctx, p); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "storage.create", "storage_policy", p.ID, map[string]any{"name": p.Name, "driver": p.Driver})
	dto := s.toDTO(ctx, p)
	return &dto, nil
}

// UpdateGlobal 更新全局策略。
func (s *StorageService) UpdateGlobal(ctx context.Context, meta RequestMeta, actorID, id uint64, in StoragePolicyInput) (*StoragePolicyDTO, error) {
	existing, err := s.findPolicy(ctx, id, 0)
	if err != nil {
		return nil, err
	}
	p, err := s.buildPolicy(ctx, 0, in, existing)
	if err != nil {
		return nil, err
	}
	// 全局默认策略不允许被停用
	if existing.IsDefault && p.Status != model.PolicyStatusActive {
		return nil, validationError("默认存储策略不能停用")
	}
	if in.IsDefault && !existing.IsDefault && p.Status == model.PolicyStatusActive {
		if err := s.store.Policies.ClearDefault(ctx); err != nil {
			return nil, err
		}
		p.IsDefault = true
	}
	fields := map[string]any{
		"name": p.Name, "driver": p.Driver, "config": p.Config, "root_path": p.RootPath,
		"transfer_mode": p.TransferMode, "max_file_size": p.MaxFileSize, "chunk_size": p.ChunkSize,
		"status": p.Status, "is_default": p.IsDefault, "priority": p.Priority,
	}
	if err := s.store.Policies.UpdateFields(ctx, id, fields); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "storage.update", "storage_policy", id, map[string]any{"name": p.Name, "driver": p.Driver, "status": p.Status})
	updated, err := s.store.Policies.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := s.toDTO(ctx, updated)
	return &dto, nil
}

// DeleteGlobal 删除全局策略（存在文件引用或为默认策略时拒绝）。
func (s *StorageService) DeleteGlobal(ctx context.Context, meta RequestMeta, actorID, id uint64) error {
	p, err := s.findPolicy(ctx, id, 0)
	if err != nil {
		return err
	}
	if p.IsDefault {
		return conflictError(errs.CodePolicyNotFound, "默认存储策略不能删除")
	}
	count, err := s.store.Policies.CountFilesByPolicy(ctx, id)
	if err != nil {
		return err
	}
	if count > 0 {
		return conflictError(errs.CodePolicyNotFound, "该策略下仍有文件，无法删除")
	}
	if err := s.store.Policies.Delete(ctx, id); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "storage.delete", "storage_policy", id, map[string]any{"name": p.Name, "driver": p.Driver})
	return nil
}

// TestGlobal 测试全局策略连通性。
func (s *StorageService) TestGlobal(ctx context.Context, id uint64) error {
	p, err := s.findPolicy(ctx, id, 0)
	if err != nil {
		return err
	}
	return s.testPolicy(ctx, p)
}

// SetGlobalDefault 设置全局默认存储策略。
func (s *StorageService) SetGlobalDefault(ctx context.Context, meta RequestMeta, actorID, id uint64) (*StoragePolicyDTO, error) {
	p, err := s.findPolicy(ctx, id, 0)
	if err != nil {
		return nil, err
	}
	if p.Status != model.PolicyStatusActive {
		return nil, errs.ErrPolicyDisabled
	}
	if err := s.store.Policies.ClearDefault(ctx); err != nil {
		return nil, err
	}
	if err := s.store.Policies.UpdateFields(ctx, id, map[string]any{"is_default": true}); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "storage.set_default", "storage_policy", id, map[string]any{"name": p.Name})
	updated, err := s.store.Policies.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := s.toDTO(ctx, updated)
	return &dto, nil
}

// ---------- 用户个人存储 ----------

// ListForUser 返回用户可见的存储信息：仅本人个人存储 + 系统分配的可用空间汇总，
// 不返回管理员配置的全局存储池（名称、驱动、根路径、配置等均不下发给普通用户）。
func (s *StorageService) ListForUser(ctx context.Context, userID uint64) (*UserStorageListResult, error) {
	personalList, err := s.store.Policies.ListByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	isDefaultID := uint64(0)
	if u, uerr := s.store.Users.FindByID(ctx, userID); uerr == nil && u != nil {
		isDefaultID = u.DefaultPolicyID
	}
	items := make([]StoragePolicyDTO, 0, len(personalList))
	for i := range personalList {
		dto := s.toDTO(ctx, &personalList[i])
		// 个人策略的默认状态通过 users.default_policy_id 记录
		dto.IsDefault = personalList[i].OwnerID == userID && isDefaultID == personalList[i].ID
		items = append(items, dto)
	}
	// 系统分配可用空间：合并全局存储池配额（policy_id=0），不暴露具体池信息
	system := SystemStorageAllocationDTO{}
	quota := defaultQuotaBytes(ctx, s.store)
	if q, qerr := s.store.Quotas.Find(ctx, userID, 0); qerr == nil && q != nil {
		quota = q.QuotaBytes
		system.UsedBytes = q.UsedBytes
	}
	system.QuotaBytes = quota
	if quota == 0 {
		system.Unlimited = true
		system.AvailableBytes = 0
	} else {
		avail := quota - system.UsedBytes
		if avail < 0 {
			avail = 0
		}
		system.AvailableBytes = avail
	}
	return &UserStorageListResult{Items: items, System: system}, nil
}

// systemAllocation 汇总用户系统分配空间的配额与已用（供配额面板与存储页复用）。
func (s *StorageService) systemAllocation(ctx context.Context, userID uint64) (quotaBytes, usedBytes int64) {
	quotaBytes = defaultQuotaBytes(ctx, s.store)
	if q, err := s.store.Quotas.Find(ctx, userID, 0); err == nil && q != nil {
		quotaBytes = q.QuotaBytes
		usedBytes = q.UsedBytes
	}
	return quotaBytes, usedBytes
}

// CreatePersonal 创建用户个人存储（仅 s3 / openlist）。
func (s *StorageService) CreatePersonal(ctx context.Context, meta RequestMeta, userID uint64, in StoragePolicyInput) (*StoragePolicyDTO, error) {
	in.IsDefault = false
	p, err := s.buildPolicy(ctx, userID, in, nil)
	if err != nil {
		return nil, err
	}
	p.IsDefault = false
	if p.Status == "" {
		p.Status = model.PolicyStatusActive
	}
	if err := s.store.Policies.Create(ctx, p); err != nil {
		return nil, err
	}
	// 个人策略默认配额与全局默认配额一致（0 = 不限）
	_ = s.store.Quotas.Ensure(ctx, userID, p.ID, defaultQuotaBytes(ctx, s.store))
	writeAudit(ctx, s.store, s.logger, meta, userID, "storage.personal.create", "storage_policy", p.ID, map[string]any{"name": p.Name, "driver": p.Driver})
	dto := s.toDTO(ctx, p)
	return &dto, nil
}

// UpdatePersonal 更新用户个人存储。
func (s *StorageService) UpdatePersonal(ctx context.Context, meta RequestMeta, userID, id uint64, in StoragePolicyInput) (*StoragePolicyDTO, error) {
	existing, err := s.findPolicy(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	p, err := s.buildPolicy(ctx, userID, in, existing)
	if err != nil {
		return nil, err
	}
	p.IsDefault = false
	fields := map[string]any{
		"name": p.Name, "driver": p.Driver, "config": p.Config, "root_path": p.RootPath,
		"transfer_mode": p.TransferMode, "max_file_size": p.MaxFileSize, "chunk_size": p.ChunkSize,
		"status": p.Status, "is_default": false,
	}
	if err := s.store.Policies.UpdateFields(ctx, id, fields); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "storage.personal.update", "storage_policy", id, map[string]any{"name": p.Name, "driver": p.Driver, "status": p.Status})
	updated, err := s.store.Policies.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := s.toDTO(ctx, updated)
	return &dto, nil
}

// DeletePersonal 删除用户个人存储。
func (s *StorageService) DeletePersonal(ctx context.Context, meta RequestMeta, userID, id uint64) error {
	p, err := s.findPolicy(ctx, id, userID)
	if err != nil {
		return err
	}
	count, err := s.store.Policies.CountFilesByPolicy(ctx, id)
	if err != nil {
		return err
	}
	if count > 0 {
		return conflictError(errs.CodeInvalidTarget, "该存储下仍有文件，无法删除")
	}
	if u, err := s.store.Users.FindByID(ctx, userID); err == nil && u.DefaultPolicyID == id {
		return validationError("该存储为当前默认存储，请先切换默认存储后再删除")
	}
	if err := s.store.Policies.Delete(ctx, id); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "storage.personal.delete", "storage_policy", id, map[string]any{"name": p.Name, "driver": p.Driver})
	return nil
}

// TestPersonal 测试用户个人存储连通性。
func (s *StorageService) TestPersonal(ctx context.Context, userID, id uint64) error {
	p, err := s.findPolicy(ctx, id, userID)
	if err != nil {
		return err
	}
	return s.testPolicy(ctx, p)
}

// SetUserDefault 设置用户默认存储：
// policyID=0 表示使用系统分配空间（默认策略：按管理员配置的存储池顺序，一个池满后切换到下一个）；
// 传入本人个人存储 ID 表示优先写入个人存储；传入管理员全局池 ID 会被归一为系统分配（不暴露/不支持定向到具体全局池）。
func (s *StorageService) SetUserDefault(ctx context.Context, meta RequestMeta, userID, policyID uint64) (*UserDTO, error) {
	effectiveID := uint64(0)
	auditName := "系统分配空间"
	if policyID > 0 {
		p, err := s.store.Policies.FindByID(ctx, policyID)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrPolicyNotFound
			}
			return nil, err
		}
		if p.OwnerID == 0 {
			// 管理员全局存储池对普通用户不可见、不可指定：统一回退为系统分配
			effectiveID = 0
			auditName = "系统分配空间"
		} else {
			if p.OwnerID != userID {
				return nil, errs.ErrPolicyNotFound
			}
			if p.Status != model.PolicyStatusActive {
				return nil, errs.ErrPolicyDisabled
			}
			effectiveID = policyID
			auditName = p.Name
		}
	}
	if err := s.store.Users.UpdateFields(ctx, userID, map[string]any{"default_policy_id": effectiveID}); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "storage.user.set_default", "storage_policy", effectiveID, map[string]any{"name": auditName})
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	dto := toUserDTO(u)
	return &dto, nil
}

// testPolicy 实例化驱动并执行连通性测试。
func (s *StorageService) testPolicy(ctx context.Context, p *model.StoragePolicy) error {
	driver, err := storage.NewDriver(storage.PolicyConfig{
		PolicyID: p.ID, Driver: p.Driver, RootPath: p.RootPath, Config: decryptPolicyConfig(s.cipher, p.Config),
	})
	if err != nil {
		if errors.Is(err, storage.ErrDriverNotFound) {
			return errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用", err)
		}
		return errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway, "存储配置无效: "+err.Error(), err)
	}
	tester, ok := driver.(storage.Tester)
	if !ok {
		return nil
	}
	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := tester.Test(testCtx); err != nil {
		return errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway, "连接测试失败: "+truncate(err.Error(), 200), err)
	}
	return nil
}
