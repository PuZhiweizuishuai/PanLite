package cryptoutil

import "testing"

func TestCipherNilWhenNoMasterKey(t *testing.T) {
	if c := NewCipher(""); c != nil {
		t.Fatalf("NewCipher(\"\") = %+v, want nil", c)
	}
}

func TestCipherRoundTrip(t *testing.T) {
	c := NewCipher("unit-test-master-key")
	if c == nil || !c.Enabled() {
		t.Fatal("cipher should be enabled with master key")
	}
	plain := "s3cr3t-ACCESS-KEY"
	enc := c.Encrypt(plain)
	if enc == plain || !IsEncrypted(enc) {
		t.Fatalf("Encrypt() = %q, want prefixed ciphertext", enc)
	}
	if got := c.Decrypt(enc); got != plain {
		t.Fatalf("Decrypt() = %q, want %q", got, plain)
	}
	// 明文与空值原样返回
	if got := c.Decrypt(plain); got != plain {
		t.Fatalf("Decrypt(plain) = %q, want unchanged", got)
	}
	if got := c.Encrypt(""); got != "" {
		t.Fatalf("Encrypt(\"\") = %q, want empty", got)
	}
	// 重复加密不叠加
	if again := c.Encrypt(enc); again != enc {
		t.Fatal("double encryption should be idempotent")
	}
}

func TestCipherWrongKeyFailsClosed(t *testing.T) {
	c1 := NewCipher("key-one")
	enc := c1.Encrypt("secret-value")
	c2 := NewCipher("key-two")
	if got := c2.Decrypt(enc); got != "" {
		t.Fatalf("Decrypt with wrong key = %q, want empty", got)
	}
	// 未启用加密时解密密文原样返回（保持密文，由上层视为不可用）
	plainCipher := NewCipher("")
	if got := plainCipher.Decrypt(enc); got != enc {
		t.Fatalf("nil cipher Decrypt = %q, want unchanged", got)
	}
}

func TestCipherMapHelpers(t *testing.T) {
	c := NewCipher("map-key")
	m := map[string]any{"secret_key": "sk-abc", "endpoint": "http://x", "token": ""}
	c.EncryptMap(m, []string{"secret_key", "password", "token"})
	if !IsEncrypted(m["secret_key"].(string)) {
		t.Fatal("secret_key not encrypted")
	}
	if m["endpoint"] != "http://x" {
		t.Fatalf("endpoint changed: %v", m["endpoint"])
	}
	c.DecryptMap(m, []string{"secret_key", "token"})
	if m["secret_key"] != "sk-abc" {
		t.Fatalf("secret_key decrypt = %v", m["secret_key"])
	}
}
