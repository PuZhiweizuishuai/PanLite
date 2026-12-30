package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"panlite/internal/auth"
	"panlite/internal/config"
	"panlite/internal/mail"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// AuthService 负责注册、登录、refresh 轮换、登出、改密与会话管理。
type AuthService struct {
	cfg      *config.Config
	store    *repository.Store
	rbac     *auth.RBAC
	hasher   *auth.PasswordHasher
	tokens   *auth.TokenManager
	users    *UserService
	settings *SettingService
	logger   *slog.Logger

	// 登录防撞库：三维失败计数 + 渐进锁定（见 login_guard.go）
	guard *loginGuard
	// hashSem 限制同时进行的密码哈希校验数量，防止大量并发登录耗尽 Argon2 内存 / CPU
	hashSem chan struct{}
	// dummyHash 用于账号不存在时执行一次等价耗时的哈希校验，消除时序侧信道，防止按响应时间枚举账号
	dummyHash string
	// 邮箱验证码（忘记密码 / 邮箱二次验证登录 / 开启邮箱二次验证）：内存保存哈希，一次性使用、限时有效
	mailer mail.Sender
	codeMu sync.Mutex
	codes  map[string]*emailCodeEntry
	now    func() time.Time

	// WebDAV Basic 认证缓存：成功校验后短时缓存，避免第三方客户端高频请求反复执行 Argon2；
	// 缓存中记录用户当前密码哈希，密码变更后旧凭据自动失效。
	webdavMu    sync.Mutex
	webdavCache map[string]webdavCredCacheEntry
}

// webdavCredCacheEntry 缓存成功校验的设备凭据（绑定 credentialID + 凭据哈希，吊销 / 禁用立即失效）。
type webdavCredCacheEntry struct {
	userID       uint64
	credentialID uint64
	passwordHash string
	expiresAt    time.Time
}

const webdavCredCacheTTL = 5 * time.Minute

// NewAuthService 创建认证服务。
func NewAuthService(cfg *config.Config, store *repository.Store, rbac *auth.RBAC, hasher *auth.PasswordHasher, tokens *auth.TokenManager, users *UserService, settings *SettingService, logger *slog.Logger) *AuthService {
	s := &AuthService{
		cfg:         cfg,
		store:       store,
		rbac:        rbac,
		hasher:      hasher,
		tokens:      tokens,
		users:       users,
		settings:    settings,
		logger:      logger,
		codes:       make(map[string]*emailCodeEntry),
		webdavCache: make(map[string]webdavCredCacheEntry),
		now:         time.Now,
	}
	s.guard = newLoginGuard(cfg.Server.RateLimit, func() time.Time { return s.now() })
	concurrency := cfg.Server.RateLimit.PasswordConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	s.hashSem = make(chan struct{}, concurrency)
	dummyPasswordHashOnce.Do(func() {
		if dummy, err := hasher.Hash("panlite-dummy-password-for-timing-equalization"); err == nil {
			dummyPasswordHash = dummy
		} else if logger != nil {
			logger.Warn("初始化登录时序等化哈希失败", "error", err)
		}
	})
	s.dummyHash = dummyPasswordHash
	return s
}

// 全局只生成一次占位哈希，避免每个 AuthService 实例重复执行 Argon2（测试环境多实例时明显拖慢启动）。
var (
	dummyPasswordHashOnce sync.Once
	dummyPasswordHash     string
)

// verifyPassword 在并发信号量保护下校验密码（避免 Argon2 内存 / CPU 被并发登录压垮）。
// 信号量等待期间遵循请求上下文取消；超时 / 取消时返回 429 限流错误。
func (s *AuthService) verifyPassword(ctx context.Context, password, hash string) (bool, error) {
	if s.hashSem != nil {
		select {
		case s.hashSem <- struct{}{}:
			defer func() { <-s.hashSem }()
		case <-ctx.Done():
			return false, errs.WithMessage(errs.ErrRateLimited, "系统繁忙，请稍后再试")
		}
	}
	return s.hasher.Verify(password, hash)
}

// RegisterInput 是 POST /auth/register 的输入。
type RegisterInput struct {
	Username   string
	Email      string
	Password   string
	InviteCode string
	Nickname   string
}

