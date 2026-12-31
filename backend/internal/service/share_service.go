package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

const (
	shareUnlockTTL       = 2 * time.Hour
	sharePasswordMaxLen  = 64
	shareDefaultPageSize = 50
)

// ShareTargetInput 是创建 / 更新内部分享的目标输入。
type ShareTargetInput struct {
	TargetType string `json:"target_type"`
	TargetID   uint64 `json:"target_id"`
	Permission string `json:"permission"`
}

// CreateShareInput 是 POST /shares 的输入。
type CreateShareInput struct {
	FileID        uint64
	Kind          string
	Password      string
	ExpireDays    *int
	ExpiresAt     *time.Time
	MaxDownloads  *int
	AllowPreview  *bool
	AllowDownload *bool
	Targets       []ShareTargetInput
}

// UpdateShareInput 是 PUT /shares/:id 的输入（nil 表示不修改）。
type UpdateShareInput struct {
	Password      *string
	ExpireDays    *int
	MaxDownloads  *int
	AllowPreview  *bool
	AllowDownload *bool
	Targets       *[]ShareTargetInput
}

// ShareTargetDTO 是分享目标的展示结构。
type ShareTargetDTO struct {
	TargetType  string `json:"target_type"`
	TargetID    uint64 `json:"target_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Permission  string `json:"permission"`
}

// ShareDTO 是分享记录的展示结构（我分享的 / 共享给我）。
type ShareDTO struct {
	ID            uint64           `json:"id"`
	Token         string           `json:"token"`
	Kind          string           `json:"kind"`
	Status        string           `json:"status"`
	FileID        uint64           `json:"file_id"`
	FileName      string           `json:"file_name"`
	FileKind      string           `json:"file_kind"`
	FileSize      int64            `json:"file_size"`
	OwnerID       uint64           `json:"owner_id"`
	OwnerName     string           `json:"owner_name"`
	HasPassword   bool             `json:"has_password"`
	ExpiresAt     *time.Time       `json:"expires_at"`
	Expired       bool             `json:"expired"`
	MaxDownloads  int              `json:"max_downloads"`
	DownloadCount int              `json:"download_count"`
	ViewCount     int              `json:"view_count"`
	AllowPreview  bool             `json:"allow_preview"`
	AllowDownload bool             `json:"allow_download"`
	Targets       []ShareTargetDTO `json:"targets"`
	Permission    string           `json:"permission,omitempty"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// PublicShareMeta 是公开分享落地页的元信息（不含敏感字段）。
type PublicShareMeta struct {
	Token         string     `json:"token"`
	Kind          string     `json:"kind"`
	FileName      string     `json:"file_name"`
	FileKind      string     `json:"file_kind"`
	FileSize      int64      `json:"file_size"`
	OwnerName     string     `json:"owner_name"`
	NeedPassword  bool       `json:"need_password"`
	AllowPreview  bool       `json:"allow_preview"`
	AllowDownload bool       `json:"allow_download"`
	MaxDownloads  int        `json:"max_downloads"`
	DownloadCount int        `json:"download_count"`
	ViewCount     int        `json:"view_count"`
	ExpiresAt     *time.Time `json:"expires_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

// ShareBrowseResult 是分享内浏览文件夹的返回结构。
type ShareBrowseResult struct {
	Share       PublicShareMeta `json:"share"`
	ParentID    uint64          `json:"parent_id"`
	Breadcrumbs []BreadcrumbDTO `json:"breadcrumbs"`
	Items       []FileItem      `json:"items"`
	Total       int64           `json:"total"`
	Page        int             `json:"page"`
	PageSize    int             `json:"page_size"`
	TotalPages  int             `json:"total_pages"`
}

// ShareLogDTO 是分享访问日志项。
type ShareLogDTO struct {
	ID         uint64    `json:"id"`
	ShareID    uint64    `json:"share_id"`
	IP         string    `json:"ip"`
	IPLocation string    `json:"ip_location"`
	UA         string    `json:"ua"`
	Action     string    `json:"action"`
	CreatedAt  time.Time `json:"created_at"`
}

// ShareUnlockResult 是 POST /public/shares/:token/unlock 的返回。
type ShareUnlockResult struct {
	ShareToken string `json:"share_token"`
	TokenType  string `json:"token_type"`
	ExpiresIn  int64  `json:"expires_in"`
}

// ShareService 负责公开 / 内部分享的创建、管理、访问控制与公开落地页访问（docs/04 §3.7、docs/07 §5）。
type ShareService struct {
	cfg      *config.Config
	store    *repository.Store
	settings *SettingService // 分享默认有效期 / 最大下载次数 / 直链分享开关热生效
	hasher   *auth.PasswordHasher
	signer   *auth.ResourceSigner
	rbac     *auth.RBAC // 直链分享独立权限 share:direct 校验
	files    *FileService
	logger   *slog.Logger
}

// NewShareService 创建分享服务。
func NewShareService(cfg *config.Config, store *repository.Store, files *FileService, settings *SettingService, logger *slog.Logger) *ShareService {
	if logger == nil {
		logger = slog.Default()
	}
	return &ShareService{
		cfg:      cfg,
		store:    store,
		settings: settings,
		hasher:   auth.NewPasswordHasher(cfg.Auth.Argon2),
		files:    files,
		logger:   logger,
	}
}

// SetResourceSigner 注入分享解锁令牌 / 资源签名器。
func (s *ShareService) SetResourceSigner(signer *auth.ResourceSigner) {
	s.signer = signer
}

// SetRBAC 注入 RBAC（用于直链分享独立权限 share:direct 校验）。
func (s *ShareService) SetRBAC(rbac *auth.RBAC) {
	s.rbac = rbac
}

func normalizeShareKind(raw string) (string, error) {
	kind := strings.ToLower(strings.TrimSpace(raw))
	if kind == "" {
		return model.ShareKindPublic, nil
	}
	if kind != model.ShareKindPublic && kind != model.ShareKindInternal && kind != model.ShareKindDirect {
		return "", validationError("kind 仅支持 public / internal / direct")
	}
	return kind, nil
}

// requireDirectShareCapability 校验直链分享能力：需具备独立权限 share:direct 且管理后台已开启直链分享总开关。
func (s *ShareService) requireDirectShareCapability(ctx context.Context, userID uint64) error {
	if s.rbac == nil {
		return errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "分享权限校验未初始化", fmt.Errorf("rbac not configured"))
	}
	ok, err := s.rbac.Enforce(userID, "share", "direct")
	if err != nil {
		return err
	}
	if !ok {
		return errs.WithMessage(errs.ErrNoPermission, "没有直链分享权限")
	}
	if s.settings == nil || !s.settings.ShareDirectEnabled(ctx) {
		return errs.ErrShareDirectOff
	}
	return nil
}

func generateShareToken(nBytes int) (string, error) {
	if nBytes < 12 {
		nBytes = 12
	}
	if nBytes > 24 {
		nBytes = 24
	}
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("生成分享 token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// resolveCreateExpiry 计算创建时的有效期：显式 expires_at 优先；否则按 expire_days（缺省取系统设置默认天数，<=0 表示永久）。
func (s *ShareService) resolveCreateExpiry(ctx context.Context, expireDays *int, expiresAt *time.Time) (*time.Time, error) {
	if expiresAt != nil {
		if !expiresAt.After(time.Now()) {
			return nil, validationError("有效期必须晚于当前时间")
		}
		t := *expiresAt
		return &t, nil
	}
	days := s.defaultExpireDays(ctx)
	if expireDays != nil {
		days = *expireDays
	}
	if days <= 0 {
		return nil, nil
	}
	if days > 3650 {
		return nil, validationError("有效期不能超过 3650 天")
	}
	t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	return &t, nil
}

// defaultExpireDays 返回分享默认有效期（系统设置优先，回退 config）。
func (s *ShareService) defaultExpireDays(ctx context.Context) int {
	if s.settings != nil {
		return s.settings.ShareDefaultExpireDays(ctx)
	}
	return s.cfg.Share.DefaultExpireDays
}

// defaultMaxDownloads 返回分享默认最大下载次数（系统设置优先，回退 config）。
func (s *ShareService) defaultMaxDownloads(ctx context.Context) int {
	if s.settings != nil {
		return s.settings.ShareMaxDownloads(ctx)
	}
	return s.cfg.Share.MaxDownloads
}

// validateTargets 校验并规范化内部分享目标（去重；重复目标取更高权限）。
func (s *ShareService) validateTargets(ctx context.Context, ownerID uint64, raw []ShareTargetInput) ([]model.ShareTarget, error) {
	if len(raw) == 0 {
		return nil, validationError("内部分享至少需要一个目标用户或角色")
	}
	seen := map[string]int{}
	out := make([]model.ShareTarget, 0, len(raw))
	for _, t := range raw {
		ttype := strings.ToLower(strings.TrimSpace(t.TargetType))
		perm := strings.ToLower(strings.TrimSpace(t.Permission))
		if perm == "" {
			perm = model.SharePermissionView
		}
		if perm != model.SharePermissionView && perm != model.SharePermissionEdit {
			return nil, validationError("目标权限仅支持 view / edit")
		}
		if t.TargetID == 0 {
			return nil, validationError("目标 ID 非法")
		}
		switch ttype {
		case model.ShareTargetUser:
			if t.TargetID == ownerID {
				return nil, validationError("不能将分享目标设置为创建者自己")
			}
			if _, err := s.store.Users.FindByID(ctx, t.TargetID); err != nil {
				if repository.IsNotFound(err) {
					return nil, validationError("目标用户不存在")
				}
				return nil, err
			}
		case model.ShareTargetRole:
			if _, err := s.store.Roles.FindByID(ctx, t.TargetID); err != nil {
				if repository.IsNotFound(err) {
					return nil, validationError("目标角色不存在")
				}
				return nil, err
			}
		default:
			return nil, validationError("目标类型仅支持 user / role")
		}
		key := fmt.Sprintf("%s:%d", ttype, t.TargetID)
		if idx, ok := seen[key]; ok {
			if perm == model.SharePermissionEdit {
				out[idx].Permission = model.SharePermissionEdit
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, model.ShareTarget{TargetType: ttype, TargetID: t.TargetID, Permission: perm})
	}
	return out, nil
}

func (s *ShareService) hashSharePassword(password string) (*string, error) {
	pw := strings.TrimSpace(password)
	if pw == "" {
		return nil, nil
	}
	if len(pw) > sharePasswordMaxLen {
		return nil, validationError("分享密码不能超过 64 个字符")
	}
	hash, err := s.hasher.Hash(pw)
	if err != nil {
		return nil, err
	}
	return &hash, nil
}

// CreateShare 创建公开或内部分享（POST /shares）。
func (s *ShareService) CreateShare(ctx context.Context, userID uint64, meta RequestMeta, in CreateShareInput) (*ShareDTO, error) {
	kind, err := normalizeShareKind(in.Kind)
	if err != nil {
		return nil, err
	}
	f, err := s.store.Files.FindByIDForUser(ctx, userID, in.FileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if checker, err := s.files.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil && checker.InSubtree(ctx, f.ID) {
		return nil, forbiddenError("隐私空间及其内容不可分享")
	}
	isDirect := kind == model.ShareKindDirect
	if isDirect {
		// 直链分享：独立权限 share:direct + 管理后台总开关，仅支持单文件，不支持密码 / 下载次数限制 / 共享目标。
		if err := s.requireDirectShareCapability(ctx, userID); err != nil {
			return nil, err
		}
		if f.Kind != model.FileKindFile {
			return nil, validationError("直链分享仅支持单个文件，不支持文件夹")
		}
		if strings.TrimSpace(in.Password) != "" {
			return nil, validationError("直链分享不支持访问密码")
		}
		if in.MaxDownloads != nil && *in.MaxDownloads != 0 {
			return nil, validationError("直链分享不支持限制下载次数")
		}
		if len(in.Targets) > 0 {
			return nil, validationError("直链分享不支持设置共享目标")
		}
	}
	expiresAt, err := s.resolveCreateExpiry(ctx, in.ExpireDays, in.ExpiresAt)
	if err != nil {
		return nil, err
	}
	maxDownloads := s.defaultMaxDownloads(ctx)
	if in.MaxDownloads != nil {
		maxDownloads = *in.MaxDownloads
	}
	if maxDownloads < 0 {
		return nil, validationError("最大下载次数不能为负数")
	}
	allowPreview := true
	if in.AllowPreview != nil {
		allowPreview = *in.AllowPreview
	}
	allowDownload := true
	if in.AllowDownload != nil {
		allowDownload = *in.AllowDownload
	}
	passwordHash, err := s.hashSharePassword(in.Password)
	if err != nil {
		return nil, err
	}
	if isDirect {
		maxDownloads = 0
		allowPreview = true
		allowDownload = true
		passwordHash = nil
	}
	var targets []model.ShareTarget
	if kind == model.ShareKindInternal {
		targets, err = s.validateTargets(ctx, userID, in.Targets)
		if err != nil {
			return nil, err
		}
	}
	tokenLen := s.cfg.Share.TokenLength
	if tokenLen <= 0 {
		tokenLen = 16
	}
	token, err := generateShareToken(tokenLen)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	share := &model.Share{
		Token:         token,
		UserID:        userID,
		FileID:        f.ID,
		Kind:          kind,
		PasswordHash:  passwordHash,
		ExpiresAt:     expiresAt,
		MaxDownloads:  maxDownloads,
		AllowPreview:  allowPreview,
		AllowDownload: allowDownload,
		Status:        model.ShareStatusActive,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Shares.Create(ctx, share); err != nil {
			return err
		}
		if len(targets) > 0 {
			if err := tx.Shares.ReplaceTargets(ctx, share.ID, targets); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "share.create", "share", share.ID, map[string]any{
		"file_id": f.ID, "kind": kind, "has_password": passwordHash != nil, "expires_at": expiresAt, "targets": len(targets),
	})
	dto, err := s.buildShareDTO(ctx, share, targets, "")
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// ShareTargetCandidate 是内部分享可选目标（用户 / 角色）。
type ShareTargetCandidate struct {
	TargetType  string `json:"target_type"`
	TargetID    uint64 `json:"target_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

// ListTargets 返回内部分享可选的目标用户与角色（排除自己；供前端目标选择器使用）。
func (s *ShareService) ListTargets(ctx context.Context, userID uint64) (map[string][]ShareTargetCandidate, error) {
	users, _, err := s.store.Users.List(ctx, repository.ListParams{Status: model.UserStatusActive, Page: 1, PageSize: 500})
	if err != nil {
		return nil, err
	}
	userItems := make([]ShareTargetCandidate, 0, len(users))
	for i := range users {
		u := &users[i]
		if u.ID == userID {
			continue
		}
		userItems = append(userItems, ShareTargetCandidate{
			TargetType: model.ShareTargetUser, TargetID: u.ID, Name: u.Username, DisplayName: displayUserName(u),
		})
	}
	roles, err := s.store.Roles.List(ctx)
	if err != nil {
		return nil, err
	}
	roleItems := make([]ShareTargetCandidate, 0, len(roles))
	for i := range roles {
		r := &roles[i]
		roleItems = append(roleItems, ShareTargetCandidate{
			TargetType: model.ShareTargetRole, TargetID: r.ID, Name: r.Name, DisplayName: r.DisplayName,
		})
	}
	return map[string][]ShareTargetCandidate{"users": userItems, "roles": roleItems}, nil
}

// ListShares 分页列出当前用户创建的分享（GET /shares）。
func (s *ShareService) ListShares(ctx context.Context, userID uint64, kind, status string, page, pageSize int) (*PageResult[ShareDTO], error) {
	page, pageSize = normalizePage(page, pageSize)
	if strings.TrimSpace(kind) != "" {
		k, err := normalizeShareKind(kind)
		if err != nil {
			return nil, err
		}
		kind = k
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && status != model.ShareStatusActive && status != model.ShareStatusRevoked {
		return nil, validationError("status 仅支持 active / revoked")
	}
	shares, total, err := s.store.Shares.ListByUser(ctx, userID, kind, status, page, pageSize)
	if err != nil {
		return nil, err
	}
	ids := make([]uint64, 0, len(shares))
	for i := range shares {
		ids = append(ids, shares[i].ID)
	}
	targetsMap, err := s.store.Shares.ListTargetsByShareIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]ShareDTO, 0, len(shares))
	for i := range shares {
		dto, err := s.buildShareDTO(ctx, &shares[i], targetsMap[shares[i].ID], "")
		if err != nil {
			return nil, err
		}
		items = append(items, dto)
	}
	return &PageResult[ShareDTO]{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// UpdateShare 修改分享设置（PUT /shares/:id）。
func (s *ShareService) UpdateShare(ctx context.Context, userID, id uint64, meta RequestMeta, in UpdateShareInput) (*ShareDTO, error) {
	share, err := s.store.Shares.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrShareNotFound
		}
		return nil, err
	}
	if share.Status != model.ShareStatusActive {
		return nil, errs.ErrShareNotFound
	}
	// 隐私防御：若分享指向的文件/文件夹已位于隐私空间子树内，立即按不存在处理
	if checker, err := s.files.privacyChecker(ctx, share.UserID); err == nil && checker != nil && checker.InSubtree(ctx, share.FileID) {
		return nil, errs.WithMessage(errs.ErrShareNotFound, "分享的文件已不可用")
	}
	fields := map[string]any{}
	if share.Kind == model.ShareKindDirect {
		if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
			return nil, validationError("直链分享不支持访问密码")
		}
		if in.MaxDownloads != nil && *in.MaxDownloads != 0 {
			return nil, validationError("直链分享不支持限制下载次数")
		}
		if in.Targets != nil {
			return nil, validationError("直链分享不支持设置共享目标")
		}
	}
	if in.Password != nil && share.Kind != model.ShareKindDirect {
		hash, err := s.hashSharePassword(*in.Password)
		if err != nil {
			return nil, err
		}
		fields["password_hash"] = hash
		share.PasswordHash = hash
	}
	if in.ExpireDays != nil {
		days := *in.ExpireDays
		if days == 0 {
			fields["expires_at"] = nil
			share.ExpiresAt = nil
		} else if days > 0 {
			if days > 3650 {
				return nil, validationError("有效期不能超过 3650 天")
			}
			t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
			fields["expires_at"] = t
			share.ExpiresAt = &t
		} else {
			return nil, validationError("有效期天数不能为负数")
		}
	}
	if in.MaxDownloads != nil {
		if *in.MaxDownloads < 0 {
			return nil, validationError("最大下载次数不能为负数")
		}
		fields["max_downloads"] = *in.MaxDownloads
		share.MaxDownloads = *in.MaxDownloads
	}
	if in.AllowPreview != nil {
		fields["allow_preview"] = *in.AllowPreview
		share.AllowPreview = *in.AllowPreview
	}
	if in.AllowDownload != nil {
		fields["allow_download"] = *in.AllowDownload
		share.AllowDownload = *in.AllowDownload
	}
	var targets []model.ShareTarget
	if in.Targets != nil {
		if share.Kind != model.ShareKindInternal {
			return nil, validationError("公开分享不支持设置共享目标")
		}
		targets, err = s.validateTargets(ctx, userID, *in.Targets)
		if err != nil {
			return nil, err
		}
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if len(fields) > 0 {
			if err := tx.Shares.UpdateFields(ctx, id, fields); err != nil {
				return err
			}
		}
		if in.Targets != nil {
			if err := tx.Shares.ReplaceTargets(ctx, id, targets); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "share.update", "share", id, map[string]any{"fields": mapKeys(fields), "targets_updated": in.Targets != nil})
	updated, err := s.store.Shares.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	targetsMap, err := s.store.Shares.ListTargetsByShareIDs(ctx, []uint64{id})
	if err != nil {
		return nil, err
	}
	dto, err := s.buildShareDTO(ctx, updated, targetsMap[id], "")
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// RevokeShare 取消分享（DELETE /shares/:id）：状态置为 revoked，立即失效并保留访问日志。
func (s *ShareService) RevokeShare(ctx context.Context, userID, id uint64, meta RequestMeta) error {
	share, err := s.store.Shares.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrShareNotFound
		}
		return err
	}
	if share.Status == model.ShareStatusRevoked {
		return nil
	}
	if err := s.store.Shares.UpdateFields(ctx, id, map[string]any{"status": model.ShareStatusRevoked}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "share.revoke", "share", id, map[string]any{"file_id": share.FileID})
	return nil
}

