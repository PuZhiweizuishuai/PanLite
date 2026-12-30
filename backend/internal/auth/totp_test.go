package auth

import (
	"strings"
	"testing"
	"time"
)

func TestTOTPGenerateAndValidate(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if len(secret) != 32 { // 20 字节 → base32 无 padding 32 字符
		t.Fatalf("secret length = %d, want 32: %q", len(secret), secret)
	}
	now := time.Now()
	code := ""
	// 从当前实现推导正确验证码：ValidateTOTP 对当前时刻生成的码必须通过
	// 这里直接用内部算法计算（测试同包可访问）
	raw, err := totpEncoding.DecodeString(secret)
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	code = currentCode(raw, now)
	if !ValidateTOTP(code, secret, now, 1) {
		t.Fatalf("ValidateTOTP(%s) failed for current time", code)
	}
	// 上一步长（时钟回拨 30s，skew=1 内）
	if !ValidateTOTP(currentCode(raw, now.Add(-totpPeriod*time.Second)), secret, now, 1) {
		t.Fatal("previous period code with skew=1 should pass")
	}
	// 错误码
	if ValidateTOTP("000000", secret, now, 0) && code != "000000" {
		t.Fatal("wrong code should fail")
	}
	if ValidateTOTP("12345", secret, now, 1) {
		t.Fatal("5-digit code should fail")
	}
	if ValidateTOTP("abcdef", secret, now, 1) {
		t.Fatal("non-digit code should fail")
	}
	if ValidateTOTP("", secret, now, 1) {
		t.Fatal("empty code should fail")
	}
	// 超出 skew 的旧码
	if ValidateTOTP(currentCode(raw, now.Add(-10*totpPeriod*time.Second)), secret, now, 1) {
		t.Fatal("code 10 periods old should fail")
	}
	// 非法密钥
	if ValidateTOTP(code, "!!!not-base32!!!", now, 1) {
		t.Fatal("invalid secret should fail")
	}
}

func TestTOTPProvisioningURL(t *testing.T) {
	secret, _ := GenerateTOTPSecret()
	u := TOTPProvisioningURL(secret, "PanLite", "alice")
	if !strings.HasPrefix(u, "otpauth://totp/PanLite:alice?") {
		t.Fatalf("unexpected url: %s", u)
	}
	if !strings.Contains(u, "secret="+secret) || !strings.Contains(u, "issuer=PanLite") || !strings.Contains(u, "period=30") || !strings.Contains(u, "digits=6") {
		t.Fatalf("url missing standard params: %s", u)
	}
}

func TestNormalizeTOTPSecret(t *testing.T) {
	if got := NormalizeTOTPSecret("abcd ef12"); got != "ABCDEF12" { // 去空格转大写，8%8=0 无 padding
		t.Fatalf("NormalizeTOTPSecret spacing = %q", got)
	}
	if got := NormalizeTOTPSecret("abcdefgh"); got != "ABCDEFGH" {
		t.Fatalf("NormalizeTOTPSecret = %q", got)
	}
}
