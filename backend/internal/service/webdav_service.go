package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

const (
	// webDAVCredentialPrefix 设备凭据前缀（便于识别与解析凭据 ID：plwd_<id>_<secret>）。
	webDAVCredentialPrefix = "plwd_"
	// maxWebDAVDevices 单用户最多保留的未吊销设备凭据数。
	maxWebDAVDevices         = 20
	maxWebDAVDeviceNameRunes = 64
	webDAVEndpointPath       = "/webdav"
)

// WebDAVService 负责个人 WebDAV 开关与设备凭据管理（/users/me/webdav）。
// WebDAV Basic 认证校验（含凭据解析 / 缓存 / 最近使用记录）在 AuthService.VerifyWebDAVBasic 中实现。
type WebDAVService struct {
	store  *repository.Store
	hasher *auth.PasswordHasher
	logger *slog.Logger
}

// NewWebDAVService 创建 WebDAV 管理服务。
func NewWebDAVService(store *repository.Store, hasher *auth.PasswordHasher, logger *slog.Logger) *WebDAVService {
	return &WebDAVService{store: store, hasher: hasher, logger: logger}
}

// Overview 返回 WebDAV 开关状态、连接用户名、路径与未吊销设备列表。
func (s *WebDAVService) Overview(ctx context.Context, userID uint64) (*WebDAVOverview, error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	creds, err := s.store.WebDAV.ListActiveByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	devices := make([]WebDAVDeviceDTO, 0, len(creds))
	for i := range creds {
		devices = append(devices, toWebDAVDeviceDTO(&creds[i]))
	}
	return &WebDAVOverview{
		Enabled:  u.WebDAVEnabled,
		Username: u.Username,
		Path:     webDAVEndpointPath,
		Devices:  devices,
	}, nil
}

// SetEnabled 开启 / 关闭当前用户的 WebDAV 服务。关闭后所有设备立即无法认证，已生成凭据保留（重新开启后恢复可用）。
func (s *WebDAVService) SetEnabled(ctx context.Context, userID uint64, meta RequestMeta, enabled bool) (*WebDAVOverview, error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	if u.WebDAVEnabled != enabled {
		if err := s.store.Users.UpdateFields(ctx, userID, map[string]any{"webdav_enabled": enabled}); err != nil {
			return nil, err
		}
		writeAudit(ctx, s.store, s.logger, meta, userID, "webdav.toggle", "user", userID, map[string]any{"enabled": enabled})
	}
	return s.Overview(ctx, userID)
}

// CreateDevice 创建设备凭据：返回仅本次可见的专用密码（plwd_<id>_<secret>），数据库只保存 secret 的 Argon2 哈希。
func (s *WebDAVService) CreateDevice(ctx context.Context, userID uint64, meta RequestMeta, rawName string) (*WebDAVCreateResult, error) {
	name, err := normalizeWebDAVDeviceName(rawName)
	if err != nil {
		return nil, err
	}
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	if !u.WebDAVEnabled {
		return nil, validationError("请先开启 WebDAV 服务后再添加设备")
	}
	count, err := s.store.WebDAV.CountActiveByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if count >= maxWebDAVDevices {
		return nil, validationError(fmt.Sprintf("最多保留 %d 个 WebDAV 设备，请先吊销不再使用的设备", maxWebDAVDevices))
	}
	secret, err := generateWebDAVSecret()
	if err != nil {
		return nil, err
	}
	hash, err := s.hasher.Hash(secret)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	cred := &model.WebDAVCredential{
		UserID:       userID,
		Name:         name,
		PasswordHash: hash,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.WebDAV.CreateCredential(ctx, cred); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "webdav.device_create", "webdav_device", cred.ID, map[string]any{"name": name})
	return &WebDAVCreateResult{
		Device:   toWebDAVDeviceDTO(cred),
		Username: u.Username,
		Password: formatWebDAVToken(cred.ID, secret),
	}, nil
}

// RenameDevice 重命名未吊销的设备凭据。
func (s *WebDAVService) RenameDevice(ctx context.Context, userID, id uint64, meta RequestMeta, rawName string) (*WebDAVDeviceDTO, error) {
	name, err := normalizeWebDAVDeviceName(rawName)
	if err != nil {
		return nil, err
	}
	if err := s.store.WebDAV.UpdateActiveCredentialFields(ctx, userID, id, map[string]any{"name": name}); err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrWebDAVDeviceNotFound
		}
		return nil, err
	}
	cred, err := s.store.WebDAV.FindActiveCredentialForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrWebDAVDeviceNotFound
		}
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "webdav.device_rename", "webdav_device", id, map[string]any{"name": name})
	dto := toWebDAVDeviceDTO(cred)
	return &dto, nil
}

// RevokeDevice 吊销设备凭据：立即失效（认证缓存每次命中仍会实时检查吊销状态）。
func (s *WebDAVService) RevokeDevice(ctx context.Context, userID, id uint64, meta RequestMeta) error {
	hit, err := s.store.WebDAV.RevokeCredential(ctx, userID, id, time.Now())
	if err != nil {
		return err
	}
	if !hit {
		return errs.ErrWebDAVDeviceNotFound
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "webdav.device_revoke", "webdav_device", id, nil)
	return nil
}

func normalizeWebDAVDeviceName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", validationError("请输入设备名称")
	}
	if utf8.RuneCountInString(name) > maxWebDAVDeviceNameRunes {
		return "", validationError("设备名称不能超过 64 个字符")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", validationError("设备名称包含非法字符")
		}
	}
	return name, nil
}

func toWebDAVDeviceDTO(c *model.WebDAVCredential) WebDAVDeviceDTO {
	return WebDAVDeviceDTO{
		ID:             c.ID,
		Name:           c.Name,
		LastUsedAt:     c.LastUsedAt,
		LastIP:         c.LastIP,
		LastIPLocation: c.LastIPLocation,
		LastUserAgent:  c.LastUserAgent,
		CreatedAt:      c.CreatedAt,
	}
}

// generateWebDAVSecret 生成 256 位随机设备密钥（base64url，43 个字符）。
func generateWebDAVSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成 WebDAV 设备密钥: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func formatWebDAVToken(credID uint64, secret string) string {
	return fmt.Sprintf("%s%d_%s", webDAVCredentialPrefix, credID, secret)
}

// parseWebDAVToken 解析设备凭据 plwd_<id>_<secret>，返回凭据 ID 与密钥部分。
func parseWebDAVToken(token string) (uint64, string, bool) {
	if !strings.HasPrefix(token, webDAVCredentialPrefix) {
		return 0, "", false
	}
	rest := strings.TrimPrefix(token, webDAVCredentialPrefix)
	idPart, secret, ok := strings.Cut(rest, "_")
	if !ok || idPart == "" || secret == "" {
		return 0, "", false
	}
	id, err := strconv.ParseUint(idPart, 10, 64)
	if err != nil || id == 0 {
		return 0, "", false
	}
	return id, secret, true
}
