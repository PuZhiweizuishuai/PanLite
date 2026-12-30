// Package local 实现本地磁盘存储驱动（docs/06 §3）：
// 内容寻址、原始字节落盘；写入先写同目录临时文件再原子重命名；root 越界校验。
package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"panlite/internal/storage"
)

func init() {
	storage.Register("local", New)
}

// Local 是基于本地文件系统的存储驱动。
type Local struct {
	root string // 绝对路径，策略 root_path
}

var _ storage.Driver = (*Local)(nil)

// New 创建本地驱动实例；root_path 为空时回退到 config.local_root，再回退 ./data/storage。
func New(cfg storage.PolicyConfig) (storage.Driver, error) {
	root := strings.TrimSpace(cfg.RootPath)
	if root == "" {
		if v, ok := cfg.Config["local_root"].(string); ok {
			root = strings.TrimSpace(v)
		}
	}
	if root == "" {
		root = "./data/storage"
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析本地存储根目录 %q: %w", root, err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("创建本地存储根目录 %q: %w", abs, err)
	}
	return &Local{root: abs}, nil
}

// Root 返回本地存储根目录的绝对路径（测试 / 运维排查用）。
func (l *Local) Root() string { return l.root }

// resolve 将对象键解析为 root 内的绝对路径，并做 root 包含校验（防路径穿越）。
func (l *Local) resolve(key string) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	full := filepath.Join(l.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(l.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", storage.ErrInvalidKey
	}
	return full, nil
}

// Put 写入对象：先写同目录临时文件，校验字节数后原子重命名到目标键。
func (l *Local) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	full, err := l.resolve(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建对象目录: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".put-*")
	if err != nil {
		return fmt.Errorf("创建对象临时文件: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	written, copyErr := copyWithContext(ctx, tmp, r)
	if copyErr != nil {
		cleanup()
		return fmt.Errorf("写入对象临时文件: %w", copyErr)
	}
	if size >= 0 && written != size {
		cleanup()
		return fmt.Errorf("%w: 期望 %d 字节，实际写入 %d 字节", storage.ErrSizeMismatch, size, written)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("刷盘对象临时文件: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("关闭对象临时文件: %w", err)
	}
	if err := os.Rename(tmpPath, full); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("原子落盘对象: %w", err)
	}
	return nil
}

// Get 打开对象读取流。
func (l *Local) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full, err := l.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, storage.ErrNotFound
		}
		return nil, fmt.Errorf("打开对象: %w", err)
	}
	return f, nil
}

// Delete 删除对象（不存在视为成功，幂等）。
func (l *Local) Delete(ctx context.Context, keys []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var firstErr error
	for _, key := range keys {
		full, err := l.resolve(key)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = fmt.Errorf("删除对象 %q: %w", key, err)
			}
		}
	}
	return firstErr
}

// Stat 返回对象元信息。
func (l *Local) Stat(ctx context.Context, key string) (*storage.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full, err := l.resolve(key)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, storage.ErrNotFound
		}
		return nil, fmt.Errorf("读取对象元信息: %w", err)
	}
	if info.IsDir() {
		return nil, storage.ErrNotFound
	}
	return &storage.ObjectInfo{
		Key:      key,
		Size:     info.Size(),
		ETag:     "",
		Modified: info.ModTime(),
	}, nil
}

// Caps 本地驱动能力：服务端复制；不提供客户端直传 / 重定向（签名直链后续可选扩展）。
func (l *Local) Caps() storage.Caps {
	return storage.Caps{DirectLink: false, Multipart: false, ServerCopy: true, Redirect: false}
}

// DiskCapacity 读取本地存储根目录所在磁盘的容量与剩余可用空间（不创建目录，目录不存在时回溯最近的已存在父目录）。
func DiskCapacity(root string) (*storage.CapacityInfo, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		root = "./data/storage"
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析本地存储根目录 %q: %w", root, err)
	}
	probe := abs
	for {
		if _, statErr := os.Stat(probe); statErr == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	total, free, err := diskFreeBytes(probe)
	if err != nil {
		return nil, err
	}
	return &storage.CapacityInfo{TotalBytes: total, FreeBytes: free}, nil
}

// Capacity 上报本地存储根目录所在磁盘的总容量与剩余可用空间。
func (l *Local) Capacity(ctx context.Context) (*storage.CapacityInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return DiskCapacity(l.root)
}

// Test 连通性测试：检查根目录可写（创建并删除探针文件）。
func (l *Local) Test(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.CreateTemp(l.root, ".panlite-test-*")
	if err != nil {
		return fmt.Errorf("本地存储根目录不可写: %w", err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// copyWithContext 流式复制并在复制过程中响应 context 取消。
func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 256*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			wn, writeErr := dst.Write(buf[:n])
			written += int64(wn)
			if writeErr != nil {
				return written, writeErr
			}
			if wn != n {
				return written, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return written, nil
		}
		if readErr != nil {
			return written, readErr
		}
	}
}
