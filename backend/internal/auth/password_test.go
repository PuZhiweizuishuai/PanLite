package auth

import (
	"strings"
	"testing"

	"panlite/internal/config"
)

func TestPasswordHasherHashAndVerify(t *testing.T) {
	h := NewPasswordHasher(config.Argon2Config{Time: 1, MemoryMB: 8, Threads: 1})

	hash1, err := h.Hash("Passw0rd!23")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	hash2, err := h.Hash("Passw0rd!23")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	if hash1 == hash2 {
		t.Fatal("两次哈希应使用不同的随机盐")
	}
	if !strings.HasPrefix(hash1, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("unexpected PHC format: %q", hash1)
	}
	if strings.Contains(hash1, "Passw0rd!23") {
		t.Fatal("哈希串不应包含明文密码")
	}

	ok, err := h.Verify("Passw0rd!23", hash1)
	if err != nil || !ok {
		t.Fatalf("Verify(correct) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = h.Verify("passw0rd!23", hash1)
	if err != nil || ok {
		t.Fatalf("Verify(wrong) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestPasswordHasherVerifyMalformed(t *testing.T) {
	h := NewPasswordHasher(config.Argon2Config{Time: 1, MemoryMB: 8, Threads: 1})
	for _, encoded := range []string{
		"",
		"plain-text",
		"$argon2i$v=19$m=8192,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=18$m=8192,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=x,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=8192,t=1,p=1$!!!$aGFzaA",
		"$argon2id$v=19$m=8192,t=1,p=1$c2FsdA$!!!",
	} {
		if _, err := h.Verify("whatever", encoded); err == nil {
			t.Fatalf("Verify(%q) expected error", encoded)
		}
	}
}

func TestRandomPassword(t *testing.T) {
	seen := make(map[string]struct{})
	for i := 0; i < 20; i++ {
		p, err := RandomPassword(16)
		if err != nil {
			t.Fatalf("RandomPassword() error = %v", err)
		}
		if len(p) != 16 {
			t.Fatalf("len = %d, want 16", len(p))
		}
		if _, dup := seen[p]; dup {
			t.Fatal("RandomPassword 生成了重复密码")
		}
		seen[p] = struct{}{}
	}
	if p, _ := RandomPassword(4); len(p) != 12 {
		t.Fatalf("过短长度应提升到 12，实际 %d", len(p))
	}
}
