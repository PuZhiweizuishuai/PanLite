package service

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

const (
	maxAvatarBytes = 2 << 20 // 2MB：客户端已用 canvas 裁剪为小尺寸头像
	maxBioRunes    = 500
	maxNickname    = 64
	maxPassword    = 128
)

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$`)
	roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)
)

// UserService 负责个人资料、头像、偏好与配额查询（/users/me）。
type UserService struct {
	cfg      *config.Config
	store    *repository.Store
	rbac     *auth.RBAC
	settings *SettingService
	logger   *slog.Logger
}

// NewUserService 创建个人用户服务。
func NewUserService(cfg *config.Config, store *repository.Store, rbac *auth.RBAC, settings *SettingService, logger *slog.Logger) *UserService {
	return &UserService{cfg: cfg, store: store, rbac: rbac, settings: settings, logger: logger}
}

// Profile 返回用户资料 + 角色 + 权限点。
func (s *UserService) Profile(ctx context.Context, userID uint64) (*Profile, error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	roles, err := s.store.Users.GetRolesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	perms, err := s.rbac.GetUserPermissions(userID)
	if err != nil {
		return nil, err
	}
	profile := buildProfile(u, roles, perms)
	if s.settings != nil {
		profile.ChatEnabled = s.settings.ChatEnabled(ctx)
		profile.ShareDirectEnabled = s.settings.ShareDirectEnabled(ctx)
		profile.OfflineEnabled = s.settings.OfflineEnabled(ctx)
	}
	return profile, nil
}

func buildProfile(u *model.User, roles []model.Role, perms []auth.Permission) *Profile {
	roleBriefs := make([]RoleBrief, 0, len(roles))
	for _, role := range roles {
		roleBriefs = append(roleBriefs, RoleBrief{ID: role.ID, Name: role.Name, DisplayName: role.DisplayName})
	}
	keys := make([]string, 0, len(perms))
	for _, p := range perms {
		keys = append(keys, p.Key())
	}
	return &Profile{UserDTO: toUserDTO(u), Roles: roleBriefs, Permissions: keys}
}

// UpdateProfileInput 是 PUT /users/me 的输入（nil 表示不修改）。
type UpdateProfileInput struct {
	Nickname *string
	Bio      *string
	Email    *string
}

// UpdateProfile 修改昵称 / 简介 / 邮箱。
func (s *UserService) UpdateProfile(ctx context.Context, userID uint64, meta RequestMeta, in UpdateProfileInput) (*Profile, error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	fields := map[string]any{}
	if in.Nickname != nil {
		nickname := strings.TrimSpace(*in.Nickname)
		if nickname == "" || utf8.RuneCountInString(nickname) > maxNickname {
			return nil, validationError("昵称长度需为 1-64 个字符")
		}
		fields["nickname"] = nickname
	}
	if in.Bio != nil {
		bio := strings.TrimSpace(*in.Bio)
		if utf8.RuneCountInString(bio) > maxBioRunes {
			return nil, validationError("简介不能超过 500 个字符")
		}
		fields["bio"] = bio
	}
	if in.Email != nil {
		email := strings.ToLower(strings.TrimSpace(*in.Email))
		if email == "" {
			fields["email"] = nil
			fields["email_verified_at"] = nil
			// 邮箱被清空时自动关闭邮箱二次验证，避免登录时收不到验证码
			if u.Email2FAEnabled {
				fields["email_2fa_enabled"] = false
			}
		} else {
			if err := validateEmail(email); err != nil {
				return nil, err
			}
			taken, err := s.store.Users.ExistsEmail(ctx, email, userID)
			if err != nil {
				return nil, err
			}
			if taken {
				return nil, errs.ErrEmailTaken
			}
			if u.Email == nil || *u.Email != email {
				fields["email_verified_at"] = nil
				// 更换邮箱后需重新验证并开启，自动关闭原邮箱的二次验证
				if u.Email2FAEnabled {
					fields["email_2fa_enabled"] = false
				}
			}
			fields["email"] = email
		}
	}
	if len(fields) > 0 {
		if err := s.store.Users.UpdateFields(ctx, userID, fields); err != nil {
			return nil, err
		}
		writeAudit(ctx, s.store, s.logger, meta, userID, "user.update_profile", "user", userID, map[string]any{"fields": mapKeys(fields)})
	}
	return s.Profile(ctx, userID)
}

// UpdatePreferencesInput 是 PUT /users/me/preferences 的输入（nil 表示不修改）。
type UpdatePreferencesInput struct {
	Theme           *string
	Language        *string
	DefaultView     *string
	DefaultPolicyID *uint64
}

// UpdatePreferences 修改主题 / 语言 / 默认视图 / 默认存储偏好。
func (s *UserService) UpdatePreferences(ctx context.Context, userID uint64, meta RequestMeta, in UpdatePreferencesInput) (*Profile, error) {
	fields := map[string]any{}
	if in.Theme != nil {
		switch *in.Theme {
		case model.ThemeLight, model.ThemeDark, model.ThemeSystem:
			fields["theme"] = *in.Theme
		default:
			return nil, validationError("主题仅支持 light / dark / system")
		}
	}
	if in.Language != nil {
		switch *in.Language {
		case model.LanguageZhCN, model.LanguageEn:
			fields["language"] = *in.Language
		default:
			return nil, validationError("语言仅支持 zh-CN / en")
		}
	}
	if in.DefaultView != nil {
		switch *in.DefaultView {
		case model.ViewList, model.ViewGrid:
			fields["default_view"] = *in.DefaultView
		default:
			return nil, validationError("默认视图仅支持 list / grid")
		}
	}
	if in.DefaultPolicyID != nil {
		pid := *in.DefaultPolicyID
		if pid == 0 {
			// 0 表示使用系统分配空间
			fields["default_policy_id"] = uint64(0)
		} else {
			policy, err := s.store.Policies.FindByID(ctx, pid)
			if err != nil {
				if repository.IsNotFound(err) {
					return nil, errs.ErrPolicyNotFound
				}
				return nil, err
			}
			if policy.OwnerID == 0 {
				// 管理员全局存储池对普通用户不可见，统一归一为系统分配
				fields["default_policy_id"] = uint64(0)
			} else {
				if policy.OwnerID != userID {
					return nil, errs.ErrPolicyNotFound
				}
				if policy.Status != model.PolicyStatusActive {
					return nil, errs.ErrPolicyDisabled
				}
				fields["default_policy_id"] = policy.ID
			}
		}
	}
	if len(fields) > 0 {
		if err := s.store.Users.UpdateFields(ctx, userID, fields); err != nil {
			return nil, err
		}
		writeAudit(ctx, s.store, s.logger, meta, userID, "user.update_preferences", "user", userID, map[string]any{"fields": mapKeys(fields)})
	}
	return s.Profile(ctx, userID)
}

// UpdateAvatar 保存客户端裁剪后的头像图片（服务端不做图像处理），只接受常见位图格式。
func (s *UserService) UpdateAvatar(ctx context.Context, userID uint64, meta RequestMeta, data []byte) (*Profile, error) {
	if len(data) == 0 {
		return nil, validationError("头像文件为空")
	}
	if len(data) > maxAvatarBytes {
		return nil, validationError("头像不能超过 2MB")
	}
	contentType := http.DetectContentType(data)
	ext, ok := avatarExtensions[contentType]
	if !ok {
		return nil, validationError("头像仅支持 PNG / JPEG / WebP / GIF 图片")
	}
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	dir := s.cfg.Storage.AvatarDir
	if dir == "" {
		dir = "./data/avatars"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建头像目录: %w", err)
	}
	key := fmt.Sprintf("u%d_%d.%s", userID, time.Now().UnixNano(), ext)
	tmpFile, err := os.CreateTemp(dir, ".avatar-*")
	if err != nil {
		return nil, fmt.Errorf("创建头像临时文件: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("写入头像文件: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("关闭头像文件: %w", err)
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, key)); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("保存头像文件: %w", err)
	}
	oldKey := u.Avatar
	if err := s.store.Users.UpdateFields(ctx, userID, map[string]any{"avatar": key}); err != nil {
		_ = os.Remove(filepath.Join(dir, key))
		return nil, err
	}
	if oldKey != "" && filepath.Base(oldKey) == oldKey {
		_ = os.Remove(filepath.Join(dir, oldKey))
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "user.update_avatar", "user", userID, nil)
	return s.Profile(ctx, userID)
}

var avatarExtensions = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/webp": "webp",
	"image/gif":  "gif",
}

var avatarContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
}

// AvatarFile 返回用户头像文件的路径与 Content-Type（用于 GET /avatars/:id）。
func (s *UserService) AvatarFile(ctx context.Context, userID uint64) (path string, contentType string, err error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return "", "", errs.ErrResourceNotFound
		}
		return "", "", err
	}
	if u.Avatar == "" || filepath.Base(u.Avatar) != u.Avatar || !strings.HasPrefix(u.Avatar, fmt.Sprintf("u%d_", userID)) {
		return "", "", errs.ErrResourceNotFound
	}
	dir := s.cfg.Storage.AvatarDir
	if dir == "" {
		dir = "./data/avatars"
	}
	contentType, ok := avatarContentTypes[strings.ToLower(filepath.Ext(u.Avatar))]
	if !ok {
		return "", "", errs.ErrResourceNotFound
	}
	path = filepath.Join(dir, u.Avatar)
	if info, statErr := os.Stat(path); statErr != nil || info.IsDir() {
		return "", "", errs.ErrResourceNotFound
	}
	return path, contentType, nil
}

// Quota 返回用户可见的配额与已用：
// - 一项「系统分配空间」（合并管理员全局存储池的配额，不暴露具体池信息）；
// - 用户本人启用中的个人存储各自配额（如配置了个人 S3 / OpenList）。
// 合计 = 上述各项之和（0 = 不限）。
func (s *UserService) Quota(ctx context.Context, userID uint64) (*QuotaSummary, error) {
	quotas, err := s.store.Quotas.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	byPolicy := make(map[uint64]model.UserQuota, len(quotas))
	for _, q := range quotas {
		byPolicy[q.PolicyID] = q
	}
	defQuota := defaultQuotaBytes(ctx, s.store)

	summary := &QuotaSummary{Items: make([]QuotaItem, 0, 1)}
	// 1) 系统分配空间（全局池配额合并键 policy_id=0）
	sysQuota := defQuota
	sysUsed := int64(0)
	if q, ok := byPolicy[0]; ok {
		sysQuota = q.QuotaBytes
		sysUsed = q.UsedBytes
	}
	sysItem := QuotaItem{
		PolicyID:   0,
		PolicyName: "系统分配空间",
		Driver:     "system",
		QuotaBytes: sysQuota,
		UsedBytes:  sysUsed,
		Unlimited:  sysQuota == 0,
		IsSystem:   true,
	}
	if sysItem.Unlimited {
		sysItem.AvailableBytes = 0
	} else if avail := sysQuota - sysUsed; avail > 0 {
		sysItem.AvailableBytes = avail
	}
	summary.Items = append(summary.Items, sysItem)
	summary.TotalUsedBytes += sysUsed
	if sysItem.Unlimited {
		summary.Unlimited = true
	} else {
		summary.TotalQuotaBytes += sysQuota
	}
	// 2) 用户个人存储（仅本人且启用中的策略）
	personalPolicies, err := s.store.Policies.ListByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, p := range personalPolicies {
		if p.Status != model.PolicyStatusActive {
			continue
		}
		quota := defQuota
		used := int64(0)
		if q, ok := byPolicy[p.ID]; ok {
			quota = q.QuotaBytes
			used = q.UsedBytes
		}
		item := QuotaItem{
			PolicyID:   p.ID,
			PolicyName: p.Name,
			Driver:     p.Driver,
			QuotaBytes: quota,
			UsedBytes:  used,
			Unlimited:  quota == 0,
		}
		if !item.Unlimited {
			if avail := quota - used; avail > 0 {
				item.AvailableBytes = avail
			}
		}
		summary.Items = append(summary.Items, item)
		summary.TotalUsedBytes += used
		if item.Unlimited {
			summary.Unlimited = true
		} else {
			summary.TotalQuotaBytes += quota
		}
	}
	if summary.Unlimited {
		summary.TotalQuotaBytes = 0
	}
	return summary, nil
}

// validateUsername 校验用户名格式（3-32 位字母数字及 _ . -，首字符为字母或数字）。
func validateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return validationError("用户名需为 3-32 位字母、数字或 _ . -，且以字母或数字开头")
	}
	return nil
}

// validateEmail 校验邮箱格式。
func validateEmail(email string) error {
	if len(email) > 255 {
		return validationError("邮箱长度不能超过 255 个字符")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || !strings.Contains(email, "@") {
		return validationError("邮箱格式不正确")
	}
	return nil
}

// validatePassword 校验密码长度策略（最小长度为系统设置，管理后台修改后即时生效）。
func (s *UserService) validatePassword(ctx context.Context, password string) error {
	var minLen int
	if s.settings != nil {
		minLen = s.settings.PasswordMinLength(ctx)
	} else {
		minLen = s.cfg.Auth.PasswordMinLength
	}
	if minLen <= 0 {
		minLen = 8
	}
	n := utf8.RuneCountInString(password)
	if n < minLen {
		return validationError(fmt.Sprintf("密码长度至少 %d 位", minLen))
	}
	if n > maxPassword {
		return validationError("密码长度不能超过 128 位")
	}
	if strings.TrimSpace(password) == "" {
		return validationError("密码不能全为空白字符")
	}
	return nil
}

func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