// Register 按注册模式（open / invite / admin_only / closed）创建普通用户并自动登录。
func (s *AuthService) Register(ctx context.Context, meta RequestMeta, in RegisterInput) (*AuthResult, error) {
	username := strings.TrimSpace(in.Username)
	if err := validateUsername(username); err != nil {
		return nil, err
	}
	email := normalizeEmail(in.Email)
	if email != nil {
		if err := validateEmail(*email); err != nil {
			return nil, err
		}
	}
	nickname := strings.TrimSpace(in.Nickname)
	if nickname == "" {
		nickname = username
	}
	if len([]rune(nickname)) > maxNickname {
		return nil, validationError("昵称不能超过 64 个字符")
	}
	if err := s.users.validatePassword(ctx, in.Password); err != nil {
		return nil, err
	}

	// 注册模式为系统设置，管理后台修改后即时生效
	registerMode := s.cfg.Auth.RegisterMode
	if s.settings != nil {
		registerMode = s.settings.RegisterMode(ctx)
	}
	var invite *model.InviteCode
	switch registerMode {
	case "open":
		// 开放注册
	case "invite":
		// 邀请码独立表存储（UUID），一码一用：先查存在性与状态，最终在下方事务内原子核销
		code := strings.TrimSpace(in.InviteCode)
		if code == "" {
			return nil, errs.ErrInviteInvalid
		}
		ic, err := s.store.InviteCodes.FindByCode(ctx, code)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, errs.ErrInviteInvalid
			}
			return nil, err
		}
		if ic.Status != model.InviteCodeStatusUnused || ic.UsedBy != nil || ic.UsedAt != nil {
			return nil, errs.WithMessage(errs.ErrInviteInvalid, "邀请码已被使用")
		}
		invite = ic
	case "admin_only":
		return nil, errs.WithMessage(errs.ErrRegisterClosed, "当前仅允许管理员创建账号")
	case "closed":
		return nil, errs.ErrRegisterClosed
	default:
		return nil, errs.ErrRegisterClosed
	}

	taken, err := s.store.Users.ExistsUsername(ctx, username, 0)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errs.ErrUsernameTaken
	}
	if email != nil {
		taken, err = s.store.Users.ExistsEmail(ctx, *email, 0)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, errs.ErrEmailTaken
		}
	}

	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return nil, err
	}
	// 新用户默认使用系统级存储池分配（default_policy_id=0），不再绑定具体全局池。
	if _, err := resolveDefaultPolicy(ctx, s.store); err != nil {
		if errors.Is(err, errNoStoragePolicy) {
			return nil, errs.ErrPolicyNotFound
		}
		return nil, err
	}
	userRole, err := s.store.Roles.FindByName(ctx, model.RoleUser)
	if err != nil {
		return nil, fmt.Errorf("查找默认角色: %w", err)
	}
	defQuota := defaultQuotaBytes(ctx, s.store)

	user := &model.User{
		Username:        username,
		Email:           email,
		PasswordHash:    hash,
		Nickname:        nickname,
		Status:          model.UserStatusActive,
		DefaultPolicyID: 0,
		Language:        model.LanguageZhCN,
		Theme:           model.ThemeSystem,
		DefaultView:     model.ViewList,
	}
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.Create(ctx, user); err != nil {
			return err
		}
		if err := tx.Users.AddUserRole(ctx, user.ID, userRole.ID); err != nil {
			return err
		}
		if err := tx.Quotas.UpsertQuota(ctx, user.ID, 0, defQuota); err != nil {
			return err
		}
		auditDetail := map[string]any{"username": username}
		if invite != nil {
			// 条件更新原子核销（status=unused → used）：并发使用同一邀请码时仅一个能成功，
			// 核销失败则整个注册事务回滚（不会留下用户）。
			claimed, err := tx.InviteCodes.MarkUsed(ctx, invite.ID, user.ID, truncate(meta.IP, 64), truncate(lookupIPLocation(meta.IP), 128), time.Now())
			if err != nil {
				return err
			}
			if !claimed {
				return errs.WithMessage(errs.ErrInviteInvalid, "邀请码已被使用")
			}
			auditDetail["invite_code_id"] = invite.ID
		}
		writeAudit(ctx, tx, s.logger, meta, user.ID, "auth.register", "user", user.ID, auditDetail)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := s.rbac.AddRoleForUser(user.ID, userRole.Name); err != nil {
		return nil, err
	}
	return s.issueSession(ctx, user, meta)
}