// ListLogs 分页查询某分享的访问日志（仅创建者）。
func (s *ShareService) ListLogs(ctx context.Context, userID, shareID uint64, page, pageSize int) (*PageResult[ShareLogDTO], error) {
	if _, err := s.store.Shares.FindByIDForUser(ctx, userID, shareID); err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrShareNotFound
		}
		return nil, err
	}
	page, pageSize = normalizePage(page, pageSize)
	logs, total, err := s.store.Shares.ListLogs(ctx, shareID, page, pageSize)
	if err != nil {
		return nil, err
	}
	items := make([]ShareLogDTO, 0, len(logs))
	for i := range logs {
		l := &logs[i]
		items = append(items, ShareLogDTO{ID: l.ID, ShareID: l.ShareID, IP: l.IP, IPLocation: ipLocationOrLookup(l.IPLocation, l.IP), UA: l.UA, Action: l.Action, CreatedAt: l.CreatedAt})
	}
	return &PageResult[ShareLogDTO]{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// ListReceived 列出共享给当前用户（直接指定用户或通过角色）的内部分享。
func (s *ShareService) ListReceived(ctx context.Context, userID uint64) ([]ShareDTO, error) {
	roles, err := s.store.Users.GetRolesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	roleIDs := make([]uint64, 0, len(roles))
	for i := range roles {
		roleIDs = append(roleIDs, roles[i].ID)
	}
	rows, err := s.store.Shares.ListReceivedRows(ctx, userID, roleIDs)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ShareDTO{}, nil
	}
	permByShare := make(map[uint64]string, len(rows))
	ids := make([]uint64, 0, len(rows))
	seen := map[uint64]struct{}{}
	for _, row := range rows {
		if cur, ok := permByShare[row.ShareID]; !ok {
			permByShare[row.ShareID] = row.Permission
		} else if row.Permission == model.SharePermissionEdit && cur != model.SharePermissionEdit {
			permByShare[row.ShareID] = row.Permission
		}
		if _, ok := seen[row.ShareID]; !ok {
			seen[row.ShareID] = struct{}{}
			ids = append(ids, row.ShareID)
		}
	}
	shares, err := s.store.Shares.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	targetsMap, err := s.store.Shares.ListTargetsByShareIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]ShareDTO, 0, len(shares))
	for i := range shares {
		sh := &shares[i]
		if sh.Status != model.ShareStatusActive {
			continue
		}
		if sh.ExpiresAt != nil && now.After(*sh.ExpiresAt) {
			continue
		}
		if _, err := s.store.Files.FindByIDForUser(ctx, sh.UserID, sh.FileID); err != nil {
			continue
		}
		dto, err := s.buildShareDTO(ctx, sh, targetsMap[sh.ID], permByShare[sh.ID])
		if err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	return out, nil
}

