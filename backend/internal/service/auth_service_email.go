package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"panlite/internal/mail"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// 邮箱验证码场景（内存保存哈希，一次性使用、限时有效）。
const (
	emailCodePurposePasswordReset = "password_reset" // 忘记密码：通过邮箱验证码重置密码
	emailCodePurposeLogin         = "login_2fa"      // 登录二次验证：邮箱验证码完成两步验证
	emailCodePurposeEnable2FA     = "enable_email_2fa"

	emailCodeTTL            = 10 * time.Minute
	emailCodeResendInterval = 60 * time.Second
	emailCodeMaxAttempts    = 5
)

type emailCodeEntry struct {
	hash      string
	email     string
	sentAt    time.Time
	expiresAt time.Time
	attempts  int
}

// SetMailer 注入邮件发送器（测试可替换为假实现）。
func (s *AuthService) SetMailer(sender mail.Sender) {
	s.mailer = sender
}

func emailCodeKey(purpose string, userID uint64) string {
	return fmt.Sprintf("%s:%d", purpose, userID)
}

func (s *AuthService) siteName(ctx context.Context) string {
	if s.settings != nil {
		return s.settings.SiteName(ctx)
	}
	return "PanLite"
}

func (s *AuthService) mailEnabled(ctx context.Context) bool {
	return s.settings != nil && s.settings.MailEnabled(ctx)
}

// email2FAAvailable 判断用户的邮箱二次验证当前是否可用（已开启邮箱服务且绑定邮箱）。
func (s *AuthService) email2FAAvailable(ctx context.Context, user *model.User) bool {
	if user == nil || !user.Email2FAEnabled {
		return false
	}
	if strings.TrimSpace(derefString(user.Email)) == "" {
		return false
	}
	return s.mailEnabled(ctx)
}

// maskEmail 对邮箱做脱敏展示（如 alice@example.com → a***e@example.com）。
func maskEmail(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		return "***"
	}
	local, domain := email[:at], email[at+1:]
	if len(local) <= 1 {
		return "*@" + domain
	}
	if len(local) == 2 {
		return local[:1] + "***@" + domain
	}
	return local[:1] + "***" + local[len(local)-1:] + "@" + domain
}

func generateEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", fmt.Errorf("生成邮箱验证码: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func hashEmailCode(code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

// sendEmailCode 生成 6 位验证码并发送邮件：同一用户同一场景 60 秒内不可重复发送，
// 验证码 10 分钟有效、最多尝试 5 次、校验通过后立即作废。
func (s *AuthService) sendEmailCode(ctx context.Context, purpose string, user *model.User, build func(code string) (subject, body string)) (string, error) {
	email := strings.TrimSpace(derefString(user.Email))
	if email == "" {
		return "", errs.ErrEmailNotBound
	}
	code, err := generateEmailCode()
	if err != nil {
		return "", err
	}
	key := emailCodeKey(purpose, user.ID)
	now := s.now()

	s.codeMu.Lock()
	if prev, ok := s.codes[key]; ok {
		if !prev.expiresAt.After(now) {
			delete(s.codes, key)
		} else if wait := emailCodeResendInterval - now.Sub(prev.sentAt); wait > 0 {
			s.codeMu.Unlock()
			secs := int(wait.Seconds()) + 1
			return "", errs.New(errs.CodeEmailCodeCooldown, http.StatusTooManyRequests, fmt.Sprintf("验证码发送过于频繁，请 %d 秒后再试", secs))
		}
	}
	hash := hashEmailCode(code)
	s.codes[key] = &emailCodeEntry{
		hash:      hash,
		email:     email,
		sentAt:    now,
		expiresAt: now.Add(emailCodeTTL),
	}
	s.codeMu.Unlock()

	subject, body := build(code)
	if s.mailer == nil {
		s.dropEmailCode(key, hash)
		return "", errs.Wrap(errs.ErrMailSendFailed.Code, errs.ErrMailSendFailed.HTTPStatus, errs.ErrMailSendFailed.Message, errors.New("邮件发送器未初始化"))
	}
	if err := s.mailer.Send(ctx, mail.Message{To: email, Subject: subject, Body: body}); err != nil {
		s.dropEmailCode(key, hash)
		if s.logger != nil {
			s.logger.Warn("发送邮箱验证码失败", "purpose", purpose, "user_id", user.ID, "error", err)
		}
		return "", errs.Wrap(errs.ErrMailSendFailed.Code, errs.ErrMailSendFailed.HTTPStatus, errs.ErrMailSendFailed.Message, err)
	}
	return maskEmail(email), nil
}

// dropEmailCode 发送失败时清理本次预占的验证码（仅清理同一份验证码，避免误删并发写入的新验证码）。
func (s *AuthService) dropEmailCode(key, hash string) {
	s.codeMu.Lock()
	if entry, ok := s.codes[key]; ok && entry.hash == hash {
		delete(s.codes, key)
	}
	s.codeMu.Unlock()
}

// verifyEmailCode 校验邮箱验证码（一次性：校验通过即删除；错误次数达到上限后作废）。
func (s *AuthService) verifyEmailCode(purpose string, userID uint64, code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	key := emailCodeKey(purpose, userID)
	want := hashEmailCode(code)
	now := s.now()

	s.codeMu.Lock()
	defer s.codeMu.Unlock()
	entry, ok := s.codes[key]
	if !ok {
		return false
	}
	if !entry.expiresAt.After(now) || entry.attempts >= emailCodeMaxAttempts {
		delete(s.codes, key)
		return false
	}
	if subtle.ConstantTimeCompare([]byte(entry.hash), []byte(want)) == 1 {
		delete(s.codes, key)
		return true
	}
	entry.attempts++
	if entry.attempts >= emailCodeMaxAttempts {
		delete(s.codes, key)
	}
	return false
}

func (s *AuthService) clearLoginFailures(username string) {
	s.guard.ClearAccount(username)
}

// SendPasswordResetCode 向账号绑定的邮箱发送重置密码验证码。
// 为防止账号枚举：账号不存在、已禁用或未绑定邮箱时静默返回成功（不发送邮件）。
func (s *AuthService) SendPasswordResetCode(ctx context.Context, meta RequestMeta, identifier string) error {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return validationError("请输入用户名或绑定的邮箱")
	}
	if !s.mailEnabled(ctx) {
		return errs.ErrMailNotConfigured
	}
	user, err := s.store.Users.FindByLogin(ctx, identifier)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil
		}
		return err
	}
	if user.Status != model.UserStatusActive || strings.TrimSpace(derefString(user.Email)) == "" {
		return nil
	}
	site := s.siteName(ctx)
	display := strings.TrimSpace(user.Nickname)
	if display == "" {
		display = user.Username
	}
	_, err = s.sendEmailCode(ctx, emailCodePurposePasswordReset, user, func(code string) (string, string) {
		subject := fmt.Sprintf("【%s】重置密码验证码", site)
		body := fmt.Sprintf(
			"您好，%s：\r\n\r\n您正在重置 %s 账号（%s）的登录密码，验证码为：%s\r\n\r\n验证码 %d 分钟内有效，仅可使用一次。如非本人操作，请忽略本邮件，您的密码不会被修改。\r\n",
			display, site, user.Username, code, int(emailCodeTTL.Minutes()),
		)
		return subject, body
	})
	if err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, user.ID, "auth.password_reset_code", "user", user.ID, nil)
	return nil
}