// LoginInput 是 POST /auth/login 的输入。
type LoginInput struct {
	Username  string
	Password  string
	TOTPCode  string // 启用 TOTP 两步验证后填写
	EmailCode string // 启用邮箱二次验证后填写（与 TOTPCode 二选一，任一通过即可）
}

// Login 校验用户名或邮箱 + 密码，失败计数达到阈值后按三维（IP+账号 / 账号 / IP）渐进锁定。
// 错误文案统一为「用户名或密码错误」，避免账号枚举（docs/07 §2.1）；
// 启用两步验证的账号在密码正确后还需提供有效 TOTP / 邮箱验证码（docs/04 §3.1）。
func (s *AuthService) Login(ctx context.Context, meta RequestMeta, in LoginInput) (*AuthResult, error) {
	login := strings.TrimSpace(in.Username)
	if login == "" || in.Password == "" {
		return nil, validationError("请输入用户名和密码")
	}
	loginKey := strings.ToLower(login)
	if retry, locked := s.guard.Locked(meta.IP, loginKey); locked {
		// 锁定期间仍尽量关联账号 ID，使账号本人能在登录历史中看到针对自己的异常尝试。
		var uid *uint64
		if u, err := s.store.Users.FindByLogin(ctx, login); err == nil {
			uid = &u.ID
		}
		writeLoginLog(ctx, s.store, s.logger, meta, uid, login, false, "locked")
		return nil, lockedLoginError(retry)
	}

	user, err := s.store.Users.FindByLogin(ctx, login)
	if err != nil {
		if repository.IsNotFound(err) {
			// 账号不存在也执行一次等价耗时的哈希校验，避免通过响应时间差枚举账号
			if s.dummyHash != "" {
				_, _ = s.verifyPassword(ctx, in.Password, s.dummyHash)
			}
			s.guard.RecordFailure(meta.IP, loginKey)
			writeLoginLog(ctx, s.store, s.logger, meta, nil, login, false, "user_not_found")
			return nil, errs.ErrWrongPassword
		}
		return nil, err
	}
	ok, verifyErr := s.verifyPassword(ctx, in.Password, user.PasswordHash)
	if verifyErr != nil {
		if _, isBiz := errs.As(verifyErr); isBiz {
			return nil, verifyErr
		}
	}
	if verifyErr != nil || !ok {
		s.guard.RecordFailure(meta.IP, loginKey)
		writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "wrong_password")
		return nil, errs.ErrWrongPassword
	}
	if user.Status != model.UserStatusActive {
		writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "disabled")
		return nil, errs.ErrAccountDisabled
	}
	// 两步验证（TOTP 或邮箱验证码）；验证失败计入登录失败次数，防止穷举 6 位验证码
	// 邮箱二次验证仅在管理员开启邮箱服务且账号已绑定邮箱时生效，避免管理员关闭邮箱后用户无法登录。
	totpRequired := user.TOTPEnabled
	emailRequired := user.Email2FAEnabled && s.email2FAAvailable(ctx, user)
	if totpRequired || emailRequired {
		totpCode := strings.TrimSpace(in.TOTPCode)
		emailCode := strings.TrimSpace(in.EmailCode)
		if totpCode == "" && emailCode == "" {
			writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "2fa_required")
			return nil, errs.ErrNeed2FA
		}
		verified := false
		if totpCode != "" && totpRequired && auth.ValidateTOTP(totpCode, derefString(user.TOTPSecret), s.now(), 1) {
			verified = true
		}
		if !verified && emailCode != "" && emailRequired && s.verifyEmailCode(emailCodePurposeLogin, user.ID, emailCode) {
			verified = true
		}
		if !verified {
			s.guard.RecordFailure(meta.IP, loginKey)
			writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "2fa_invalid")
			return nil, errs.ErrTOTPInvalid
		}
	}
	s.guard.Clear(meta.IP, loginKey)

	now := time.Now()
	ipLocation := truncate(lookupIPLocation(meta.IP), 128)
	fields := map[string]any{"last_login_at": now, "last_login_ip": truncate(meta.IP, 64), "last_login_ip_location": ipLocation}
	if err := s.store.Users.UpdateFields(ctx, user.ID, fields); err != nil {
		return nil, err
	}
	user.LastLoginAt = &now
	user.LastLoginIP = truncate(meta.IP, 64)
	user.LastLoginIPLocation = ipLocation
	writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, true, "")
	writeAudit(ctx, s.store, s.logger, meta, user.ID, "auth.login", "user", user.ID, nil)
	return s.issueSession(ctx, user, meta)
}

