package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP 两步验证（RFC 6238，SHA-1 / 6 位数字 / 30 秒步长）。
// 为保持「少依赖」原则（docs/01 §2），在此自行实现 HOTP/TOTP，不引入 pquerna/otp。
// 与主流验证器 App（Google Authenticator / Microsoft Authenticator / 1Password 等）兼容。

const (
	totpPeriod   = 30 // 秒
	totpDigits   = 6
	totpSecretLn = 20 // 字节（160bit，标准推荐）
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret 生成新的 base32 随机密钥。
func GenerateTOTPSecret() (string, error) {
	b := make([]byte, totpSecretLn)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("生成 TOTP 密钥: %w", err)
	}
	return totpEncoding.EncodeToString(b), nil
}

// NormalizeTOTPSecret 规范化用户输入的 base32 密钥（去空白、转大写、补全 padding）。
func NormalizeTOTPSecret(secret string) string {
	secret = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	if pad := len(secret) % 8; pad != 0 {
		secret += strings.Repeat("=", 8-pad)
	}
	return secret
}

// TOTPProvisioningURL 生成 otpauth:// 迁移链接（验证器 App 扫码 / 手动录入）。
func TOTPProvisioningURL(secret, issuer, account string) string {
	params := url.Values{}
	params.Set("secret", secret)
	if issuer != "" {
		params.Set("issuer", issuer)
		params.Set("algorithm", "SHA1")
		params.Set("digits", fmt.Sprintf("%d", totpDigits))
		params.Set("period", fmt.Sprintf("%d", totpPeriod))
	}
	label := account
	if issuer != "" {
		label = issuer + ":" + account
	}
	return fmt.Sprintf("otpauth://totp/%s?%s", url.PathEscape(label), params.Encode())
}

// hotp 为 RFC 4226 HMAC-SHA1 动态码。
func hotp(secret []byte, counter uint64) string {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint64(sum[offset])&0x7f)<<24 |
		uint64(sum[offset+1])<<16 |
		uint64(sum[offset+2])<<8 |
		uint64(sum[offset+3])
	return fmt.Sprintf("%0*d", totpDigits, value%1000000)
}

// currentCode 计算给定时刻的 TOTP。
func currentCode(secret []byte, t time.Time) string {
	return hotp(secret, uint64(t.Unix())/totpPeriod)
}

// ValidateTOTP 校验 6 位动态码；允许 ±skew 个步长的时钟偏移；验证码必须为纯数字。
// 空验证码直接失败；secret 非法 base32 时返回 false。
func ValidateTOTP(code, secret string, now time.Time, skew int) bool {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	raw, err := totpEncoding.DecodeString(NormalizeTOTPSecret(secret))
	if err != nil || len(raw) == 0 {
		return false
	}
	if skew < 0 {
		skew = 0
	}
	counter := uint64(now.Unix()) / totpPeriod
	for i := -int64(skew); i <= int64(skew); i++ {
		c := uint64(int64(counter) + i)
		// 常量时间比较，避免时序侧信道
		if subtle.ConstantTimeCompare([]byte(hotp(raw, c)), []byte(code)) == 1 {
			return true
		}
	}
	return false
}
