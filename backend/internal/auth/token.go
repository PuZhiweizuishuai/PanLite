package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// TokenIssuer access token 的签发者。
	TokenIssuer = "panlite"
	// TokenTypeAccess access token 类型标识。
	TokenTypeAccess = "access"

	minSecretLength = 32
	refreshRawBytes = 32
	familyIDBytes   = 16
)

// AccessClaims 是 access token 的 JWT Claims。
// sid 为 refresh 令牌族 ID（一次登录 = 一个会话族），用于会话管理与改密时保留当前会话。
type AccessClaims struct {
	UserID    uint64 `json:"uid"`
	Username  string `json:"username"`
	SessionID string `json:"sid"`
	Type      string `json:"typ"`
	jwt.RegisteredClaims
}

// TokenManager 负责签发与校验 JWT access token，以及生成 refresh token。
type TokenManager struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
	now        func() time.Time
}

// ResolveJWTSecret 解析 JWT 密钥：配置为空时生成 32 字节随机密钥（generated=true，仅本次进程有效）；
// 已配置但长度不足 32 字节时返回错误（docs/07 §2.2）。
func ResolveJWTSecret(configured string) (secret []byte, generated bool, err error) {
	if configured == "" {
		buf := make([]byte, minSecretLength)
		if _, err := rand.Read(buf); err != nil {
			return nil, false, fmt.Errorf("生成 JWT 临时密钥: %w", err)
		}
		return buf, true, nil
	}
	if len(configured) < minSecretLength {
		return nil, false, fmt.Errorf("auth.jwt_secret 长度不足 %d 字节", minSecretLength)
	}
	return []byte(configured), false, nil
}

// NewTokenManager 创建令牌管理器。
func NewTokenManager(secret []byte, accessTTL, refreshTTL time.Duration) (*TokenManager, error) {
	if len(secret) < minSecretLength {
		return nil, fmt.Errorf("JWT 密钥长度不足 %d 字节", minSecretLength)
	}
	if accessTTL <= 0 || refreshTTL <= 0 {
		return nil, errors.New("access_ttl / refresh_ttl 必须大于 0")
	}
	return &TokenManager{
		secret:     secret,
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
		now:        time.Now,
	}, nil
}

// AccessTTL 返回 access token 有效期。
func (m *TokenManager) AccessTTL() time.Duration { return m.accessTTL }

// RefreshTTL 返回 refresh token 有效期。
func (m *TokenManager) RefreshTTL() time.Duration { return m.refreshTTL }

// SetNow 注入时钟（测试使用）。
func (m *TokenManager) SetNow(fn func() time.Time) {
	if fn != nil {
		m.now = fn
	}
}

// IssueAccessToken 签发 HS256 access token，返回 token 与有效期（秒）。
func (m *TokenManager) IssueAccessToken(userID uint64, username, familyID string) (string, int64, error) {
	now := m.now()
	expiresAt := now.Add(m.accessTTL)
	jti, err := randomHex(12)
	if err != nil {
		return "", 0, err
	}
	claims := AccessClaims{
		UserID:    userID,
		Username:  username,
		SessionID: familyID,
		Type:      TokenTypeAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    TokenIssuer,
			Subject:   strconv.FormatUint(userID, 10),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)),
			ID:        jti,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.secret)
	if err != nil {
		return "", 0, fmt.Errorf("签名 access token: %w", err)
	}
	return signed, int64(m.accessTTL.Seconds()), nil
}

// ParseAccessToken 校验并解析 access token；任何失败都视为未登录 / 令牌失效。
func (m *TokenManager) ParseAccessToken(tokenString string) (*AccessClaims, error) {
	if tokenString == "" {
		return nil, errors.New("缺少 access token")
	}
	claims := &AccessClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(TokenIssuer),
		jwt.WithLeeway(10*time.Second),
		jwt.WithTimeFunc(func() time.Time { return m.now() }),
	)
	token, err := parser.ParseWithClaims(tokenString, claims, func(t *jwt.Token) (any, error) {
		return m.secret, nil
	})
	if err != nil {
		return nil, fmt.Errorf("解析 access token: %w", err)
	}
	if !token.Valid || claims.Type != TokenTypeAccess || claims.UserID == 0 || claims.SessionID == "" {
		return nil, errors.New("access token 内容非法")
	}
	return claims, nil
}

// NewRefreshToken 生成随机 refresh token 明文及其 SHA-256 哈希（库中只存哈希）。
func NewRefreshToken() (raw, hash string, err error) {
	buf := make([]byte, refreshRawBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("生成 refresh token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf)
	return raw, HashRefreshToken(raw), nil
}

// HashRefreshToken 计算 refresh token 明文的 SHA-256 十六进制哈希。
func HashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// NewFamilyID 生成 refresh token 族 ID（32 位十六进制随机串）。
func NewFamilyID() (string, error) {
	return randomHex(familyIDBytes)
}

// RandomPassword 生成指定长度的随机密码（URL 安全字符集，保证含大小写字母与数字）。
func RandomPassword(length int) (string, error) {
	if length < 12 {
		length = 12
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成随机密码: %w", err)
	}
	out := make([]byte, length)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成随机串: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