// webdavCacheKey 生成 WebDAV 认证缓存键（只保存摘要，不保存明文密码）。
func webdavCacheKey(login, password string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(login)) + "\x00" + password))
	return hex.EncodeToString(sum[:])
}

// VerifyWebDAVBasic 校验 WebDAV Basic 认证：用户名（或邮箱）+ 设备专用密码（plwd_<id>_<secret>）。
// 不再接受账号登录密码；设备凭据可在个人设置中单独创建 / 吊销，开启 WebDAV 开关后才可认证。
// 复用登录失败计数（独立命名空间，不影响网页登录）与 Argon2 并发信号量；成功结果短时缓存，
// 但每次命中仍实时校验账号状态、WebDAV 开关与凭据是否已吊销。
func (s *AuthService) VerifyWebDAVBasic(ctx context.Context, meta RequestMeta, login, password string) (*model.User, error) {
	login = strings.TrimSpace(login)
	if login == "" || password == "" {
		return nil, errs.ErrWrongPassword
	}
	loginKey := "webdav|" + strings.ToLower(login)
	cacheKey := webdavCacheKey(login, password)
	now := s.now()

	// 1) 命中缓存：实时加载用户与凭据并核对状态（禁用 / 关闭 WebDAV / 吊销立即失效）。
	s.webdavMu.Lock()
	entry, hit := s.webdavCache[cacheKey]
	if hit && !now.Before(entry.expiresAt) {
		delete(s.webdavCache, cacheKey)
		hit = false
	}
	s.webdavMu.Unlock()
	if hit {
		user, err := s.store.Users.FindByID(ctx, entry.userID)
		if err == nil && user.Status == model.UserStatusActive && user.WebDAVEnabled {
			cred, cerr := s.store.WebDAV.FindCredentialByID(ctx, entry.credentialID)
			if cerr == nil && cred.UserID == user.ID && cred.RevokedAt == nil && cred.PasswordHash == entry.passwordHash {
				s.touchWebDAVCredential(ctx, meta, cred)
				return user, nil
			}
		}
		// 状态已变化：继续走完整校验（得到明确的失败原因并清理）
	}

	// 2) 独立防撞库计数：避免 WebDAV 客户端错误重试把网页登录账号锁死。
	if retry, locked := s.guard.Locked(meta.IP, loginKey); locked {
		return nil, lockedLoginError(retry)
	}
	user, err := s.store.Users.FindByLogin(ctx, login)
	if err != nil {
		if repository.IsNotFound(err) {
			if s.dummyHash != "" {
				_, _ = s.verifyPassword(ctx, password, s.dummyHash)
			}
			s.guard.RecordFailure(meta.IP, loginKey)
			writeLoginLog(ctx, s.store, s.logger, meta, nil, login, false, "webdav_user_not_found")
			return nil, errs.ErrWrongPassword
		}
		return nil, err
	}
	if user.Status != model.UserStatusActive {
		writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "disabled")
		return nil, errs.ErrAccountDisabled
	}
	if !user.WebDAVEnabled {
		writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "webdav_disabled")
		return nil, errs.WithMessage(errs.ErrUnauthorized, "WebDAV 服务未开启")
	}
	credID, secret, ok := parseWebDAVToken(password)
	if !ok {
		if s.dummyHash != "" {
			_, _ = s.verifyPassword(ctx, password, s.dummyHash)
		}
		s.guard.RecordFailure(meta.IP, loginKey)
		writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "webdav_invalid_credential")
		return nil, errs.WithMessage(errs.ErrWrongPassword, "WebDAV 设备密码无效")
	}
	cred, err := s.store.WebDAV.FindActiveCredentialForUser(ctx, user.ID, credID)
	if err != nil {
		if repository.IsNotFound(err) {
			if s.dummyHash != "" {
				_, _ = s.verifyPassword(ctx, secret, s.dummyHash)
			}
			s.guard.RecordFailure(meta.IP, loginKey)
			writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "webdav_credential_revoked")
			return nil, errs.WithMessage(errs.ErrWrongPassword, "WebDAV 设备凭据无效或已吊销")
		}
		return nil, err
	}
	verified, verifyErr := s.verifyPassword(ctx, secret, cred.PasswordHash)
	if verifyErr != nil {
		if _, isBiz := errs.As(verifyErr); isBiz {
			return nil, verifyErr
		}
	}
	if verifyErr != nil || !verified {
		s.guard.RecordFailure(meta.IP, loginKey)
		writeLoginLog(ctx, s.store, s.logger, meta, &user.ID, login, false, "webdav_wrong_credential")
		return nil, errs.WithMessage(errs.ErrWrongPassword, "WebDAV 设备凭据无效或已吊销")
	}
	s.guard.Clear(meta.IP, loginKey)
	s.touchWebDAVCredential(ctx, meta, cred)

	// 3) 写入短期缓存（顺手清理过期项，避免缓存无限增长）。
	expires := now.Add(webdavCredCacheTTL)
	s.webdavMu.Lock()
	if len(s.webdavCache) > 1024 {
		for k, v := range s.webdavCache {
			if !now.Before(v.expiresAt) {
				delete(s.webdavCache, k)
			}
		}
	}
	s.webdavCache[cacheKey] = webdavCredCacheEntry{
		userID:       user.ID,
		credentialID: cred.ID,
		passwordHash: cred.PasswordHash,
		expiresAt:    expires,
	}
	s.webdavMu.Unlock()
	return user, nil
}

