package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// 隐私空间（docs/07 §5）：仅访问门禁，不对文件内容做任何加密。
// 未解锁时门禁子树对所有者也不可见（列表 / 搜索 / 最近 / 收藏 / 回收站），
// 所有读写操作要求请求头 X-Privacy-Token 携带有效解锁令牌（无服务端会话）。

type privacyCtxKey struct{}

// WithPrivacyToken 将解锁令牌写入请求上下文（由 HTTP 中间件调用）。
func WithPrivacyToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, privacyCtxKey{}, strings.TrimSpace(token))
}

// PrivacyTokenFromContext 读取请求上下文中的解锁令牌。
func PrivacyTokenFromContext(ctx context.Context) string {
	v, _ := ctx.Value(privacyCtxKey{}).(string)
	return v
}

// PrivacyFolderDTO 是隐私空间门禁列表项。
type PrivacyFolderDTO struct {
	FileID          uint64     `json:"file_id"`
	Name            string     `json:"name"`
	Path            string     `json:"path"`
	AutoLockMinutes int        `json:"auto_lock_minutes"`
	Locked          bool       `json:"locked"`
	Unlocked        bool       `json:"unlocked"`
	FailedAttempts  int        `json:"failed_attempts"`
	LockedUntil     *time.Time `json:"locked_until"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// PrivacyStatusDTO 是单个文件夹的隐私状态。
type PrivacyStatusDTO struct {
	FileID          uint64     `json:"file_id"`
	IsPrivacy       bool       `json:"is_privacy"`
	Locked          bool       `json:"locked"`
	Unlocked        bool       `json:"unlocked"`
	AutoLockMinutes int        `json:"auto_lock_minutes"`
	ExpiresAt       *time.Time `json:"expires_at"`
	LockedUntil     *time.Time `json:"locked_until"`
	FailedAttempts  int        `json:"failed_attempts"`
}

// PrivacyUnlockResult 是解锁 / 改密返回的令牌信息。
type PrivacyUnlockResult struct {
	UnlockToken     string    `json:"unlock_token"`
	TokenType       string    `json:"token_type"`
	ExpiresAt       time.Time `json:"expires_at"`
	MaxExpiresAt    time.Time `json:"max_expires_at"`
	FolderID        uint64    `json:"folder_id"`
	FileID          uint64    `json:"file_id"`
	AutoLockMinutes int       `json:"auto_lock_minutes"`
}

// PrivacyService 隐私空间门禁服务。
type PrivacyService struct {
	store  *repository.Store
	cfg    *config.Config
	hasher *auth.PasswordHasher
	signer *auth.ResourceSigner
	logger *slog.Logger
	now    func() time.Time
}

// SetResourceSigner 注入解锁令牌签名器。
func (s *PrivacyService) SetResourceSigner(signer *auth.ResourceSigner) {
	s.signer = signer
}

// NewPrivacyService 创建隐私空间服务。
func NewPrivacyService(cfg *config.Config, store *repository.Store, logger *slog.Logger) *PrivacyService {
	if logger == nil {
		logger = slog.Default()
	}
	return &PrivacyService{
		store: store, cfg: cfg, hasher: auth.NewPasswordHasher(cfg.Auth.Argon2), logger: logger, now: time.Now,
	}
}

func (s *PrivacyService) ttl() time.Duration {
	if s.cfg != nil && s.cfg.Privacy.UnlockTTL > 0 {
		return s.cfg.Privacy.UnlockTTL
	}
	return 15 * time.Minute
}

func (s *PrivacyService) maxTTL() time.Duration {
	if s.cfg != nil && s.cfg.Privacy.UnlockMaxTTL > 0 {
		return s.cfg.Privacy.UnlockMaxTTL
	}
	return 2 * time.Hour
}

func (s *PrivacyService) maxAttempts() int {
	if s.cfg != nil && s.cfg.Privacy.MaxFailedAttempts > 0 {
		return s.cfg.Privacy.MaxFailedAttempts
	}
	return 5
}

func validatePrivacyPassword(password string) error {
	if utf8.RuneCountInString(password) < 4 {
		return validationError("隐私密码至少 4 个字符")
	}
	if utf8.RuneCountInString(password) > 64 {
		return validationError("隐私密码不能超过 64 个字符")
	}
	return nil
}

func validateAutoLock(minutes int) (int, error) {
	if minutes == 0 {
		return 15, nil
	}
	if minutes < 1 || minutes > 240 {
		return 0, validationError("自动上锁时间需在 1–240 分钟之间")
	}
	return minutes, nil
}

// PrivacyChecker 是一次请求内的隐私状态检查器（预加载用户门禁，缓存祖先链）。
type PrivacyChecker struct {
	svc   *PrivacyService
	user  uint64
	token string
	recs  map[uint64]*model.PrivacyFolder
	state map[uint64]privacyState
}

type privacyState struct {
	InSubtree bool
	IsRoot    bool
	RootID    uint64
	Unlocked  bool
}

// Checker 构建当前请求上下文的隐私检查器。
func (s *PrivacyService) Checker(ctx context.Context, userID uint64) (*PrivacyChecker, error) {
	recs, err := s.store.Privacy.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	m := make(map[uint64]*model.PrivacyFolder, len(recs))
	for i := range recs {
		m[recs[i].FileID] = &recs[i]
	}
	return &PrivacyChecker{svc: s, user: userID, token: PrivacyTokenFromContext(ctx), recs: m, state: map[uint64]privacyState{}}, nil
}

func (c *PrivacyChecker) unlocked(rec *model.PrivacyFolder) bool {
	if c.token == "" || c.svc.signer == nil {
		return false
	}
	claims, ok := c.svc.signer.VerifyPrivacyToken(c.token)
	if !ok {
		return false
	}
	return claims.UserID == rec.UserID && claims.FolderID == rec.FileID && claims.Version == rec.TokenVersion
}

func (c *PrivacyChecker) stateFor(ctx context.Context, nodeID uint64) (privacyState, error) {
	if st, ok := c.state[nodeID]; ok {
		return st, nil
	}
	cur := nodeID
	for depth := 0; cur != 0 && depth < 128; depth++ {
		if rec, ok := c.recs[cur]; ok {
			st := privacyState{InSubtree: true, IsRoot: cur == nodeID, RootID: cur, Unlocked: c.unlocked(rec)}
			c.state[nodeID] = st
			return st, nil
		}
		node, err := c.svc.store.Files.FindByIDUnscoped(ctx, cur)
		if err != nil {
			if repository.IsNotFound(err) {
				break
			}
			return privacyState{}, err
		}
		if node.UserID != c.user {
			break
		}
		cur = node.ParentID
	}
	st := privacyState{}
	c.state[nodeID] = st
	return st, nil
}

// StateFor 返回节点的隐私状态（供文件 DTO 标注）。
func (c *PrivacyChecker) StateFor(ctx context.Context, nodeID uint64) (inSubtree, isRoot, unlocked bool) {
	st, err := c.stateFor(ctx, nodeID)
	if err != nil {
		return false, false, false
	}
	return st.InSubtree, st.IsRoot, st.Unlocked
}

// TokenError 将锁定的隐私子树转换为业务错误（无令牌 70001；令牌过期 / 失效 70004）。
func (c *PrivacyChecker) tokenError(recID uint64) error {
	if c.token == "" || c.svc.signer == nil {
		return errs.ErrPrivacyLocked
	}
	claims, sigOK, expired := c.svc.signer.DecodePrivacyToken(c.token)
	if sigOK && claims.UserID == c.user && claims.FolderID == recID {
		if expired {
			return errs.ErrPrivacyTokenExpired
		}
		if rec, ok := c.recs[recID]; ok && claims.Version != rec.TokenVersion {
			return errs.ErrPrivacyTokenExpired
		}
	}
	return errs.ErrPrivacyLocked
}

// EnsureNode 校验节点可访问（节点自身或任一祖先为未解锁隐私空间时返回 70001 / 70004）。
func (c *PrivacyChecker) EnsureNode(ctx context.Context, nodeID uint64) error {
	st, err := c.stateFor(ctx, nodeID)
	if err != nil {
		return err
	}
	if st.InSubtree && !st.Unlocked {
		return c.tokenError(st.RootID)
	}
	return nil
}

// EnsureParent 校验父目录可写（parentID=0 根目录始终允许）。
func (c *PrivacyChecker) EnsureParent(ctx context.Context, parentID uint64) error {
	if parentID == 0 {
		return nil
	}
	return c.EnsureNode(ctx, parentID)
}

// FilterChildren 过滤目录列表：未解锁时保留隐私根节点本身（仅标注锁定）并隐藏其内部后代。
// 返回可见节点与需要标注 locked 的根节点集合。
func (c *PrivacyChecker) FilterChildren(ctx context.Context, nodes []model.File, keyword string) ([]model.File, map[uint64]bool) {
	out := make([]model.File, 0, len(nodes))
	lockedRoots := map[uint64]bool{}
	for i := range nodes {
		st, err := c.stateFor(ctx, nodes[i].ID)
		if err != nil {
			continue
		}
		if !st.InSubtree {
			out = append(out, nodes[i])
			continue
		}
		if st.IsRoot {
			if !st.Unlocked {
				lockedRoots[nodes[i].ID] = true
				// 关键词搜索时隐藏锁定根自身，避免泄露名称
				if strings.TrimSpace(keyword) != "" {
					continue
				}
			}
			out = append(out, nodes[i])
			continue
		}
		if st.Unlocked {
			out = append(out, nodes[i])
		}
	}
	return out, lockedRoots
}

// FilterGlobal 过滤全局视图（最近 / 收藏 / 搜索 / 标签 / 回收站）：
// 未解锁时隐藏隐私根及子树全部节点。
func (c *PrivacyChecker) FilterGlobal(ctx context.Context, nodes []model.File) []model.File {
	out := make([]model.File, 0, len(nodes))
	for i := range nodes {
		st, err := c.stateFor(ctx, nodes[i].ID)
		if err != nil {
			continue
		}
		if st.InSubtree && !st.Unlocked {
			continue
		}
		out = append(out, nodes[i])
	}
	return out
}

// InSubtree 判断节点是否位于任意隐私空间子树内（含根自身）。
func (c *PrivacyChecker) InSubtree(ctx context.Context, nodeID uint64) bool {
	st, err := c.stateFor(ctx, nodeID)
	return err == nil && st.InSubtree
}

// EnsureSubtreeUnlocked 校验文件夹自身及内部所有隐私子空间均处于解锁状态
// （移动 / 复制 / 删除 / 打包一个包含锁定隐私子空间的普通目录时拒绝，避免绕过门禁）。
func (c *PrivacyChecker) EnsureSubtreeUnlocked(ctx context.Context, folderID uint64) error {
	if err := c.EnsureNode(ctx, folderID); err != nil {
		return err
	}
	for fid, rec := range c.recs {
		if fid == folderID {
			continue
		}
		cur := fid
		for depth := 0; cur != 0 && depth < 128; depth++ {
			if cur == folderID {
				if !c.unlocked(rec) {
					return c.tokenError(fid)
				}
				break
			}
			node, err := c.svc.store.Files.FindByIDUnscoped(ctx, cur)
			if err != nil || node.UserID != c.user {
				break
			}
			cur = node.ParentID
		}
	}
	return nil
}

// EnsureUnlockedFolder 校验指定隐私文件夹当前处于解锁状态（改密 / 解除需解锁）。
func (c *PrivacyChecker) EnsureUnlockedFolder(ctx context.Context, folderID uint64) error {
	rec, ok := c.recs[folderID]
	if !ok {
		return nil
	}
	if c.unlocked(rec) {
		return nil
	}
	return c.tokenError(folderID)
}

// MarkDTOs 根据隐私状态标注 FileDTO 的 is_privacy / privacy_locked 字段。
func (s *PrivacyService) ApplyDTOState(ctx context.Context, userID uint64, dtos []*FileDTO) error {
	checker, err := s.Checker(ctx, userID)
	if err != nil {
		return err
	}
	for _, d := range dtos {
		if d == nil {
			continue
		}
		inSub, isRoot, unlocked := checker.StateFor(ctx, d.ID)
		d.IsPrivacy = isRoot
		d.PrivacyLocked = isRoot && !unlocked
		_ = inSub
	}
	return nil
}

// ListFolders 返回用户的隐私空间列表（含解锁状态）。
func (s *PrivacyService) ListFolders(ctx context.Context, userID uint64) ([]PrivacyFolderDTO, error) {
	recs, err := s.store.Privacy.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	checker, err := s.Checker(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]PrivacyFolderDTO, 0, len(recs))
	for i := range recs {
		rec := &recs[i]
		f, err := s.store.Files.FindByIDUnscoped(ctx, rec.FileID)
		name := ""
		if err == nil && f.UserID == userID {
			name = f.Name
		}
		unlocked := checker.unlocked(rec)
		out = append(out, PrivacyFolderDTO{
			FileID: rec.FileID, Name: name, Path: s.folderPath(ctx, userID, rec.FileID),
			AutoLockMinutes: rec.AutoLockMinutes, Locked: !unlocked, Unlocked: unlocked,
			FailedAttempts: rec.FailedAttempts, LockedUntil: rec.LockedUntil,
			CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt,
		})
	}
	return out, nil
}

func (s *PrivacyService) folderPath(ctx context.Context, userID, fileID uint64) string {
	parts := []string{}
	cur := fileID
	for depth := 0; cur != 0 && depth < 128; depth++ {
		f, err := s.store.Files.FindByIDUnscoped(ctx, cur)
		if err != nil || f.UserID != userID {
			break
		}
		parts = append([]string{f.Name}, parts...)
		cur = f.ParentID
	}
	return "/" + strings.Join(parts, "/")
}

// SetPrivacy 将普通文件夹设为隐私空间（设置门禁密码）。
func (s *PrivacyService) SetPrivacy(ctx context.Context, userID uint64, meta RequestMeta, fileID uint64, password string, autoLockMinutes int) (*PrivacyFolderDTO, error) {
	if err := validatePrivacyPassword(password); err != nil {
		return nil, err
	}
	minutes, err := validateAutoLock(autoLockMinutes)
	if err != nil {
		return nil, err
	}
	f, err := s.store.Files.FindByIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if f.Kind != model.FileKindDir {
		return nil, validationError("仅文件夹可设为隐私空间")
	}
	if f.IsSystem {
		return nil, validationError("系统目录不可设为隐私空间")
	}
	if _, err := s.store.Privacy.FindByFileID(ctx, fileID); err == nil {
		return nil, validationError("该文件夹已是隐私空间")
	} else if !repository.IsNotFound(err) {
		return nil, err
	}
	recs, err := s.store.Privacy.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, rec := range recs {
		if rec.FileID == fileID {
			return nil, validationError("该文件夹已是隐私空间")
		}
		// 禁止嵌套：若该文件夹已位于其他隐私空间子树内则拒绝
		desc, err := s.store.Files.CollectDescendants(ctx, userID, []uint64{rec.FileID}, true)
		if err != nil {
			return nil, err
		}
		for i := range desc {
			if desc[i].ID == fileID {
				return nil, validationError("不允许在已有隐私空间内嵌套设置隐私空间")
			}
		}
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return nil, err
	}
	kdf, _ := json.Marshal(map[string]any{
		"time": s.cfg.Auth.Argon2.Time, "memory_mb": s.cfg.Auth.Argon2.MemoryMB, "threads": s.cfg.Auth.Argon2.Threads,
	})
	now := time.Now()
	rec := &model.PrivacyFolder{
		FileID: fileID, UserID: userID, PasswordVerifier: hash, KDFParams: string(kdf),
		AutoLockMinutes: minutes, TokenVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.Privacy.Create(ctx, rec); err != nil {
		return nil, err
	}
	// 设为隐私空间后，立即软撤销该子树下所有进行中的分享（公开与站内共享均禁止）
	ids := []uint64{fileID}
	if desc, err := s.store.Files.CollectDescendants(ctx, userID, []uint64{fileID}, true); err == nil {
		for i := range desc {
			ids = append(ids, desc[i].ID)
		}
	}
	_, _ = s.store.Shares.RevokeActiveByFileIDs(ctx, ids, now)
	writeAudit(ctx, s.store, s.logger, meta, userID, "privacy.set", "privacy_folder", fileID, map[string]any{"name": f.Name, "auto_lock_minutes": minutes})
	return &PrivacyFolderDTO{
		FileID: fileID, Name: f.Name, Path: s.folderPath(ctx, userID, fileID),
		AutoLockMinutes: minutes, Locked: true, CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Unlock 校验隐私密码并签发解锁令牌；连续失败触发冷却。
func (s *PrivacyService) Unlock(ctx context.Context, userID uint64, meta RequestMeta, fileID uint64, password string) (*PrivacyUnlockResult, error) {
	rec, err := s.store.Privacy.FindByFileIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrPrivacyLocked
		}
		return nil, err
	}
	now := s.now()
	if rec.LockedUntil != nil && now.Before(*rec.LockedUntil) {
		return nil, errs.ErrPrivacyCooldown
	}
	ok, verifyErr := s.hasher.Verify(password, rec.PasswordVerifier)
	if verifyErr != nil {
		ok = false
	}
	if !ok {
		attempts := rec.FailedAttempts + 1
		fields := map[string]any{"failed_attempts": attempts}
		if attempts >= s.maxAttempts() {
			// 首次冷却 1 分钟，每多满一轮翻倍，上限 1 小时
			round := attempts / s.maxAttempts()
			if round < 1 {
				round = 1
			}
			cooldown := time.Minute
			for i := 1; i < round && cooldown < time.Hour; i++ {
				cooldown *= 2
			}
			if cooldown > time.Hour {
				cooldown = time.Hour
			}
			until := now.Add(cooldown)
			fields["locked_until"] = until
		}
		_ = s.store.Privacy.UpdateFields(ctx, rec.ID, fields)
		writeAudit(ctx, s.store, s.logger, meta, userID, "privacy.unlock_failed", "privacy_folder", fileID, map[string]any{"attempts": attempts})
		if attempts >= s.maxAttempts() {
			return nil, errs.ErrPrivacyCooldown
		}
		return nil, errs.ErrPrivacyWrongPassword
	}
	if err := s.store.Privacy.UpdateFields(ctx, rec.ID, map[string]any{"failed_attempts": 0, "locked_until": nil}); err != nil {
		return nil, err
	}
	iat := now
	exp := iat.Add(s.ttl())
	maxExp := iat.Add(s.maxTTL())
	token := s.signer.SignPrivacyToken(userID, fileID, rec.TokenVersion, iat, s.ttl())
	writeAudit(ctx, s.store, s.logger, meta, userID, "privacy.unlock", "privacy_folder", fileID, nil)
	return &PrivacyUnlockResult{
		UnlockToken: token, TokenType: "X-Privacy-Token", ExpiresAt: exp, MaxExpiresAt: maxExp,
		FolderID: fileID, FileID: fileID, AutoLockMinutes: rec.AutoLockMinutes,
	}, nil
}

// RenewToken 滑动续期：令牌仍有效且未达最大会话时长时返回新令牌（调用方写入响应头）。
func (s *PrivacyService) RenewToken(ctx context.Context, token string) (string, bool) {
	if token == "" || s.signer == nil {
		return "", false
	}
	claims, sigOK, expired := s.signer.DecodePrivacyToken(token)
	if !sigOK || expired {
		return "", false
	}
	rec, err := s.store.Privacy.FindByFileIDForUser(ctx, claims.UserID, claims.FolderID)
	if err != nil || rec.TokenVersion != claims.Version {
		return "", false
	}
	now := s.now()
	maxExp := time.Unix(claims.IssuedAt, 0).Add(s.maxTTL())
	if !now.Before(maxExp) {
		return "", false
	}
	ttl := s.ttl()
	if rem := maxExp.Sub(now); rem < ttl {
		ttl = rem
	}
	// 距过期仍充裕时不重复签发，避免每个请求都刷新响应头
	if time.Unix(claims.ExpiresAt, 0).Sub(now) > ttl*8/10 {
		return "", false
	}
	return s.signer.SignPrivacyToken(claims.UserID, claims.FolderID, claims.Version, now, ttl), true
}

// Lock 手动上锁：递增 token_version 使该隐私空间所有已签发令牌立即失效。
func (s *PrivacyService) Lock(ctx context.Context, userID uint64, meta RequestMeta, fileID uint64) error {
	rec, err := s.store.Privacy.FindByFileIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrFileNotFound
		}
		return err
	}
	if err := s.store.Privacy.UpdateFields(ctx, rec.ID, map[string]any{"token_version": rec.TokenVersion + 1, "failed_attempts": 0, "locked_until": nil}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "privacy.lock", "privacy_folder", fileID, nil)
	return nil
}

// ChangePassword 修改隐私密码（需当前已解锁）；成功后旧令牌全部失效并返回新令牌。
func (s *PrivacyService) ChangePassword(ctx context.Context, userID uint64, meta RequestMeta, fileID uint64, newPassword string) (*PrivacyUnlockResult, error) {
	if err := validatePrivacyPassword(newPassword); err != nil {
		return nil, err
	}
	rec, err := s.store.Privacy.FindByFileIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	checker, err := s.Checker(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := checker.EnsureUnlockedFolder(ctx, fileID); err != nil {
		return nil, err
	}
	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return nil, err
	}
	version := rec.TokenVersion + 1
	if err := s.store.Privacy.UpdateFields(ctx, rec.ID, map[string]any{
		"password_verifier": hash, "token_version": version, "failed_attempts": 0, "locked_until": nil,
	}); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "privacy.change_password", "privacy_folder", fileID, nil)
	now := s.now()
	token := s.signer.SignPrivacyToken(userID, fileID, version, now, s.ttl())
	return &PrivacyUnlockResult{
		UnlockToken: token, TokenType: "X-Privacy-Token", ExpiresAt: now.Add(s.ttl()), MaxExpiresAt: now.Add(s.maxTTL()),
		FolderID: fileID, FileID: fileID, AutoLockMinutes: rec.AutoLockMinutes,
	}, nil
}

// RemovePrivacy 解除隐私空间（需当前已解锁）。
func (s *PrivacyService) RemovePrivacy(ctx context.Context, userID uint64, meta RequestMeta, fileID uint64) error {
	rec, err := s.store.Privacy.FindByFileIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrFileNotFound
		}
		return err
	}
	checker, err := s.Checker(ctx, userID)
	if err != nil {
		return err
	}
	if err := checker.EnsureUnlockedFolder(ctx, fileID); err != nil {
		return err
	}
	if err := s.store.Privacy.DeleteByFileID(ctx, fileID); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "privacy.remove", "privacy_folder", fileID, map[string]any{"name": rec.FileID})
	return nil
}

// Status 返回指定文件夹的隐私与解锁状态。
func (s *PrivacyService) Status(ctx context.Context, userID, fileID uint64) (*PrivacyStatusDTO, error) {
	if _, err := s.store.Files.FindByIDForUser(ctx, userID, fileID); err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	rec, err := s.store.Privacy.FindByFileIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return &PrivacyStatusDTO{FileID: fileID, IsPrivacy: false, Locked: false}, nil
		}
		return nil, err
	}
	checker, err := s.Checker(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := &PrivacyStatusDTO{
		FileID: fileID, IsPrivacy: true, AutoLockMinutes: rec.AutoLockMinutes,
		LockedUntil: rec.LockedUntil, FailedAttempts: rec.FailedAttempts,
	}
	if checker.unlocked(rec) {
		out.Unlocked = true
		out.Locked = false
		if claims, ok := s.signer.VerifyPrivacyToken(PrivacyTokenFromContext(ctx)); ok {
			exp := time.Unix(claims.ExpiresAt, 0)
			out.ExpiresAt = &exp
		}
	} else {
		out.Locked = true
	}
	return out, nil
}

// AdminReset 管理员重置用户隐私密码与锁定状态（需 user:manage 权限，中间件保证）。
func (s *PrivacyService) AdminReset(ctx context.Context, actorID uint64, meta RequestMeta, fileID uint64, newPassword string) error {
	if err := validatePrivacyPassword(newPassword); err != nil {
		return err
	}
	rec, err := s.store.Privacy.FindByFileID(ctx, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrFileNotFound
		}
		return err
	}
	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return err
	}
	if err := s.store.Privacy.UpdateFields(ctx, rec.ID, map[string]any{
		"password_verifier": hash, "token_version": rec.TokenVersion + 1,
		"failed_attempts": 0, "locked_until": nil,
	}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "privacy.admin_reset", "privacy_folder", fileID, map[string]any{"owner_id": rec.UserID})
	return nil
}

// Unused import guard
var _ = errors.Is
var _ = errs.ErrPrivacyLocked