func (s *ShareService) buildShareDTO(ctx context.Context, sh *model.Share, targets []model.ShareTarget, permission string) (ShareDTO, error) {
	dto := ShareDTO{
		ID:            sh.ID,
		Token:         sh.Token,
		Kind:          sh.Kind,
		Status:        sh.Status,
		FileID:        sh.FileID,
		OwnerID:       sh.UserID,
		HasPassword:   sh.PasswordHash != nil && *sh.PasswordHash != "",
		ExpiresAt:     sh.ExpiresAt,
		Expired:       sh.ExpiresAt != nil && time.Now().After(*sh.ExpiresAt),
		MaxDownloads:  sh.MaxDownloads,
		DownloadCount: sh.DownloadCount,
		ViewCount:     sh.ViewCount,
		AllowPreview:  sh.AllowPreview,
		AllowDownload: sh.AllowDownload,
		Permission:    permission,
		Targets:       []ShareTargetDTO{},
		CreatedAt:     sh.CreatedAt,
		UpdatedAt:     sh.UpdatedAt,
	}
	if f, err := s.store.Files.FindByIDUnscoped(ctx, sh.FileID); err == nil {
		dto.FileName = f.Name
		dto.FileKind = f.Kind
		dto.FileSize = f.Size
	}
	if u, err := s.store.Users.FindByID(ctx, sh.UserID); err == nil {
		dto.OwnerName = displayUserName(u)
		dto.OwnerID = u.ID
	}
	for _, t := range targets {
		td := ShareTargetDTO{TargetType: t.TargetType, TargetID: t.TargetID, Permission: t.Permission}
		if t.TargetType == model.ShareTargetUser {
			if u, err := s.store.Users.FindByID(ctx, t.TargetID); err == nil {
				td.Name = u.Username
				td.DisplayName = displayUserName(u)
			}
		} else {
			if r, err := s.store.Roles.FindByID(ctx, t.TargetID); err == nil {
				td.Name = r.Name
				td.DisplayName = r.DisplayName
			}
		}
		dto.Targets = append(dto.Targets, td)
	}
	return dto, nil
}