// touchWebDAVCredential 记录设备最近使用信息（1 分钟内 IP / UA 未变化则跳过写库，避免高频请求放大写压力）。
func (s *AuthService) touchWebDAVCredential(ctx context.Context, meta RequestMeta, cred *model.WebDAVCredential) {
	now := time.Now()
	ip := truncate(meta.IP, 64)
	ua := truncate(meta.UserAgent, 255)
	if cred.LastUsedAt != nil && now.Sub(*cred.LastUsedAt) < time.Minute && cred.LastIP == ip && cred.LastUserAgent == ua {
		return
	}
	fields := map[string]any{
		"last_used_at":     now,
		"last_ip":          ip,
		"last_ip_location": truncate(lookupIPLocation(meta.IP), 128),
		"last_user_agent":  ua,
		"updated_at":       now,
	}
	if err := s.store.WebDAV.UpdateCredentialUsage(ctx, cred.ID, fields); err != nil && s.logger != nil {
		s.logger.Warn("更新 WebDAV 设备使用信息失败", "credential_id", cred.ID, "error", err)
	}
	cred.LastUsedAt = &now
	cred.LastIP = ip
	cred.LastUserAgent = ua
}

func (s *AuthService) issueSession(ctx context.Context, u *model.User, meta RequestMeta) (*AuthResult, error) {
	now := time.Now()
	familyID, err := auth.NewFamilyID()
	if err != nil {
		return nil, err
	}
	raw, hash, err := auth.NewRefreshToken()
	if err != nil {
		return nil, err
	}
	rt := &model.RefreshToken{
		UserID:     u.ID,
		TokenHash:  hash,
		FamilyID:   familyID,
		ExpiresAt:  now.Add(s.tokens.RefreshTTL()),
		UserAgent:  truncate(meta.UserAgent, 255),
		IP:         truncate(meta.IP, 64),
		IPLocation: truncate(lookupIPLocation(meta.IP), 128),
		CreatedAt:  now,
	}
	if err := s.store.Tokens.Create(ctx, rt); err != nil {
		return nil, err
	}
	access, expiresIn, err := s.tokens.IssueAccessToken(u.ID, u.Username, familyID)
	if err != nil {
		return nil, err
	}
	profile, err := s.users.Profile(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return &AuthResult{
		AccessToken:      access,
		TokenType:        "Bearer",
		ExpiresIn:        expiresIn,
		RefreshToken:     raw,
		RefreshExpiresIn: int64(s.tokens.RefreshTTL().Seconds()),
		User:             profile,
	}, nil
}

// Refresh 轮换 refresh token：旧令牌立即作废并签发同族新令牌；
// 已作废令牌再次出现（重用）→ 整族吊销并拒绝（docs/07 §2.2）。
func (s *AuthService) Refresh(ctx context.Context, meta RequestMeta, rawRefresh string) (*AuthResult, error) {
	rawRefresh = strings.TrimSpace(rawRefresh)
	if rawRefresh == "" {
		return nil, errs.ErrRefreshInvalid
	}
	hash := auth.HashRefreshToken(rawRefresh)

	var (
		outcome    string
		familyID   string
		reuseUser  uint64
		issuedRaw  string
		issuedUser *model.User
	)
	err := s.store.Transaction(ctx, func(tx *repository.Store) error {
		rt, err := tx.Tokens.FindByHash(ctx, hash)
		if err != nil {
			if repository.IsNotFound(err) {
				outcome = "invalid"
				return nil
			}
			return err
		}
		now := time.Now()
		if rt.RevokedAt != nil {
			// 重用检测：已作废 refresh 再现 → 整族吊销
			if err := tx.Tokens.RevokeFamily(ctx, rt.FamilyID, now); err != nil {
				return err
			}
			outcome = "reuse"
			reuseUser = rt.UserID
			return nil
		}
		if !rt.ExpiresAt.After(now) {
			outcome = "invalid"
			return nil
		}
		u, err := tx.Users.FindByID(ctx, rt.UserID)
		if err != nil {
			if repository.IsNotFound(err) {
				outcome = "invalid"
				return nil
			}
			return err
		}
		if u.Status != model.UserStatusActive {
			if err := tx.Tokens.RevokeFamily(ctx, rt.FamilyID, now); err != nil {
				return err
			}
			outcome = "disabled"
			return nil
		}
		// 原子抢占旧令牌：并发刷新时只有一个请求能成功轮换
		claimed, err := tx.Tokens.RevokeIfActive(ctx, rt.ID, now)
		if err != nil {
			return err
		}
		if !claimed {
			if err := tx.Tokens.RevokeFamily(ctx, rt.FamilyID, now); err != nil {
				return err
			}
			outcome = "reuse"
			reuseUser = rt.UserID
			return nil
		}
		rawNew, hashNew, err := auth.NewRefreshToken()
		if err != nil {
			return err
		}
		next := &model.RefreshToken{
			UserID:     u.ID,
			TokenHash:  hashNew,
			FamilyID:   rt.FamilyID,
			ExpiresAt:  now.Add(s.tokens.RefreshTTL()),
			UserAgent:  truncate(meta.UserAgent, 255),
			IP:         truncate(meta.IP, 64),
			IPLocation: truncate(lookupIPLocation(meta.IP), 128),
			CreatedAt:  now,
		}
		if err := tx.Tokens.Create(ctx, next); err != nil {
			return err
		}
		if err := tx.Tokens.Touch(ctx, rt.ID, now); err != nil {
			return err
		}
		outcome = "ok"
		familyID = rt.FamilyID
		issuedRaw = rawNew
		issuedUser = u
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch outcome {
	case "reuse":
		writeAudit(ctx, s.store, s.logger, meta, reuseUser, "auth.refresh_reuse", "user", reuseUser, map[string]any{"detail": "refresh token 重用，已吊销整族会话"})
		return nil, errs.ErrRefreshInvalid
	case "disabled":
		return nil, errs.ErrAccountDisabled
	case "invalid", "":
		return nil, errs.ErrRefreshInvalid
	}

	access, expiresIn, err := s.tokens.IssueAccessToken(issuedUser.ID, issuedUser.Username, familyID)
	if err != nil {
		return nil, err
	}
	profile, err := s.users.Profile(ctx, issuedUser.ID)
	if err != nil {
		return nil, err
	}
	return &AuthResult{
		AccessToken:      access,
		TokenType:        "Bearer",
		ExpiresIn:        expiresIn,
		RefreshToken:     issuedRaw,
		RefreshExpiresIn: int64(s.tokens.RefreshTTL().Seconds()),
		User:             profile,
	}, nil
}

// Logout 吊销当前 refresh 所在会话族（优先按传入 refresh 定位，否则按 access claims 的会话 ID）。
func (s *AuthService) Logout(ctx context.Context, meta RequestMeta, userID uint64, familyID, rawRefresh string) error {
	targetFamily := familyID
	if raw := strings.TrimSpace(rawRefresh); raw != "" {
		if rt, err := s.store.Tokens.FindByHash(ctx, auth.HashRefreshToken(raw)); err == nil && rt.UserID == userID {
			targetFamily = rt.FamilyID
		}
	}
	if targetFamily == "" {
		return nil
	}
	if err := s.store.Tokens.RevokeFamily(ctx, targetFamily, time.Now()); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "auth.logout", "user", userID, nil)
	return nil
}

// ChangePassword 校验旧密码后修改密码，并使其他会话的 refresh 全部失效（保留当前会话）。
func (s *AuthService) ChangePassword(ctx context.Context, meta RequestMeta, userID uint64, currentFamilyID, oldPassword, newPassword string) error {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrUserNotFound
		}
		return err
	}
	ok, verifyErr := s.verifyPassword(ctx, oldPassword, u.PasswordHash)
	if verifyErr != nil {
		if _, isBiz := errs.As(verifyErr); isBiz {
			return verifyErr
		}
	}
	if verifyErr != nil || !ok {
		return errs.ErrOldPasswordWrong
	}
	if err := s.users.validatePassword(ctx, newPassword); err != nil {
		return err
	}
	if newPassword == oldPassword {
		return validationError("新密码不能与旧密码相同")
	}
	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return err
	}
	now := time.Now()
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.UpdateFields(ctx, userID, map[string]any{
			"password_hash":        hash,
			"must_change_password": false,
		}); err != nil {
			return err
		}
		if err := tx.Tokens.RevokeAllExceptFamily(ctx, userID, currentFamilyID, now); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "auth.password_change", "user", userID, nil)
		return nil
	})
	if err != nil {
		return err
	}
	s.guard.ClearAccount(u.Username)
	return nil
}

