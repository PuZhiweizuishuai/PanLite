// Package auth 提供认证与授权基础能力：Argon2id 密码哈希、JWT 令牌与 Casbin RBAC（docs/07）。
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"

	"panlite/internal/config"
)

const (
	argon2Version = 0x13 // Argon2id v19
	saltLength    = 16
	keyLength     = 32
)

// PasswordHasher 使用 Argon2id 生成与校验密码编码串（PHC 格式）：
//
//	$argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>
type PasswordHasher struct {
	params config.Argon2Config
}

// NewPasswordHasher 按配置创建 Argon2id 哈希器。
func NewPasswordHasher(params config.Argon2Config) *PasswordHasher {
	if params.Time == 0 {
		params.Time = 3
	}
	if params.MemoryMB == 0 {
		params.MemoryMB = 64
	}
	if params.Threads == 0 {
		params.Threads = 4
	}
	return &PasswordHasher{params: params}
}

// Hash 计算密码的 Argon2id 编码串（随机盐）。
func (h *PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("生成密码盐: %w", err)
	}
	memory := h.params.MemoryMB * 1024 // MB → KiB
	hash := argon2.IDKey([]byte(password), salt, h.params.Time, memory, h.params.Threads, keyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2Version, memory, h.params.Time, h.params.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// Verify 校验明文密码与编码串是否匹配；编码串非法时返回错误。
func (h *PasswordHasher) Verify(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("密码哈希格式非法")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2Version {
		return false, errors.New("不支持的 Argon2 版本")
	}
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return false, fmt.Errorf("解析 Argon2 参数: %w", err)
	}
	if memory == 0 || iterations == 0 || threads == 0 {
		return false, errors.New("Argon2 参数非法")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("解码密码盐: %w", err)
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) == 0 || len(expected) > 1024 {
		return false, errors.New("解码密码哈希失败")
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}