func displayUserName(u *model.User) string {
	if strings.TrimSpace(u.Nickname) != "" {
		return u.Nickname
	}
	return u.Username
}

// ---------- 公开分享（/public/shares/:token） ----------

func (s *ShareService) logAccess(ctx context.Context, shareID uint64, meta RequestMeta, action string) {
	entry := &model.ShareAccessLog{
		ShareID:    shareID,
		IP:         truncateRunes(meta.IP, 64),
		IPLocation: truncate(lookupIPLocation(meta.IP), 128),
		UA:         truncateRunes(meta.UserAgent, 255),
		Action:     action,
		CreatedAt:  time.Now(),
	}
	if err := s.store.Shares.AddLog(ctx, entry); err != nil && s.logger != nil {
		s.logger.Warn("写入分享访问日志失败", "share_id", shareID, "action", action, "error", err)
	}
}

// loadPublicShare 按 token 加载公开分享并校验状态 / 有效期 / 源文件可用性。
func (s *ShareService) loadPublicShare(ctx context.Context, token string) (*model.Share, *model.File, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil, errs.ErrShareNotFound
	}
	share, err := s.store.Shares.FindByToken(ctx, token)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, nil, errs.ErrShareNotFound
		}
		return nil, nil, err
	}
	if share.Kind != model.ShareKindPublic {
		return nil, nil, errs.ErrShareNotFound
	}
	root, err := s.checkShareUsable(ctx, share)
	if err != nil {
		return nil, nil, err
	}
	return share, root, nil
}

