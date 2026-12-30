package service

import (
	"context"
	"strings"

	"panlite/internal/auth"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// 账号安全：TOTP 两步验证（docs/04 §3.1 /users/me/2fa/*，docs/07 §6）。
// 流程：setup 生成密钥（未启用）→ 验证器 App 扫码 → enable 用当前验证码开启；
// 关闭需验证账号密码；开启后登录必须提供 6 位动态码（缺失返回 10004）。

// TOTPSetupDTO 是 POST /users/me/2fa/setup 的响应。
type TOTPSetupDTO struct {
	Secret      string `json:"secret"`       // base32 密钥（手动录入用）
	OtpauthURL  string `json:"otpauth_url"`  // 验证器 App 扫码用
	AccountName string `json:"account_name"` // 展示的账号标识
	Issuer      string `json:"issuer"`       // 展示的站点名
}

// Setup2FA 生成新的 TOTP 密钥并保存（此时不启用，enable 校验通过后才生效）。
func (s *AuthService) Setup2FA(ctx context.Context, userID uint64) (*TOTPSetupDTO, error) {
	user, err := s.findUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user.TOTPEnabled {
		return nil, validationError("两步验证已开启，如需重新配置请先关闭")
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		return nil, err
	}
	if err := s.store.Users.UpdateFields(ctx, user.ID, map[string]any{
		"totp_secret":  secret,
		"totp_enabled": false,
	}); err != nil {
		return nil, err
	}
	issuer := "PanLite"
	if s.settings != nil {
		issuer = s.settings.SiteName(ctx)
	}
	return &TOTPSetupDTO{
		Secret:      secret,
		OtpauthURL:  auth.TOTPProvisioningURL(secret, issuer, user.Username),
		AccountName: user.Username,
		Issuer:      issuer,
	}, nil
}

// Enable2FA 用当前验证码确认并开启两步验证。
func (s *AuthService) Enable2FA(ctx context.Context, meta RequestMeta, userID uint64, code string) error {
	user, err := s.findUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user.TOTPEnabled {
		return validationError("两步验证已开启")
	}
	secret := derefString(user.TOTPSecret)
	if secret == "" {
		return validationError("请先获取两步验证密钥（setup）")
	}
	if strings.TrimSpace(code) == "" {
		return validationError("请输入验证器 App 显示的 6 位验证码")
	}
	if !auth.ValidateTOTP(code, secret, s.now(), 1) {
		return validationError("验证码错误或已过期，请重试")
	}
	if err := s.store.Users.UpdateFields(ctx, user.ID, map[string]any{"totp_enabled": true}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, user.ID, "auth.2fa_enable", "user", user.ID, nil)
	return nil
}

// Disable2FA 校验账号密码后关闭两步验证并清除密钥。
func (s *AuthService) Disable2FA(ctx context.Context, meta RequestMeta, userID uint64, password string) error {
	user, err := s.findUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if !user.TOTPEnabled {
		return validationError("两步验证未开启")
	}
	if password == "" {
		return validationError("请输入账号密码以确认关闭")
	}
	if ok, _ := s.verifyPassword(ctx, password, user.PasswordHash); !ok {
		return errs.ErrWrongPassword
	}
	if err := s.store.Users.UpdateFields(ctx, user.ID, map[string]any{
		"totp_secret":  nil,
		"totp_enabled": false,
	}); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, user.ID, "auth.2fa_disable", "user", user.ID, nil)
	return nil
}

func (s *AuthService) findUserByID(ctx context.Context, userID uint64) (*model.User, error) {
	u, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	return u, nil
}
