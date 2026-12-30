package local

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"panlite/internal/storage"
)

func newTestLocal(t *testing.T) (*Local, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "storage")
	d, err := New(storage.PolicyConfig{Driver: "local", RootPath: root})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return d.(*Local), root
}

func TestLocalPutGetStatDelete(t *testing.T) {
	d, root := newTestLocal(t)
	ctx := context.Background()
	content := []byte("panlite-raw-bytes-原始字节")
	key := storage.ObjectKey(1, "abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234")

	if err := d.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	// 物理文件位于 root 下按哈希分片目录
	phys := filepath.Join(root, filepath.FromSlash(key))
	raw, err := os.ReadFile(phys)
	if err != nil {
		t.Fatalf("read physical file: %v", err)
	}
	if !bytes.Equal(raw, content) {
		t.Fatalf("physical content mismatch: %q", raw)
	}
	// 原始字节未加密 / 未修改
	if key != "1/objects/ab/cd/abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234" {
		t.Fatalf("ObjectKey() = %q", key)
	}

	rc, err := d.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	got := make([]byte, len(content))
	if _, err := rc.Read(got); err != nil {
		t.Fatalf("read: %v", err)
	}
	_ = rc.Close()
	if !bytes.Equal(got, content) {
		t.Fatalf("Get() content mismatch")
	}

	info, err := d.Stat(ctx, key)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Size != int64(len(content)) {
		t.Fatalf("Stat().Size = %d", info.Size)
	}
	if _, err := d.Stat(ctx, "1/objects/00/00/not-exist"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat(missing) err = %v, want ErrNotFound", err)
	}

	if err := d.Delete(ctx, []string{key, "1/objects/00/00/missing"}); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := os.Stat(phys); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("physical file should be removed, stat err = %v", err)
	}
	if _, err := d.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(deleted) err = %v, want ErrNotFound", err)
	}
}

func TestLocalPutSizeMismatchAndNoResidue(t *testing.T) {
	d, root := newTestLocal(t)
	key := storage.ObjectKey(1, strings.Repeat("a", 64))
	err := d.Put(context.Background(), key, bytes.NewReader([]byte("short")), 100)
	if !errors.Is(err, storage.ErrSizeMismatch) {
		t.Fatalf("Put(size mismatch) err = %v, want ErrSizeMismatch", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(key))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("object should not exist after size mismatch: %v", statErr)
	}
	// 同目录临时文件也已清理
	entries, _ := os.ReadDir(filepath.Dir(filepath.Join(root, filepath.FromSlash(key))))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".put-") {
			t.Fatalf("residual temp file: %s", e.Name())
		}
	}
}

func TestLocalRejectsTraversalKeys(t *testing.T) {
	d, root := newTestLocal(t)
	ctx := context.Background()
	badKeys := []string{
		"", "/etc/passwd", "../secret", "1/../../secret", `1\objects\x`, "1/objects/./x", "a//b", "a\x00b",
	}
	for _, key := range badKeys {
		if err := d.Put(ctx, key, strings.NewReader("x"), 1); !errors.Is(err, storage.ErrInvalidKey) {
			t.Fatalf("Put(%q) err = %v, want ErrInvalidKey", key, err)
		}
		if _, err := d.Get(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
			t.Fatalf("Get(%q) err = %v, want ErrInvalidKey", key, err)
		}
	}
	// 确认 root 之外没有写入
	parent := filepath.Dir(root)
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		if e.Name() == "secret" {
			t.Fatal("traversal wrote outside root")
		}
	}
}

func TestLocalCaps(t *testing.T) {
	d, _ := newTestLocal(t)
	caps := d.Caps()
	if !caps.ServerCopy || caps.DirectLink || caps.Multipart || caps.Redirect {
		t.Fatalf("unexpected caps: %+v", caps)
	}
}

func TestObjectKeyWithExtAndExtFromFileName(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	base := "1/objects/ab/ab/" + hash
	cases := []struct {
		name string
		want string
	}{
		{"photo.JPG", base + ".jpg"},
		{"archive.tar.gz", base + ".gz"},
		{"a.7z", base + ".7z"},
		{"README", base},
		{".env", base},
		{"trailing.", base},
		{"..env", base},
		{"a.b c", base},
		{"a.中", base},
		{"a." + strings.Repeat("x", 17), base},
	}
	for _, c := range cases {
		if got := storage.ObjectKeyWithExt(1, hash, storage.ExtFromFileName(c.name)); got != c.want {
			t.Fatalf("ObjectKeyWithExt(ExtFromFileName(%q)) = %q, want %q", c.name, got, c.want)
		}
	}
	// 直接传入的扩展名同样清洗：带点 / 大写可接受，路径字符与超长丢弃
	if got := storage.ObjectKeyWithExt(1, hash, ".PNG"); got != base+".png" {
		t.Fatalf("direct ext .PNG = %q", got)
	}
	for _, bad := range []string{"../jpg", "jp/g", `jp\g`, ".", "..", "j p", strings.Repeat("x", 17)} {
		if got := storage.ObjectKeyWithExt(1, hash, bad); got != base {
			t.Fatalf("bad ext %q should be dropped, got %q", bad, got)
		}
	}
	// 无扩展名版本与历史选型保持完全一致
	if got := storage.ObjectKey(1, hash); got != base {
		t.Fatalf("ObjectKey() = %q, want %q", got, base)
	}
	// 带后缀对象键仍能通过本地驱动合法性校验并正常落盘 / 读取
	if err := storage.ValidateKey(base + ".jpg"); err != nil {
		t.Fatalf("ValidateKey(with ext) err = %v", err)
	}
	d, root := newTestLocal(t)
	ctx := context.Background()
	key := base + ".jpg"
	if err := d.Put(ctx, key, strings.NewReader("img-bytes"), 9); err != nil {
		t.Fatalf("Put(with ext) err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(key))); err != nil {
		t.Fatalf("带后缀对象落盘路径异常: %v", err)
	}
}