func (s *ShareService) checkShareUsable(ctx context.Context, share *model.Share) (*model.File, error) {
	if share.Status != model.ShareStatusActive {
		return nil, errs.ErrShareNotFound
	}
	if share.ExpiresAt != nil && time.Now().After(*share.ExpiresAt) {
		return nil, errs.ErrShareExpired
	}
	root, err := s.store.Files.FindByIDForUser(ctx, share.UserID, share.FileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.WithMessage(errs.ErrShareNotFound, "分享的文件已不存在或已删除")
		}
		return nil, err
	}
	if checker, err := s.files.privacyChecker(ctx, share.UserID); err == nil && checker != nil && checker.InSubtree(ctx, root.ID) {
		return nil, errs.WithMessage(errs.ErrShareNotFound, "分享的文件已不可用")
	}
	return root, nil
}

func (s *ShareService) publicMeta(ctx context.Context, share *model.Share, root *model.File) PublicShareMeta {
	ownerName := ""
	if u, err := s.store.Users.FindByID(ctx, share.UserID); err == nil {
		ownerName = displayUserName(u)
	}
	return PublicShareMeta{
		Token:         share.Token,
		Kind:          share.Kind,
		FileName:      root.Name,
		FileKind:      root.Kind,
		FileSize:      root.Size,
		OwnerName:     ownerName,
		NeedPassword:  share.PasswordHash != nil && *share.PasswordHash != "",
		AllowPreview:  share.AllowPreview,
		AllowDownload: share.AllowDownload,
		MaxDownloads:  share.MaxDownloads,
		DownloadCount: share.DownloadCount,
		ViewCount:     share.ViewCount,
		ExpiresAt:     share.ExpiresAt,
		CreatedAt:     share.CreatedAt,
	}
}