// ListSessions 返回用户活跃会话（设备 / IP / 时间），并标记当前会话。
func (s *AuthService) ListSessions(ctx context.Context, userID uint64, currentFamilyID string) ([]SessionDTO, error) {
	tokens, err := s.store.Tokens.ListActive(ctx, userID, time.Now())
	if err != nil {
		return nil, err
	}
	out := make([]SessionDTO, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, SessionDTO{
			ID:         t.ID,
			IP:         t.IP,
			IPLocation: ipLocationOrLookup(t.IPLocation, t.IP),
			UserAgent:  t.UserAgent,
			Current:    currentFamilyID != "" && t.FamilyID == currentFamilyID,
			CreatedAt:  t.CreatedAt,
			LastUsedAt: t.LastUsedAt,
			ExpiresAt:  t.ExpiresAt,
		})
	}
	return out, nil
}

// RevokeSession 下线指定会话（吊销其所属令牌族）。
func (s *AuthService) RevokeSession(ctx context.Context, meta RequestMeta, userID, sessionID uint64) error {
	t, err := s.store.Tokens.FindByID(ctx, sessionID)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrResourceNotFound
		}
		return err
	}
	if t.UserID != userID {
		// 不泄露他人会话是否存在
		return errs.ErrResourceNotFound
	}
	if err := s.store.Tokens.RevokeFamily(ctx, t.FamilyID, time.Now()); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "user.session_revoke", "session", sessionID, nil)
	return nil
}
