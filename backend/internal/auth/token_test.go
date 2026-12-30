package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestResolveJWTSecret(t *testing.T) {
	secret, generated, err := ResolveJWTSecret("")
	if err != nil || !generated || len(secret) != minSecretLength {
		t.Fatalf("empty secret: len=%d generated=%v err=%v", len(secret), generated, err)
	}
	secret, generated, err = ResolveJWTSecret(testSecret)
	if err != nil || generated || string(secret) != testSecret {
		t.Fatalf("configured secret: generated=%v err=%v", generated, err)
	}
	if _, _, err := ResolveJWTSecret("too-short"); err == nil {
		t.Fatal("短密钥应返回错误")
	}
}

func TestAccessTokenIssueAndParse(t *testing.T) {
	tm, err := NewTokenManager([]byte(testSecret), 30*time.Minute, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("NewTokenManager() error = %v", err)
	}
	now := time.Unix(1_800_000_000, 0)
	tm.SetNow(func() time.Time { return now })

	token, expiresIn, err := tm.IssueAccessToken(42, "alice", "fam-1")
	if err != nil {
		t.Fatalf("IssueAccessToken() error = %v", err)
	}
	if expiresIn != int64((30 * time.Minute).Seconds()) {
		t.Fatalf("expiresIn = %d", expiresIn)
	}
	claims, err := tm.ParseAccessToken(token)
	if err != nil {
		t.Fatalf("ParseAccessToken() error = %v", err)
	}
	if claims.UserID != 42 || claims.Username != "alice" || claims.SessionID != "fam-1" || claims.Type != TokenTypeAccess {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if claims.Issuer != TokenIssuer || claims.Subject != "42" {
		t.Fatalf("unexpected registered claims: %+v", claims.RegisteredClaims)
	}

	// 过期后应拒绝
	tm.SetNow(func() time.Time { return now.Add(31 * time.Minute) })
	if _, err := tm.ParseAccessToken(token); err == nil {
		t.Fatal("过期 token 应解析失败")
	}
}

func TestAccessTokenRejectsTamperingAndWrongKey(t *testing.T) {
	tm, _ := NewTokenManager([]byte(testSecret), 30*time.Minute, 7*24*time.Hour)
	token, _, err := tm.IssueAccessToken(1, "admin", "fam")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected jwt format: %q", token)
	}
	tampered := parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-2] + "xx"
	if _, err := tm.ParseAccessToken(tampered); err == nil {
		t.Fatal("签名被篡改的 token 应解析失败")
	}

	other, _ := NewTokenManager([]byte("ffffffffffffffffffffffffffffffff"), 30*time.Minute, 7*24*time.Hour)
	if _, err := other.ParseAccessToken(token); err == nil {
		t.Fatal("不同密钥签发的 token 应解析失败")
	}

	// alg=none 应被拒绝
	none := jwt.NewWithClaims(jwt.SigningMethodNone, AccessClaims{
		UserID: 1, Username: "admin", SessionID: "fam", Type: TokenTypeAccess,
		RegisteredClaims: jwt.RegisteredClaims{Issuer: TokenIssuer, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	})
	noneToken, _ := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := tm.ParseAccessToken(noneToken); err == nil {
		t.Fatal("alg=none token 应被拒绝")
	}
}

func TestRefreshTokenGeneration(t *testing.T) {
	raw1, hash1, err := NewRefreshToken()
	if err != nil {
		t.Fatalf("NewRefreshToken() error = %v", err)
	}
	raw2, hash2, _ := NewRefreshToken()
	if raw1 == raw2 || hash1 == hash2 {
		t.Fatal("refresh token 应随机且唯一")
	}
	if hash1 != HashRefreshToken(raw1) || len(hash1) != 64 {
		t.Fatalf("HashRefreshToken 不一致或长度非法: %d", len(hash1))
	}
	if strings.Contains(hash1, raw1) {
		t.Fatal("哈希中不应出现明文")
	}
	f1, _ := NewFamilyID()
	f2, _ := NewFamilyID()
	if f1 == f2 || len(f1) != 32 {
		t.Fatalf("family id 非法: %q %q", f1, f2)
	}
}

func TestNewTokenManagerRejectsShortSecret(t *testing.T) {
	if _, err := NewTokenManager([]byte("short"), time.Minute, time.Hour); err == nil {
		t.Fatal("短密钥应返回错误")
	}
	if _, err := NewTokenManager([]byte(testSecret), 0, time.Hour); err == nil {
		t.Fatal("ttl=0 应返回错误")
	}
}