// GetPublicMeta 返回公开分享元信息（免登录，记录一次访问量）。
func (s *ShareService) GetPublicMeta(ctx context.Context, token string, meta RequestMeta) (*PublicShareMeta, error) {
	share, root, err := s.loadPublicShare(ctx, token)
	if err != nil {
		return nil, err
	}
	if err := s.store.Shares.IncrementView(ctx, share.ID); err == nil {
		share.ViewCount++
	}
	s.logAccess(ctx, share.ID, meta, model.ShareActionView)
	m := s.publicMeta(ctx, share, root)
	return &m, nil
}

func (s *ShareService) checkShareAccess(share *model.Share, shareToken string) error {
	if share.PasswordHash == nil || *share.PasswordHash == "" {
		return nil
	}
	token := strings.TrimSpace(shareToken)
	if token == "" {
		return errs.WithMessage(errs.ErrShareWrongPass, "该分享需要访问密码")
	}
	if s.signer == nil {
		return errs.Wrap(errs.CodeShareWrongPass, http.StatusForbidden, "该分享需要访问密码", fmt.Errorf("resource signer not configured"))
	}
	shareID, fp, ok := s.signer.VerifyShareToken(token)
	if !ok || shareID != share.ID || !auth.ShareTokenMatches(fp, *share.PasswordHash) {
		return errs.WithMessage(errs.ErrShareWrongPass, "访问凭证无效或已过期，请重新输入密码")
	}
	return nil
}

// UnlockPublicShare 校验分享访问密码并签发短时效 share_token（X-Share-Token）。
func (s *ShareService) UnlockPublicShare(ctx context.Context, token, password string, meta RequestMeta) (*ShareUnlockResult, error) {
	share, _, err := s.loadPublicShare(ctx, token)
	if err != nil {
		return nil, err
	}
	passwordHash := ""
	if share.PasswordHash != nil {
		passwordHash = *share.PasswordHash
	}
	if passwordHash != "" {
		if strings.TrimSpace(password) == "" {
			return nil, errs.WithMessage(errs.ErrShareWrongPass, "请输入分享密码")
		}
		ok, verifyErr := s.hasher.Verify(password, passwordHash)
		if verifyErr != nil || !ok {
			return nil, errs.ErrShareWrongPass
		}
	}
	if s.signer == nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "分享签名器未初始化", fmt.Errorf("resource signer not configured"))
	}
	shareToken := s.signer.SignShareToken(share.ID, passwordHash, shareUnlockTTL)
	s.logAccess(ctx, share.ID, meta, model.ShareActionUnlock)
	return &ShareUnlockResult{ShareToken: shareToken, TokenType: "X-Share-Token", ExpiresIn: int64(shareUnlockTTL.Seconds())}, nil
}

func (s *ShareService) requirePublicAccess(ctx context.Context, token, shareToken string) (*model.Share, *model.File, error) {
	share, root, err := s.loadPublicShare(ctx, token)
	if err != nil {
		return nil, nil, err
	}
	if err := s.checkShareAccess(share, shareToken); err != nil {
		return nil, nil, err
	}
	return share, root, nil
}

// resolveNodeInShare 校验 nodeID 属于分享范围（分享根节点或其子孙），返回节点。
func (s *ShareService) resolveNodeInShare(ctx context.Context, store *repository.Store, share *model.Share, root *model.File, nodeID uint64) (*model.File, error) {
	if nodeID == 0 || nodeID == root.ID {
		return root, nil
	}
	if root.Kind != model.FileKindDir {
		return nil, errs.ErrFileNotFound
	}
	cur := nodeID
	for depth := 0; cur != 0 && depth < maxFolderDepthGuard; depth++ {
		if cur == root.ID {
			return store.Files.FindByIDForUser(ctx, share.UserID, nodeID)
		}
		node, err := store.Files.FindByIDForUser(ctx, share.UserID, cur)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrFileNotFound
			}
			return nil, err
		}
		cur = node.ParentID
	}
	return nil, errs.ErrFileNotFound
}