// ResetPasswordByEmail 通过邮箱验证码重置密码；成功后吊销该用户全部会话并解除强制改密标记。
func (s *AuthService) ResetPasswordByEmail(ctx context.Context, meta RequestMeta, identifier, code, newPassword string) error {
	identifier = strings.TrimSpace(identifier)
	code = strings.TrimSpace(code)
	if identifier == "" {
		return validationError("请输入用户名或绑定的邮箱")
	}
	if code == "" {
		return validationError("请输入邮箱验证码")
	}
	if !s.mailEnabled(ctx) {
		return errs.ErrMailNotConfigured
	}
	// 先校验新密码策略，避免密码不合规时白白消耗已通过的验证码
	if err := s.users.validatePassword(ctx, newPassword); err != nil {
		return err
	}
	user, err := s.store.Users.FindByLogin(ctx, identifier)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrEmailCodeInvalid
		}
		return err
	}
	if user.Status != model.UserStatusActive {
		return errs.ErrEmailCodeInvalid
	}
	if !s.verifyEmailCode(emailCodePurposePasswordReset, user.ID, code) {
		return errs.ErrEmailCodeInvalid
	}
	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return err
	}
	now := time.Now()
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if err := tx.Users.UpdateFields(ctx, user.ID, map[string]any{
			"password_hash":        hash,
			"must_change_password": false,
		}); err != nil {
			return err
		}
		if err := tx.Tokens.RevokeAllForUser(ctx, user.ID, now); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, user.ID, "auth.password_reset", "user", user.ID, nil)
		return nil
	})
	if err != nil {
		return err
	}
	s.clearLoginFailures(user.Username)
	return nil
}

