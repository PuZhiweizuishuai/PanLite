// Package cryptoutil 提供敏感配置字段的可选 AES-GCM 加密（docs/07 §8）。
// 主密钥来自 security.master_key（建议环境变量注入，不入库）；
// 未配置主密钥时 Cipher 为 nil，所有字段保持明文（轻量部署靠文件权限保护 config.yml）。
// 密文格式：enc:v1:<base64(iv | ciphertext)>；无前缀的值视为明文原样返回。
package cryptoutil

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

// EncPrefix 是加密值的前缀标记。
const EncPrefix = "enc:v1:"

// Cipher 是基于 AES-256-GCM 的字段加密器；nil 表示未启用加密。
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher 由主密钥派生 AES-256 密钥并创建加密器；masterKey 为空时返回 nil（未启用加密）。
func NewCipher(masterKey string) *Cipher {
	key := strings.TrimSpace(masterKey)
	if key == "" {
		return nil
	}
	digest := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(digest[:])
	if err != nil {
		return nil
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil
	}
	return &Cipher{aead: aead}
}

// Enabled 返回加密器是否可用。
func (c *Cipher) Enabled() bool { return c != nil && c.aead != nil }

// IsEncrypted 判断值是否为加密格式。
func IsEncrypted(value string) bool { return strings.HasPrefix(value, EncPrefix) }

// Encrypt 加密字符串；未启用加密、值为空或已是密文时原样返回。
func (c *Cipher) Encrypt(plain string) string {
	if !c.Enabled() || plain == "" || IsEncrypted(plain) {
		return plain
	}
	iv := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return plain
	}
	sealed := c.aead.Seal(iv, iv, []byte(plain), nil)
	return EncPrefix + base64.StdEncoding.EncodeToString(sealed)
}

// Decrypt 解密字符串；未启用加密、非密文格式或解密失败时：
// 非密文原样返回（兼容历史明文），密文解密失败返回空串（视为密钥不匹配，禁止泄露）。
func (c *Cipher) Decrypt(value string) string {
	if !c.Enabled() || value == "" || !IsEncrypted(value) {
		return value
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, EncPrefix))
	if err != nil || len(raw) < c.aead.NonceSize() {
		return ""
	}
	nonce, ct := raw[:c.aead.NonceSize()], raw[c.aead.NonceSize():]
	plain, err := c.aead.Open(nil, nonce, ct, nil)
	if err != nil {
		// 主密钥不匹配或密文被篡改：返回空串，不返回任何派生内容
		return ""
	}
	return string(plain)
}

// EncryptMap 就地加密 map 中指定键的字符串值。
func (c *Cipher) EncryptMap(m map[string]any, keys []string) {
	if !c.Enabled() || m == nil {
		return
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			m[k] = c.Encrypt(toString(v))
		}
	}
}

// DecryptMap 就地解密 map 中指定键的字符串值。
func (c *Cipher) DecryptMap(m map[string]any, keys []string) {
	if !c.Enabled() || m == nil {
		return
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			m[k] = c.Decrypt(toString(v))
		}
	}
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return ""
}

// ErrDecryptFailed 表示密文无法解密（主密钥不匹配或数据被篡改）。
var ErrDecryptFailed = errors.New("cryptoutil: 解密失败（主密钥不匹配或密文损坏）")