func (s *ShareService) browseShared(ctx context.Context, store *repository.Store, share *model.Share, root *model.File, parentID uint64, page, pageSize int) (*ShareBrowseResult, error) {
	page, pageSize = normalizePage(page, pageSize)
	meta := s.publicMetaForStore(ctx, store, share, root)
	if root.Kind != model.FileKindDir {
		items := []FileItem{{FileDTO: toFileDTO(root)}}
		return &ShareBrowseResult{
			Share: meta, ParentID: 0, Breadcrumbs: []BreadcrumbDTO{}, Items: items,
			Total: 1, Page: 1, PageSize: pageSize, TotalPages: 1,
		}, nil
	}
	if parentID == 0 || parentID == root.ID {
		parentID = root.ID
	} else {
		if _, err := s.resolveNodeInShare(ctx, store, share, root, parentID); err != nil {
			return nil, err
		}
	}
	parent, err := store.Files.FindByIDForUser(ctx, share.UserID, parentID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if parent.Kind != model.FileKindDir {
		return nil, errInvalidParent
	}
	list, total, err := store.Files.ListChildren(ctx, repository.FileListQuery{
		UserID: share.UserID, ParentID: parentID, Sort: "name", Order: "asc", Page: page, PageSize: pageSize,
	})
	if err != nil {
		return nil, err
	}
	items := toFileItems(list)
	// 面包屑：从分享根到当前目录
	chain := []BreadcrumbDTO{}
	cur := parent
	for depth := 0; cur != nil && depth < maxFolderDepthGuard; depth++ {
		chain = append(chain, BreadcrumbDTO{ID: cur.ID, Name: cur.Name})
		if cur.ID == root.ID || cur.ParentID == 0 {
			break
		}
		next, err := store.Files.FindByIDForUser(ctx, share.UserID, cur.ParentID)
		if err != nil {
			break
		}
		cur = next
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	totalPages := int((total + int64(pageSize) - 1) / int64(pageSize))
	if totalPages < 1 {
		totalPages = 1
	}
	return &ShareBrowseResult{
		Share: meta, ParentID: parentID, Breadcrumbs: chain, Items: items,
		Total: total, Page: page, PageSize: pageSize, TotalPages: totalPages,
	}, nil
}

func (s *ShareService) publicMetaForStore(ctx context.Context, store *repository.Store, share *model.Share, root *model.File) PublicShareMeta {
	ownerName := ""
	if u, err := store.Users.FindByID(ctx, share.UserID); err == nil {
		ownerName = displayUserName(u)
	}
	return PublicShareMeta{
		Token: share.Token, Kind: share.Kind, FileName: root.Name, FileKind: root.Kind, FileSize: root.Size,
		OwnerName: ownerName, NeedPassword: share.PasswordHash != nil && *share.PasswordHash != "",
		AllowPreview: share.AllowPreview, AllowDownload: share.AllowDownload,
		MaxDownloads: share.MaxDownloads, DownloadCount: share.DownloadCount, ViewCount: share.ViewCount,
		ExpiresAt: share.ExpiresAt, CreatedAt: share.CreatedAt,
	}
}

// BrowsePublic 浏览公开分享的文件 / 文件夹。
func (s *ShareService) BrowsePublic(ctx context.Context, token, shareToken string, parentID uint64, page, pageSize int) (*ShareBrowseResult, error) {
	share, root, err := s.requirePublicAccess(ctx, token, shareToken)
	if err != nil {
		return nil, err
	}
	return s.browseShared(ctx, s.store, share, root, parentID, page, pageSize)
}

// prepareNodeDownload 校验节点、权限与下载次数，返回文件与驱动信息。
func (s *ShareService) prepareNodeDownload(ctx context.Context, share *model.Share, root *model.File, fileID uint64, purpose string, meta RequestMeta) (*DownloadInfo, error) {
	if purpose == "preview" {
		if !share.AllowPreview {
			return nil, errs.WithMessage(errs.ErrShareNoDownload, "该分享不允许在线预览")
		}
	} else {
		if !share.AllowDownload {
			return nil, errs.ErrShareNoDownload
		}
	}
	node, err := s.resolveNodeInShare(ctx, s.store, share, root, fileID)
	if err != nil {
		return nil, err
	}
	if node.Kind != model.FileKindFile || node.ObjectKey == "" {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持直接下载")
	}
	if purpose == "download" {
		ok, incErr := s.store.Shares.TryIncrementDownload(ctx, share.ID)
		if incErr != nil {
			return nil, incErr
		}
		if !ok {
			return nil, errs.ErrShareLimitReached
		}
		s.logAccess(ctx, share.ID, meta, model.ShareActionDownload)
	}
	driver, policy, err := s.files.driverForPolicy(ctx, s.store, node.PolicyID)
	if err != nil {
		return nil, err
	}
	return &DownloadInfo{File: node, Driver: driver, Policy: policy}, nil
}

// PreparePublicDownload 返回公开分享的下载 / 预览文件信息（下载时占用下载次数并记日志）。
func (s *ShareService) PreparePublicDownload(ctx context.Context, token, shareToken string, fileID uint64, purpose string, meta RequestMeta) (*DownloadInfo, error) {
	share, root, err := s.requirePublicAccess(ctx, token, shareToken)
	if err != nil {
		return nil, err
	}
	return s.prepareNodeDownload(ctx, share, root, fileID, purpose, meta)
}

// PreparePublicDirect 校验直链分享（kind=direct）并返回文件与驱动信息。
// 直链分享需管理后台开启 share.direct_enabled，且仅支持单个文件；每次成功响应记 direct 日志并累加下载计数。
func (s *ShareService) PreparePublicDirect(ctx context.Context, token string, meta RequestMeta) (*DownloadInfo, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errs.ErrShareNotFound
	}
	// 管理员关闭直链分享开关后，已创建的直链立即不可访问（重新开启后恢复，分享记录保留）。
	if s.settings == nil || !s.settings.ShareDirectEnabled(ctx) {
		return nil, errs.ErrShareDirectOff
	}
	share, err := s.store.Shares.FindByToken(ctx, token)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrShareNotFound
		}
		return nil, err
	}
	if share.Kind != model.ShareKindDirect {
		return nil, errs.ErrShareNotFound
	}
	root, err := s.checkShareUsable(ctx, share)
	if err != nil {
		return nil, err
	}
	if root.Kind != model.FileKindFile || root.ObjectKey == "" {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "直链分享仅支持单个文件")
	}
	ok, incErr := s.store.Shares.TryIncrementDownload(ctx, share.ID)
	if incErr != nil {
		return nil, incErr
	}
	if !ok {
		return nil, errs.ErrShareLimitReached
	}
	s.logAccess(ctx, share.ID, meta, model.ShareActionDirect)
	driver, policy, err := s.files.driverForPolicy(ctx, s.store, root.PolicyID)
	if err != nil {
		return nil, err
	}
	return &DownloadInfo{File: root, Driver: driver, Policy: policy}, nil
}