// SendLoginEmailCode 登录二次验证：校验账号密码后，向绑定邮箱发送登录验证码。
func (s *AuthService) SendLoginEmailCode(ctx context.Context, meta RequestMeta, username, password string) (string, error) {
	login := strings.TrimSpace(username)
	if login == "" || password == "" {
		return "", validationError("请输入用户名和密码")
	}
	loginKey := strings.ToLower(login)
	if retry, locked := s.guard.Locked(meta.IP, loginKey); locked {
		return "", lockedLoginError(retry)
	}
	user, err := s.store.Users.FindByLogin(ctx, login)
	if err != nil {
		if repository.IsNotFound(err) {
			if s.dummyHash != "" {
				_, _ = s.verifyPassword(ctx, password, s.dummyHash)
			}
			s.guard.RecordFailure(meta.IP, loginKey)
			return "", errs.ErrWrongPassword
		}
		return "", err
	}
	ok, verifyErr := s.verifyPassword(ctx, password, user.PasswordHash)
	if verifyErr != nil {
		if _, isBiz := errs.As(verifyErr); isBiz {
			return "", verifyErr
		}
	}
	if verifyErr != nil || !ok {
		s.guard.RecordFailure(meta.IP, loginKey)
		return "", errs.ErrWrongPassword
	}
	if user.Status != model.UserStatusActive {
		return "", errs.ErrAccountDisabled
	}
	if !user.Email2FAEnabled {
		return "", validationError("该账号未开启邮箱二次验证")
	}
	if !s.mailEnabled(ctx) {
		return "", errs.ErrMailNotConfigured
	}
	if strings.TrimSpace(derefString(user.Email)) == "" {
		return "", errs.ErrEmailNotBound
	}
	site := s.siteName(ctx)
	masked, err := s.sendEmailCode(ctx, emailCodePurposeLogin, user, func(code string) (string, string) {
		subject := fmt.Sprintf("【%s】登录验证码", site)
		body := fmt.Sprintf(
			"您好，%s：\r\n\r\n您正在登录 %s 账号（%s），本次登录验证码为：%s\r\n\r\n验证码 %d 分钟内有效，仅可使用一次。如非本人操作，请勿将验证码告知他人，并建议及时修改账号密码。\r\n",
			user.Username, site, user.Username, code, int(emailCodeTTL.Minutes()),
		)
		return subject, body
	})
	if err != nil {
		return "", err
	}
	s.guard.Clear(meta.IP, loginKey)
	return masked, nil
}

// SendEnableEmail2FACode 向当前用户绑定的邮箱发送「开启邮箱二次验证」确认码。
func (s *AuthService) SendEnableEmail2FACode(ctx context.Context, meta RequestMeta, userID uint64) (string, error) {
	user, err := s.findUserByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if user.Email2FAEnabled {
		return "", validationError("邮箱二次验证已开启")
	}
	if !s.mailEnabled(ctx) {
		return "", errs.ErrMailNotConfigured
	}
	if strings.TrimSpace(derefString(user.Email)) == "" {
		return "", errs.ErrEmailNotBound
	}
	site := s.siteName(ctx)
	masked, err := s.sendEmailCode(ctx, emailCodePurposeEnable2FA, user, func(code string) (string, string) {
		subject := fmt.Sprintf("【%s】开启邮箱二次验证", site)
		body := fmt.Sprintf(
			"您好，%s：\r\n\r\n您正在为 %s 账号（%s）开启邮箱二次验证，验证码为：%s\r\n\r\n验证码 %d 分钟内有效，仅可使用一次。如非本人操作，请忽略本邮件。\r\n",
			user.Username, site, user.Username, code, int(emailCodeTTL.Minutes()),
		)
		return subject, body
	})
	if err != nil {
		return "", err
	}
	return masked, nil
}

// EnableEmail2FA 校验邮箱验证码后开启邮箱二次验证（此后登录需邮箱验证码或 TOTP 动态码）。
func (s *AuthService) EnableEmail2FA(ctx context.Context, meta RequestMeta, userID uint64, code string) error {
	user, err := s.findUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user.Email2FAEnabled {
		return validationError("邮箱二次验证已开启")
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return validationError("请输入邮箱验证码")
	}
	if !s.mailEnabled(ctx) {
		return errs.ErrMailNotConfigured
	}
	if !s.verifyEmailCode(emailCodePurposeEnable2FA, user.ID, code) {
		return errs.ErrEmailCodeInvalid
	}
	if err := s.store.Users.UpdateFields(ctx, user.ID, map[string]any{"email_2fa_enabled": true}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, user.ID, "auth.email_2fa_enable", "user", user.ID, nil)
	return nil
}

// DisableEmail2FA 校验账号密码后关闭邮箱二次验证。
func (s *AuthService) DisableEmail2FA(ctx context.Context, meta RequestMeta, userID uint64, password string) error {
	user, err := s.findUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if !user.Email2FAEnabled {
		return validationError("邮箱二次验证未开启")
	}
	if password == "" {
		return validationError("请输入账号密码以确认关闭")
	}
	if ok, _ := s.verifyPassword(ctx, password, user.PasswordHash); !ok {
		return errs.ErrWrongPassword
	}
	if err := s.store.Users.UpdateFields(ctx, user.ID, map[string]any{"email_2fa_enabled": false}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, user.ID, "auth.email_2fa_disable", "user", user.ID, nil)
	return nil
}
