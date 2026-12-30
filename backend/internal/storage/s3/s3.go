// Package s3 实现 S3 兼容对象存储驱动（docs/06 §4）：
// 兼容 MinIO / R2 / OSS / COS / B2 / AWS S3；对象键仍为内容寻址键，桶内可加路径前缀。
package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"panlite/internal/storage"
)

func init() {
	storage.Register("s3", New)
}

// S3 是 S3 兼容存储驱动。
type S3 struct {
	client   *minio.Client
	bucket   string
	prefix   string
	endpoint string
}

var (
	_ storage.Driver        = (*S3)(nil)
	_ storage.Presigner     = (*S3)(nil)
	_ storage.Copier        = (*S3)(nil)
	_ storage.Redirector    = (*S3)(nil)
	_ storage.Tester        = (*S3)(nil)
	_ storage.MountBrowser  = (*S3)(nil)
	_ storage.MountUploader = (*S3)(nil)
)

// New 按策略配置创建 S3 驱动。
// 配置字段：endpoint, region, bucket, access_key, secret_key, use_ssl, path_prefix, path_style。
func New(cfg storage.PolicyConfig) (storage.Driver, error) {
	c := cfg.Config
	endpoint := strings.TrimSpace(str(c["endpoint"]))
	useSSL := boolVal(c["use_ssl"], false)
	if strings.Contains(endpoint, "://") {
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("S3 endpoint 非法: %q", endpoint)
		}
		useSSL = strings.EqualFold(u.Scheme, "https")
		endpoint = u.Host
	}
	endpoint = strings.TrimRight(endpoint, "/")
	if endpoint == "" {
		return nil, errors.New("S3 配置缺少 endpoint")
	}
	bucket := strings.TrimSpace(str(c["bucket"]))
	if bucket == "" {
		return nil, errors.New("S3 配置缺少 bucket")
	}
	accessKey := strings.TrimSpace(str(c["access_key"]))
	secretKey := str(c["secret_key"])
	if accessKey == "" || secretKey == "" {
		return nil, errors.New("S3 配置缺少 access_key / secret_key")
	}
	region := strings.TrimSpace(str(c["region"]))
	opts := &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: useSSL,
		Region: region,
	}
	if boolVal(c["path_style"], false) {
		opts.BucketLookup = minio.BucketLookupPath
	}
	client, err := minio.New(endpoint, opts)
	if err != nil {
		return nil, fmt.Errorf("初始化 S3 客户端: %w", err)
	}
	prefix := strings.Trim(strings.TrimSpace(str(cfg.RootPath)), "/")
	if prefix == "" {
		prefix = strings.Trim(strings.TrimSpace(str(c["path_prefix"])), "/")
	}
	return &S3{client: client, bucket: bucket, prefix: prefix, endpoint: endpoint}, nil
}

// fullKey 将对象键（或挂载空间相对路径）映射为桶内完整键。
func (s *S3) fullKey(key string) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	if s.prefix == "" {
		return key, nil
	}
	full := s.prefix + "/" + key
	if err := storage.ValidateKey(full); err != nil {
		return "", err
	}
	return full, nil
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var resp minio.ErrorResponse
	if errors.As(err, &resp) {
		switch resp.Code {
		case "NoSuchKey", "NoSuchObject", "NoSuchBucket", "NotFound":
			return storage.ErrNotFound
		}
	}
	if strings.Contains(strings.ToLower(err.Error()), "nosuchkey") {
		return storage.ErrNotFound
	}
	return err
}

// Put 上传对象（PutObject，服务端自动按需分片）。
func (s *S3) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	full, err := s.fullKey(key)
	if err != nil {
		return err
	}
	if size < 0 {
		size = -1
	}
	_, err = s.client.PutObject(ctx, s.bucket, full, r, size, minio.PutObjectOptions{
		ContentType: "application/octet-stream",
	})
	if err != nil {
		return fmt.Errorf("S3 PutObject: %w", err)
	}
	return nil
}

// Get 读取对象流。
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	full, err := s.fullKey(key)
	if err != nil {
		return nil, err
	}
	obj, err := s.client.GetObject(ctx, s.bucket, full, minio.GetObjectOptions{})
	if err != nil {
		return nil, mapErr(err)
	}
	// GetObject 为惰性请求：先 Stat 触发并映射不存在错误
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		return nil, mapErr(err)
	}
	return obj, nil
}