// PublicContent 读取公开分享中文本 / 代码 / Markdown 文件内容（供落地页预览）。
func (s *ShareService) PublicContent(ctx context.Context, token, shareToken string, fileID uint64) (*ContentResult, error) {
	share, root, err := s.requirePublicAccess(ctx, token, shareToken)
	if err != nil {
		return nil, err
	}
	if !share.AllowPreview {
		return nil, errs.WithMessage(errs.ErrShareNoDownload, "该分享不允许在线预览")
	}
	node, err := s.resolveNodeInShare(ctx, s.store, share, root, fileID)
	if err != nil {
		return nil, err
	}
	kind := PreviewKindFor(node.Name, node.MimeType)
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持文本预览，请下载后查看")
	}
	return s.files.GetContent(ctx, share.UserID, node.ID)
}

// PreparePublicZip 校验并生成公开分享的打包计划（默认打包分享根节点；占用下载次数并记日志）。
func (s *ShareService) PreparePublicZip(ctx context.Context, token, shareToken string, ids []uint64, meta RequestMeta) (*ZipPlan, error) {
	share, root, err := s.requirePublicAccess(ctx, token, shareToken)
	if err != nil {
		return nil, err
	}
	if !share.AllowDownload {
		return nil, errs.ErrShareNoDownload
	}
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		ids = []uint64{root.ID}
	}
	for _, id := range ids {
		if _, err := s.resolveNodeInShare(ctx, s.store, share, root, id); err != nil {
			return nil, err
		}
	}
	ok, err := s.store.Shares.TryIncrementDownload(ctx, share.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errs.ErrShareLimitReached
	}
	plan, err := s.files.PrepareZip(ctx, share.UserID, ids)
	if err != nil {
		return nil, err
	}
	s.logAccess(ctx, share.ID, meta, model.ShareActionDownload)
	return plan, nil
}

// ---------- 内部分享访问（需登录） ----------

func (s *ShareService) internalAccess(ctx context.Context, userID, shareID uint64) (*model.Share, *model.File, string, error) {
	share, err := s.store.Shares.FindByID(ctx, shareID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, nil, "", errs.ErrShareNotFound
		}
		return nil, nil, "", err
	}
	if share.Kind != model.ShareKindInternal {
		return nil, nil, "", errs.ErrShareNotFound
	}
	perm := ""
	if share.UserID == userID {
		perm = model.SharePermissionEdit
	} else {
		roles, err := s.store.Users.GetRolesForUser(ctx, userID)
		if err != nil {
			return nil, nil, "", err
		}
		roleIDs := make([]uint64, 0, len(roles))
		for i := range roles {
			roleIDs = append(roleIDs, roles[i].ID)
		}
		p, ok, err := s.store.Shares.HasTarget(ctx, share.ID, userID, roleIDs)
		if err != nil {
			return nil, nil, "", err
		}
		if !ok {
			return nil, nil, "", errs.WithMessage(errs.ErrShareNotFound, "分享不存在或未共享给你")
		}
		perm = p
	}
	root, err := s.checkShareUsable(ctx, share)
	if err != nil {
		return nil, nil, "", err
	}
	return share, root, perm, nil
}

// BrowseInternal 浏览共享给当前用户的内部分享（需要目标 ACL）。
func (s *ShareService) BrowseInternal(ctx context.Context, userID, shareID, parentID uint64, page, pageSize int) (*ShareBrowseResult, error) {
	share, root, _, err := s.internalAccess(ctx, userID, shareID)
	if err != nil {
		return nil, err
	}
	return s.browseShared(ctx, s.store, share, root, parentID, page, pageSize)
}

// PrepareInternalDownload 内部分享下载 / 预览（需要目标 ACL）。
func (s *ShareService) PrepareInternalDownload(ctx context.Context, userID, shareID, fileID uint64, purpose string, meta RequestMeta) (*DownloadInfo, error) {
	share, root, _, err := s.internalAccess(ctx, userID, shareID)
	if err != nil {
		return nil, err
	}
	return s.prepareNodeDownload(ctx, share, root, fileID, purpose, meta)
}

// InternalContent 内部分享文本预览。
func (s *ShareService) InternalContent(ctx context.Context, userID, shareID, fileID uint64) (*ContentResult, error) {
	share, root, _, err := s.internalAccess(ctx, userID, shareID)
	if err != nil {
		return nil, err
	}
	if !share.AllowPreview {
		return nil, errs.WithMessage(errs.ErrShareNoDownload, "该分享不允许在线预览")
	}
	node, err := s.resolveNodeInShare(ctx, s.store, share, root, fileID)
	if err != nil {
		return nil, err
	}
	kind := PreviewKindFor(node.Name, node.MimeType)
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持文本预览，请下载后查看")
	}
	return s.files.GetContent(ctx, share.UserID, node.ID)
}

// PrepareInternalZip 内部分享批量打包计划。
func (s *ShareService) PrepareInternalZip(ctx context.Context, userID, shareID uint64, ids []uint64, meta RequestMeta) (*ZipPlan, error) {
	share, root, _, err := s.internalAccess(ctx, userID, shareID)
	if err != nil {
		return nil, err
	}
	if !share.AllowDownload {
		return nil, errs.ErrShareNoDownload
	}
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		ids = []uint64{root.ID}
	}
	for _, id := range ids {
		if _, err := s.resolveNodeInShare(ctx, s.store, share, root, id); err != nil {
			return nil, err
		}
	}
	ok, err := s.store.Shares.TryIncrementDownload(ctx, share.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errs.ErrShareLimitReached
	}
	plan, err := s.files.PrepareZip(ctx, share.UserID, ids)
	if err != nil {
		return nil, err
	}
	s.logAccess(ctx, share.ID, meta, model.ShareActionDownload)
	return plan, nil
}

// StreamPublicZip / StreamInternalZip 复用 FileService.StreamZip（io.Writer 由 handler 传入）。
func (s *ShareService) StreamZip(ctx context.Context, w io.Writer, plan *ZipPlan) error {
	return s.files.StreamZip(ctx, w, plan)
}
