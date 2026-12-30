// Package openlist 实现 OpenList 远程存储驱动（docs/06 §5）：
// 把 OpenList 挂载目录当作对象存储后端，对象键仍为内容寻址键，物理文件落在 mount_path 下。
package openlist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"panlite/internal/storage"
)

func init() {
	storage.Register("openlist", New)
}

// OpenList 是 OpenList API 存储驱动。
type OpenList struct {
	baseURL   string
	mount     string
	token     string // 静态永久 token（可选）
	username  string
	password  string
	client    *http.Client
	mu        sync.Mutex
	authToken string
	dirs      map[string]struct{}
}

var (
	_ storage.Driver        = (*OpenList)(nil)
	_ storage.Copier        = (*OpenList)(nil)
	_ storage.Redirector    = (*OpenList)(nil)
	_ storage.Tester        = (*OpenList)(nil)
	_ storage.MountBrowser  = (*OpenList)(nil)
	_ storage.MountUploader = (*OpenList)(nil)
)

// New 按策略配置创建 OpenList 驱动。
// 配置字段：base_url, token, username, password, mount_path（或 root_path）。
func New(cfg storage.PolicyConfig) (storage.Driver, error) {
	c := cfg.Config
	base := strings.TrimRight(strings.TrimSpace(str(c["base_url"])), "/")
	if base == "" {
		return nil, errors.New("OpenList 配置缺少 base_url")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("OpenList base_url 非法: %q", base)
	}
	mount := strings.TrimSpace(str(cfg.RootPath))
	if mount == "" {
		mount = strings.TrimSpace(str(c["mount_path"]))
	}
	if mount == "" {
		mount = strings.TrimSpace(str(c["path_prefix"]))
	}
	mount = "/" + strings.Trim(mount, "/")
	if mount == "/" {
		mount = ""
	}
	token := strings.TrimSpace(str(c["token"]))
	username := strings.TrimSpace(str(c["username"]))
	password := str(c["password"])
	if token == "" && (username == "" || password == "") {
		return nil, errors.New("OpenList 配置需要 token 或 username + password")
	}
	return &OpenList{
		baseURL: base, mount: mount, token: token, username: username, password: password,
		client: &http.Client{Timeout: 0}, dirs: map[string]struct{}{},
	}, nil
}

func (o *OpenList) fullPath(key string) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	return o.mount + "/" + key, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

type apiEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// ensureToken 返回可用认证 token（静态 token 优先；否则账号密码登录并缓存）。
func (o *OpenList) ensureToken(ctx context.Context, forceRefresh bool) (string, error) {
	if o.token != "" {
		return o.token, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.authToken != "" && !forceRefresh {
		return o.authToken, nil
	}
	body, _ := json.Marshal(map[string]string{"username": o.username, "password": o.password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/api/auth/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("OpenList 登录请求失败: %w", err)
	}
	defer resp.Body.Close()
	var env apiEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return "", fmt.Errorf("解析 OpenList 登录响应: %w", err)
	}
	if env.Code != 200 {
		return "", fmt.Errorf("OpenList 登录失败(code=%d): %s", env.Code, env.Message)
	}
	var data struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || data.Token == "" {
		return "", errors.New("OpenList 登录响应缺少 token")
	}
	o.authToken = data.Token
	return o.authToken, nil
}

// call 调用 OpenList API（401 自动重登重试一次）。
func (o *OpenList) call(ctx context.Context, method, apiPath string, payload any, out any) error {
	var bodyBytes []byte
	if payload != nil {
		var err error
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := o.ensureToken(ctx, attempt > 0)
		if err != nil {
			return err
		}
		var body io.Reader
		if bodyBytes != nil {
			body = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, o.baseURL+apiPath, body)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", token)
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := o.client.Do(req)
		if err != nil {
			return fmt.Errorf("OpenList 请求失败: %w", err)
		}
		if resp.StatusCode == http.StatusUnauthorized && o.token == "" && attempt == 0 {
			_ = resp.Body.Close()
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return errors.New("OpenList 认证失败")
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("OpenList HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var env apiEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return fmt.Errorf("解析 OpenList 响应: %w", err)
		}
		if env.Code != 200 {
			if isNotFoundMessage(env.Message) {
				return storage.ErrNotFound
			}
			return fmt.Errorf("OpenList API 错误(code=%d): %s", env.Code, env.Message)
		}
		if out != nil && len(env.Data) > 0 {
			if err := json.Unmarshal(env.Data, out); err != nil {
				return fmt.Errorf("解析 OpenList 数据: %w", err)
			}
		}
		return nil
	}
	return errors.New("OpenList 认证失败")
}

func isNotFoundMessage(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not exist") || strings.Contains(m, "not found") || strings.Contains(m, "no such")
}

// ensureParentDir 递归确保对象父目录存在（哈希分片目录）。
func (o *OpenList) ensureParentDir(ctx context.Context, full string) error {
	parent := path.Dir(full)
	if parent == "/" || parent == "." {
		return nil
	}
	o.mu.Lock()
	_, ok := o.dirs[parent]
	o.mu.Unlock()
	if ok {
		return nil
	}
	segments := strings.Split(strings.Trim(parent, "/"), "/")
	cur := ""
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		base := cur
		if base == "" {
			base = "/"
		}
		next := cur + "/" + seg
		o.mu.Lock()
		_, done := o.dirs[next]
		o.mu.Unlock()
		if done {
			cur = next
			continue
		}
		// 已存在目录 mkdir 可能报错，忽略失败继续尝试；真正失败在后续 Put 时暴露
		_ = o.call(ctx, http.MethodPost, "/api/fs/mkdir", map[string]string{"path": base, "name": seg}, nil)
		o.mu.Lock()
		o.dirs[next] = struct{}{}
		o.mu.Unlock()
		cur = next
	}
	return nil
}

// Put 上传对象：PUT /api/fs/put，Header File-Path 为 URL 编码完整路径。
func (o *OpenList) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	full, err := o.fullPath(key)
	if err != nil {
		return err
	}
	if err := o.ensureParentDir(ctx, full); err != nil {
		return err
	}
	// 小文件先读入内存以便失败重试；大文件直接流式发送
	var body io.Reader = r
	var data []byte
	if size >= 0 && size <= 8<<20 {
		data, err = io.ReadAll(io.LimitReader(r, size+1))
		if err != nil {
			return fmt.Errorf("读取上传数据: %w", err)
		}
		if int64(len(data)) != size {
			return fmt.Errorf("%w: 期望 %d 字节，实际 %d 字节", storage.ErrSizeMismatch, size, len(data))
		}
		body = bytes.NewReader(data)
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := o.ensureToken(ctx, attempt > 0)
		if err != nil {
			return err
		}
		if attempt > 0 && data != nil {
			body = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, o.baseURL+"/api/fs/put", body)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", token)
		req.Header.Set("File-Path", url.PathEscape(full))
		req.Header.Set("Content-Type", "application/octet-stream")
		if size >= 0 {
			req.ContentLength = size
			req.Header.Set("Content-Length", strconv.FormatInt(size, 10))
		}
		resp, err := o.client.Do(req)
		if err != nil {
			return fmt.Errorf("OpenList 上传失败: %w", err)
		}
		if resp.StatusCode == http.StatusUnauthorized && o.token == "" && attempt == 0 {
			_ = resp.Body.Close()
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			return errors.New("OpenList 认证失败")
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("OpenList 上传 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var env apiEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return fmt.Errorf("解析 OpenList 上传响应: %w", err)
		}
		if env.Code != 200 {
			return fmt.Errorf("OpenList 上传失败(code=%d): %s", env.Code, env.Message)
		}
		return nil
	}
	return errors.New("OpenList 认证失败")
}

type fileInfo struct {
	RawURL   string `json:"raw_url"`
	Sign     string `json:"sign"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	IsDir    bool   `json:"is_dir"`
}

func (o *OpenList) getInfo(ctx context.Context, full string) (*fileInfo, error) {
	var data fileInfo
	if err := o.call(ctx, http.MethodPost, "/api/fs/get", map[string]string{"path": full}, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (o *OpenList) rawURL(info *fileInfo) string {
	raw := strings.TrimSpace(info.RawURL)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "/") {
		raw = o.baseURL + raw
	}
	if info.Sign != "" && !strings.Contains(raw, "sign=") {
		sep := "?"
		if strings.Contains(raw, "?") {
			sep = "&"
		}
		raw += sep + "sign=" + url.QueryEscape(info.Sign)
	}
	return raw
}

// Get 通过 fs/get 获取 raw_url 并拉取文件流。
func (o *OpenList) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	full, err := o.fullPath(key)
	if err != nil {
		return nil, err
	}
	info, err := o.getInfo(ctx, full)
	if err != nil {
		return nil, err
	}
	if info.IsDir {
		return nil, storage.ErrNotFound
	}
	raw := o.rawURL(info)
	if raw == "" {
		return nil, errors.New("OpenList 未返回 raw_url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenList 拉取文件失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, storage.ErrNotFound
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("OpenList 拉取文件 HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// Delete 删除对象（引用归零时）。
func (o *OpenList) Delete(ctx context.Context, keys []string) error {
	var firstErr error
	for _, key := range keys {
		full, err := o.fullPath(key)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		dir := path.Dir(full)
		name := path.Base(full)
		if err := o.call(ctx, http.MethodPost, "/api/fs/remove", map[string]any{"dir": dir, "names": []string{name}}, nil); err != nil && !errors.Is(err, storage.ErrNotFound) {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Stat 查询对象大小与修改时间。
func (o *OpenList) Stat(ctx context.Context, key string) (*storage.ObjectInfo, error) {
	full, err := o.fullPath(key)
	if err != nil {
		return nil, err
	}
	info, err := o.getInfo(ctx, full)
	if err != nil {
		return nil, err
	}
	if info.IsDir {
		return nil, storage.ErrNotFound
	}
	mod := time.Time{}
	if info.Modified != "" {
		if t, err := time.Parse(time.RFC3339, info.Modified); err == nil {
			mod = t
		} else if t, err := time.Parse("2006-01-02T15:04:05.999999999Z07:00", info.Modified); err == nil {
			mod = t
		}
	}
	return &storage.ObjectInfo{Key: key, Size: info.Size, Modified: mod}, nil
}

// Caps OpenList 能力：下载重定向 / 服务端复制；无客户端分片直传。
func (o *OpenList) Caps() storage.Caps {
	return storage.Caps{DirectLink: false, Multipart: false, ServerCopy: true, Redirect: true}
}

// Copy 服务端复制：同名目标走 fs/copy，不同名流式复制。
func (o *OpenList) Copy(ctx context.Context, srcKey, dstKey string) error {
	src, err := o.fullPath(srcKey)
	if err != nil {
		return err
	}
	dst, err := o.fullPath(dstKey)
	if err != nil {
		return err
	}
	if path.Base(src) == path.Base(dst) {
		return o.call(ctx, http.MethodPost, "/api/fs/copy", map[string]any{
			"src_dir": path.Dir(src), "dst_dir": path.Dir(dst), "names": []string{path.Base(src)},
		}, nil)
	}
	// 目标名称不同（如内容寻址键扩展名差异）：退化为流式 Get → Put
	rc, err := o.Get(ctx, srcKey)
	if err != nil {
		return err
	}
	defer rc.Close()
	info, err := o.Stat(ctx, srcKey)
	if err != nil {
		return err
	}
	return o.Put(ctx, dstKey, rc, info.Size)
}

// DownloadURL 返回 raw_url + sign（短时效，302 重定向）。
func (o *OpenList) DownloadURL(ctx context.Context, key string) (string, error) {
	full, err := o.fullPath(key)
	if err != nil {
		return "", err
	}
	info, err := o.getInfo(ctx, full)
	if err != nil {
		return "", err
	}
	raw := o.rawURL(info)
	if raw == "" {
		return "", errors.New("OpenList 未返回 raw_url")
	}
	return raw, nil
}

// Test 连通性测试：认证并列出挂载目录。
func (o *OpenList) Test(ctx context.Context) error {
	mount := o.mount
	if mount == "" {
		mount = "/"
	}
	payload := map[string]any{"path": mount, "page": 1, "per_page": 1}
	if err := o.call(ctx, http.MethodPost, "/api/fs/list", payload, nil); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("OpenList 挂载路径 %q 不存在", mount)
		}
		return err
	}
	return nil
}

// mountPath 将挂载空间相对路径映射为 OpenList 绝对路径（空串表示挂载根目录）。
func (o *OpenList) mountPath(rel string) (string, error) {
	if rel == "" {
		if o.mount == "" {
			return "/", nil
		}
		return o.mount, nil
	}
	if err := storage.ValidateKey(rel); err != nil {
		return "", err
	}
	return o.mount + "/" + rel, nil
}

func parseOpenListTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02T15:04:05.999999999Z07:00", raw); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02 15:04:05", raw); err == nil {
		return t
	}
	return time.Time{}
}

type openListListEntry struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"is_dir"`
	Modified string `json:"modified"`
}

type openListListData struct {
	Content []openListListEntry `json:"content"`
	Total   int                 `json:"total"`
}

// ListDir 通过 OpenList /api/fs/list 分页拉取目录下的全部直接子项。
func (o *OpenList) ListDir(ctx context.Context, dir string) ([]storage.MountEntry, error) {
	full, err := o.mountPath(dir)
	if err != nil {
		return nil, err
	}
	const perPage = 500
	const maxEntries = 5000
	entries := make([]storage.MountEntry, 0, 64)
	seen := map[string]struct{}{}
	for page := 1; page <= 50 && len(entries) < maxEntries; page++ {
		var data openListListData
		payload := map[string]any{"path": full, "page": page, "per_page": perPage, "refresh": false}
		if err := o.call(ctx, http.MethodPost, "/api/fs/list", payload, &data); err != nil {
			return nil, err
		}
		added := 0
		for _, item := range data.Content {
			name := strings.TrimSpace(item.Name)
			if name == "" || name == "." || name == ".." {
				continue
			}
			rel := name
			if dir != "" {
				rel = dir + "/" + name
			}
			if _, ok := seen[rel]; ok {
				continue
			}
			seen[rel] = struct{}{}
			added++
			entries = append(entries, storage.MountEntry{
				Name: name, Path: rel, IsDir: item.IsDir, Size: item.Size, Modified: parseOpenListTime(item.Modified),
			})
			if len(entries) >= maxEntries {
				break
			}
		}
		// 兼容不支持分页、每次重复返回第一页的实现：本页没有新增条目时立即结束。
		if added == 0 || len(data.Content) < perPage {
			break
		}
		if data.Total > 0 && len(entries) >= data.Total {
			break
		}
	}
	return entries, nil
}

// StatMount 查询挂载路径元信息（/api/fs/get）。
func (o *OpenList) StatMount(ctx context.Context, rel string) (*storage.MountEntry, error) {
	if rel == "" {
		full, err := o.mountPath("")
		if err != nil {
			return nil, err
		}
		info, err := o.getInfo(ctx, full)
		if err != nil {
			return nil, err
		}
		if !info.IsDir {
			return nil, storage.ErrNotFound
		}
		return &storage.MountEntry{Path: "", IsDir: true, Modified: parseOpenListTime(info.Modified)}, nil
	}
	if err := storage.ValidateKey(rel); err != nil {
		return nil, err
	}
	full, err := o.mountPath(rel)
	if err != nil {
		return nil, err
	}
	info, err := o.getInfo(ctx, full)
	if err != nil {
		return nil, err
	}
	return &storage.MountEntry{
		Name: path.Base(rel), Path: rel, IsDir: info.IsDir, Size: info.Size, Modified: parseOpenListTime(info.Modified),
	}, nil
}

// PutMount 将文件直接写入挂载路径 rel（相对挂载根目录，保持原文件名与目录）。
func (o *OpenList) PutMount(ctx context.Context, rel string, r io.Reader, size int64) error {
	if rel == "" {
		return storage.ErrInvalidKey
	}
	if err := storage.ValidateKey(rel); err != nil {
		return err
	}
	return o.Put(ctx, rel, r, size)
}

// OpenMount 通过 /api/fs/get 获取 raw_url 并拉取既有文件流（只读）。
func (o *OpenList) OpenMount(ctx context.Context, rel string) (io.ReadCloser, int64, error) {
	if rel == "" {
		return nil, 0, storage.ErrInvalidKey
	}
	full, err := o.mountPath(rel)
	if err != nil {
		return nil, 0, err
	}
	info, err := o.getInfo(ctx, full)
	if err != nil {
		return nil, 0, err
	}
	if info.IsDir {
		return nil, 0, storage.ErrNotFound
	}
	raw := o.rawURL(info)
	if raw == "" {
		return nil, 0, errors.New("OpenList 未返回 raw_url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("OpenList 拉取文件失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, 0, storage.ErrNotFound
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("OpenList 拉取文件 HTTP %d", resp.StatusCode)
	}
	return resp.Body, info.Size, nil
}