// Delete 删除对象（不存在视为成功）。
func (s *S3) Delete(ctx context.Context, keys []string) error {
	var firstErr error
	for _, key := range keys {
		full, err := s.fullKey(key)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := s.client.RemoveObject(ctx, s.bucket, full, minio.RemoveObjectOptions{}); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Stat 查询对象元信息。
func (s *S3) Stat(ctx context.Context, key string) (*storage.ObjectInfo, error) {
	full, err := s.fullKey(key)
	if err != nil {
		return nil, err
	}
	info, err := s.client.StatObject(ctx, s.bucket, full, minio.StatObjectOptions{})
	if err != nil {
		if mapped := mapErr(err); errors.Is(mapped, storage.ErrNotFound) {
			return nil, storage.ErrNotFound
		}
		return nil, err
	}
	return &storage.ObjectInfo{Key: key, Size: info.Size, ETag: info.ETag, Modified: info.LastModified}, nil
}

// Caps S3 能力：预签名直链 / 下载重定向 / 服务端复制。
func (s *S3) Caps() storage.Caps {
	return storage.Caps{DirectLink: true, Multipart: false, ServerCopy: true, Redirect: true}
}

// PresignGet 预签名 GET。
func (s *S3) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	full, err := s.fullKey(key)
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	u, err := s.client.PresignedGetObject(ctx, s.bucket, full, ttl, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// PresignPut 预签名 PUT。
func (s *S3) PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error) {
	full, err := s.fullKey(key)
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	u, err := s.client.PresignedPutObject(ctx, s.bucket, full, ttl)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Copy 服务端复制对象。
func (s *S3) Copy(ctx context.Context, srcKey, dstKey string) error {
	src, err := s.fullKey(srcKey)
	if err != nil {
		return err
	}
	dst, err := s.fullKey(dstKey)
	if err != nil {
		return err
	}
	_, err = s.client.CopyObject(ctx,
		minio.CopyDestOptions{Bucket: s.bucket, Object: dst},
		minio.CopySrcOptions{Bucket: s.bucket, Object: src},
	)
	return err
}

// DownloadURL 返回预签名下载地址（短时效，302 重定向）。
func (s *S3) DownloadURL(ctx context.Context, key string) (string, error) {
	return s.PresignGet(ctx, key, 15*time.Minute)
}

// Test 连通性测试：检查桶是否存在且可访问。
func (s *S3) Test(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("S3 桶 %q 不存在", s.bucket)
	}
	return nil
}

// dirPrefix 返回列出 dir（相对挂载根）直接子项时使用的桶内前缀。
func (s *S3) dirPrefix(dir string) (string, error) {
	if dir == "" {
		if s.prefix == "" {
			return "", nil
		}
		return s.prefix + "/", nil
	}
	if err := storage.ValidateKey(dir); err != nil {
		return "", err
	}
	if s.prefix == "" {
		return dir + "/", nil
	}
	return s.prefix + "/" + dir + "/", nil
}

// ListDir 列出挂载前缀下指定目录的直接子目录与对象（以 / 为分隔符汇总公共前缀）。
func (s *S3) ListDir(ctx context.Context, dir string) ([]storage.MountEntry, error) {
	prefix, err := s.dirPrefix(dir)
	if err != nil {
		return nil, err
	}
	entries := make([]storage.MountEntry, 0, 32)
	seen := map[string]struct{}{}
	for obj := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: false}) {
		if obj.Err != nil {
			return nil, mapErr(obj.Err)
		}
		rel := strings.TrimPrefix(obj.Key, prefix)
		if rel == "" {
			continue
		}
		if strings.HasSuffix(rel, "/") {
			name := strings.TrimSuffix(rel, "/")
			if i := strings.Index(name, "/"); i >= 0 {
				name = name[:i]
			}
			if name == "" {
				continue
			}
			p := name
			if dir != "" {
				p = dir + "/" + name
			}
			key := "d:" + p
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			entries = append(entries, storage.MountEntry{Name: name, Path: p, IsDir: true})
			continue
		}
		// 防御：忽略非当前层级（理论上 delimiter 已保证不含 /）。
		if strings.Contains(rel, "/") {
			continue
		}
		p := rel
		if dir != "" {
			p = dir + "/" + rel
		}
		key := "f:" + p
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		entries = append(entries, storage.MountEntry{Name: rel, Path: p, Size: obj.Size, Modified: obj.LastModified})
	}
	return entries, nil
}

// StatMount 查询挂载路径的元信息；目录允许没有占位对象（通过前缀探测）。
func (s *S3) StatMount(ctx context.Context, rel string) (*storage.MountEntry, error) {
	if rel == "" {
		return &storage.MountEntry{Path: "", IsDir: true}, nil
	}
	if err := storage.ValidateKey(rel); err != nil {
		return nil, err
	}
	name := rel
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		name = rel[i+1:]
	}
	key, err := s.fullKey(rel)
	if err != nil {
		return nil, err
	}
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err == nil {
		return &storage.MountEntry{Name: name, Path: rel, IsDir: false, Size: info.Size, Modified: info.LastModified}, nil
	}
	if !errors.Is(mapErr(err), storage.ErrNotFound) {
		return nil, mapErr(err)
	}
	exists, derr := s.dirExists(ctx, key)
	if derr != nil {
		return nil, derr
	}
	if exists {
		return &storage.MountEntry{Name: name, Path: rel, IsDir: true}, nil
	}
	return nil, storage.ErrNotFound
}

func (s *S3) dirExists(ctx context.Context, key string) (bool, error) {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for obj := range s.client.ListObjects(cctx, s.bucket, minio.ListObjectsOptions{Prefix: key + "/", Recursive: true, MaxKeys: 1}) {
		if obj.Err != nil {
			return false, mapErr(obj.Err)
		}
		return true, nil
	}
	return false, nil
}

// OpenMount 读取挂载路径对应的对象流，并返回对象大小。
func (s *S3) OpenMount(ctx context.Context, rel string) (io.ReadCloser, int64, error) {
	if rel == "" {
		return nil, 0, storage.ErrInvalidKey
	}
	key, err := s.fullKey(rel)
	if err != nil {
		return nil, 0, err
	}
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, mapErr(err)
	}
	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, 0, mapErr(err)
	}
	if strings.HasSuffix(key, "/") {
		_ = obj.Close()
		return nil, 0, storage.ErrNotFound
	}
	return obj, info.Size, nil
}

// PutMount 将文件直接写入挂载路径 rel（相对挂载前缀，保持原文件名与目录）。
func (s *S3) PutMount(ctx context.Context, rel string, r io.Reader, size int64) error {
	if rel == "" {
		return storage.ErrInvalidKey
	}
	if err := storage.ValidateKey(rel); err != nil {
		return err
	}
	return s.Put(ctx, rel, r, size)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func boolVal(v any, def bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "true" || t == "1" {
			return true
		}
		if t == "false" || t == "0" {
			return false
		}
	}
	return def
}

// 确保 http 包被引用（预签名 URL 由 SDK 以字符串返回，无需额外处理）。
var _ = http.MethodGet
