// Package webdav 实现 WebDAV 客户端存储驱动（个人挂载空间 / WebDAV 远端存储）：
//   - 作为内容寻址后端时，把 WebDAV 服务端的挂载目录当作对象存储（对象键由服务端生成，不拼接用户路径）；
//   - 作为挂载空间时，直接浏览 / 下载 / 上传 WebDAV 服务端已有文件（MountBrowser / MountUploader）。
//
// 仅依赖标准库 net/http 实现 PROPFIND / GET / PUT / DELETE / MKCOL，零额外依赖，
// 兼容 PanLite 自身 /webdav 入口、Nginx dav、Nextcloud、坚果云等常见 WebDAV 服务。
package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"panlite/internal/storage"
	"panlite/internal/version"
)

func init() {
	storage.Register("webdav", New)
}

// DefaultUserAgent 返回未配置 user_agent 时的默认客户端标识，格式：
// Go-http-client/1.1;PanLite/{版本号}（版本号为当前运行版本的 version.Version，未注入时为 dev）。
// 在 Go 默认标识后追加项目名与版本号，便于对端识别请求来源，也避免部分服务按 UA 白名单限制访问。
func DefaultUserAgent() string {
	v := strings.TrimSpace(version.Version)
	if v == "" {
		v = "dev"
	}
	return "Go-http-client/1.1;PanLite/" + v
}

const davPropfindBody = `<?xml version="1.0" encoding="utf-8"?>` +
	`<d:propfind xmlns:d="DAV:"><d:prop>` +
	`<d:displayname/><d:getcontentlength/><d:getlastmodified/><d:resourcetype/><d:getetag/>` +
	`</d:prop></d:propfind>`

// WebDAV 是 WebDAV 客户端驱动（线程安全，可被并发请求复用）。
type WebDAV struct {
	scheme    string
	host      string
	basePath  string // base_url 自带的路径前缀（已去末尾 /，无前导 / 时为空）
	mount     string // 挂载子路径（形如 /panlite，空串表示 base_url 根）
	username  string
	password  string
	userAgent string
	client    *http.Client
}

var (
	_ storage.Driver        = (*WebDAV)(nil)
	_ storage.Tester        = (*WebDAV)(nil)
	_ storage.MountBrowser  = (*WebDAV)(nil)
	_ storage.MountUploader = (*WebDAV)(nil)
)

// New 按策略配置创建 WebDAV 驱动。
// 配置字段：base_url（含协议，如 https://host/webdav）、username、password、mount_path（或 root_path）、
// user_agent（客户端标识，可选，缺省为 DefaultUserAgent()）。
func New(cfg storage.PolicyConfig) (storage.Driver, error) {
	c := cfg.Config
	raw := strings.TrimSpace(str(c["base_url"]))
	if raw == "" {
		return nil, errors.New("WebDAV 配置缺少 base_url")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("WebDAV base_url 非法: %q", raw)
	}
	if u.User != nil {
		return nil, errors.New("WebDAV base_url 不能包含用户名或密码，请使用独立字段配置")
	}
	username := strings.TrimSpace(str(c["username"]))
	password := str(c["password"])
	if username == "" || password == "" {
		return nil, errors.New("WebDAV 配置需要 username 与 password")
	}
	mount := strings.TrimSpace(str(cfg.RootPath))
	if mount == "" {
		mount = strings.TrimSpace(str(c["mount_path"]))
	}
	if mount == "" {
		mount = strings.TrimSpace(str(c["path_prefix"]))
	}
	mount = strings.Trim(strings.TrimSpace(mount), "/")
	if mount != "" {
		mount = "/" + mount
	}
	userAgent := strings.TrimSpace(str(c["user_agent"]))
	if userAgent == "" {
		userAgent = DefaultUserAgent()
	}
	if err := validateUserAgent(userAgent); err != nil {
		return nil, err
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
	}
	return &WebDAV{
		scheme:    u.Scheme,
		host:      u.Host,
		basePath:  strings.TrimRight(u.Path, "/"),
		mount:     mount,
		username:  username,
		password:  password,
		userAgent: userAgent,
		client:    &http.Client{Transport: transport},
	}, nil
}

// validateUserAgent 校验客户端标识：长度 1–255，禁止控制字符（防止 HTTP 头注入）。
func validateUserAgent(ua string) error {
	if ua == "" || len(ua) > 255 {
		return errors.New("WebDAV 客户端标识长度需为 1–255 个字符")
	}
	for _, r := range ua {
		if r < 0x20 || r == 0x7f {
			return errors.New("WebDAV 客户端标识不能包含控制字符或换行")
		}
	}
	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// joinPath 返回挂载根下相对路径 rel 对应的服务端未转义绝对路径。
func (w *WebDAV) joinPath(rel string) (string, error) {
	if rel != "" {
		if err := storage.ValidateKey(rel); err != nil {
			return "", err
		}
	}
	p := w.basePath + w.mount
	if rel != "" {
		p += "/" + rel
	}
	if p == "" {
		p = "/"
	}
	return p, nil
}

// escapePath 对路径逐段做 URL 编码（保留 / 分隔符）。
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		if seg != "" {
			segs[i] = url.PathEscape(seg)
		}
	}
	return strings.Join(segs, "/")
}

func (w *WebDAV) requestURL(p string) string {
	return w.scheme + "://" + w.host + escapePath(p)
}

func (w *WebDAV) newRequest(ctx context.Context, method, p string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, w.requestURL(p), body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(w.username, w.password)
	req.Header.Set("User-Agent", w.userAgent)
	return req, nil
}

// davResponse 是 PROPFIND 多状态响应中的单个条目（不限定 XML 命名空间，兼容不同服务端实现）。
type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	DisplayName   string `xml:"displayname"`
	ContentLength string `xml:"getcontentlength"`
	LastModified  string `xml:"getlastmodified"`
	ResourceType  struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davEntry struct {
	Href        string
	IsDir       bool
	Size        int64
	Modified    time.Time
	DisplayName string
}

// propfind 发送 PROPFIND 请求并解析多状态响应；depth 为 0 或 1。
func (w *WebDAV) propfind(ctx context.Context, p string, depth int) ([]davEntry, error) {
	req, err := w.newRequest(ctx, "PROPFIND", p, bytes.NewReader([]byte(davPropfindBody)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", strconv.Itoa(depth))
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	// 部分服务端要求显式 Content-Length（bytes.Reader 会自动设置）
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("WebDAV 请求失败: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, storage.ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, errors.New("WebDAV 认证失败，请检查用户名与密码")
	case resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK:
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("WebDAV PROPFIND HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 WebDAV 响应: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return []davEntry{}, nil
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("解析 WebDAV 响应: %w", err)
	}
	out := make([]davEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		prop := pickProp(r.Propstats)
		var size int64
		if s := strings.TrimSpace(prop.ContentLength); s != "" {
			size, _ = strconv.ParseInt(s, 10, 64)
		}
		out = append(out, davEntry{
			Href:        r.Href,
			IsDir:       prop.ResourceType.Collection != nil,
			Size:        size,
			Modified:    parseDAVTime(prop.LastModified),
			DisplayName: strings.TrimSpace(prop.DisplayName),
		})
	}
	return out, nil
}

func pickProp(items []davPropstat) davProp {
	for _, it := range items {
		if strings.Contains(it.Status, " 200 ") {
			return it.Prop
		}
	}
	if len(items) > 0 {
		return items[0].Prop
	}
	return davProp{}
}

func parseDAVTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02T15:04:05Z", raw); err == nil {
		return t
	}
	return time.Time{}
}

// relFromRoot 将 PROPFIND 返回的 href（可能是绝对路径、完整 URL 或相对路径）
// 换算为相对挂载根目录的 POSIX 路径（不含前导 /）；不在挂载根下时返回 false。
func (w *WebDAV) relFromRoot(href string) (string, bool) {
	href = strings.TrimSpace(href)
	if href == "" {
		return "", false
	}
	p := href
	if u, err := url.Parse(href); err == nil {
		if u.Path != "" {
			p = u.Path
		} else if u.Opaque != "" {
			p = u.Opaque
		}
	}
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	clean := strings.TrimSuffix(path.Clean(p), "/")
	root := strings.TrimSuffix(path.Clean(w.basePath+w.mount), "/")
	var rel string
	switch {
	case root == "" || root == "." || root == "/":
		rel = strings.Trim(clean, "/")
	default:
		if clean == root {
			return "", true // 挂载根本身
		}
		if !strings.HasPrefix(clean, root+"/") {
			return "", false
		}
		rel = strings.TrimPrefix(clean, root+"/")
	}
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return "", true
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return rel, true
}

// listDepth 是 ListDir 的内部实现。
func (w *WebDAV) listDepth(ctx context.Context, dir string, depth int) ([]storage.MountEntry, error) {
	target, err := w.joinPath(dir)
	if err != nil {
		return nil, err
	}
	items, err := w.propfind(ctx, target, depth)
	if err != nil {
		return nil, err
	}
	entries := make([]storage.MountEntry, 0, len(items))
	seen := map[string]struct{}{}
	for _, it := range items {
		rel, ok := w.relFromRoot(it.Href)
		if !ok || rel == "" {
			continue // 条目自身或不在挂载根下
		}
		if depth == 1 {
			// 仅保留直接子项（也过滤掉服务端可能忽略 Depth: 1 时返回的深层条目）
			parent := ""
			if idx := strings.LastIndex(rel, "/"); idx >= 0 {
				parent = rel[:idx]
			}
			if parent != dir {
				continue
			}
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		name := path.Base(rel)
		if name == "." || name == "/" || name == "" {
			continue
		}
		entries = append(entries, storage.MountEntry{
			Name: name, Path: rel, IsDir: it.IsDir, Size: it.Size, Modified: it.Modified,
		})
	}
	return entries, nil
}

// ListDir 列出挂载根下 dir（空串表示根目录）的直接子目录与文件。
func (w *WebDAV) ListDir(ctx context.Context, dir string) ([]storage.MountEntry, error) {
	return w.listDepth(ctx, dir, 1)
}

// StatMount 查询挂载路径 rel 的元信息；不存在时返回 storage.ErrNotFound。
func (w *WebDAV) StatMount(ctx context.Context, rel string) (*storage.MountEntry, error) {
	target, err := w.joinPath(rel)
	if err != nil {
		return nil, err
	}
	items, err := w.propfind(ctx, target, 0)
	if err != nil {
		return nil, err
	}
	var found *davEntry
	cleanTarget := strings.TrimSuffix(path.Clean(target), "/")
	for i := range items {
		it := items[i]
		hrefPath := it.Href
		if u, err := url.Parse(strings.TrimSpace(it.Href)); err == nil && u.Path != "" {
			hrefPath = u.Path
		}
		if unescaped, err := url.PathUnescape(hrefPath); err == nil {
			hrefPath = unescaped
		}
		if strings.TrimSuffix(path.Clean(hrefPath), "/") == cleanTarget {
			found = &it
			break
		}
	}
	if found == nil {
		if len(items) == 1 {
			found = &items[0]
		} else if len(items) > 0 {
			// 服务端返回了不同 href（极少见），按目标路径取第一个条目
			found = &items[0]
		}
	}
	if found == nil {
		return nil, storage.ErrNotFound
	}
	name := ""
	if rel != "" {
		name = path.Base(rel)
	} else if found.DisplayName != "" {
		name = found.DisplayName
	}
	return &storage.MountEntry{
		Name: name, Path: rel, IsDir: found.IsDir, Size: found.Size, Modified: found.Modified,
	}, nil
}

// OpenMount 打开挂载路径 rel 对应文件的读取流并返回完整大小（若响应未带 Content-Length 则先 StatMount）。
func (w *WebDAV) OpenMount(ctx context.Context, rel string) (io.ReadCloser, int64, error) {
	if rel == "" {
		return nil, 0, storage.ErrInvalidKey
	}
	target, err := w.joinPath(rel)
	if err != nil {
		return nil, 0, err
	}
	req, err := w.newRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("WebDAV 拉取文件失败: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		_ = resp.Body.Close()
		return nil, 0, storage.ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		_ = resp.Body.Close()
		return nil, 0, errors.New("WebDAV 认证失败，请检查用户名与密码")
	case resp.StatusCode >= 400:
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("WebDAV 拉取文件 HTTP %d", resp.StatusCode)
	}
	size := resp.ContentLength
	if size < 0 {
		st, serr := w.StatMount(ctx, rel)
		if serr == nil {
			size = st.Size
		}
	}
	return resp.Body, size, nil
}

// ensureParentDir 逐级 MKCOL 确保 parent 目录存在（已存在返回 405 时忽略）。
// base_url 自带的路径前缀（如 /webdav、/remote.php/dav/files/user）由服务端维护，不尝试创建；
// 仅从 basePath 之下一级开始创建（包含 mount_path 中尚不存在的目录）。
func (w *WebDAV) ensureParentDir(ctx context.Context, fullPath string) error {
	parent := path.Dir(fullPath)
	if parent == "/" || parent == "." {
		return nil
	}
	baseSegs := 0
	for _, seg := range strings.Split(strings.Trim(w.basePath, "/"), "/") {
		if seg != "" {
			baseSegs++
		}
	}
	segs := strings.Split(strings.Trim(parent, "/"), "/")
	cur := ""
	for i, seg := range segs {
		if seg == "" {
			continue
		}
		cur += "/" + seg
		if i < baseSegs {
			continue
		}
		if err := w.mkcol(ctx, cur); err != nil {
			return err
		}
	}
	return nil
}

func (w *WebDAV) mkcol(ctx context.Context, p string) error {
	req, err := w.newRequest(ctx, "MKCOL", p, nil)
	if err != nil {
		return err
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("WebDAV 创建目录失败: %w", err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusMethodNotAllowed:
		// RFC 4918：MKCOL 目标已存在返回 405
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("WebDAV 认证失败或无写入权限")
	case http.StatusConflict:
		return fmt.Errorf("WebDAV 创建目录 %q 失败：上级目录不存在", p)
	default:
		if resp.StatusCode >= 400 {
			return fmt.Errorf("WebDAV MKCOL HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		return nil
	}
}

// putFile 将 r 写入 fullPath（PUT）；size >= 0 时设置 Content-Length。
func (w *WebDAV) putFile(ctx context.Context, fullPath string, r io.Reader, size int64) error {
	if err := w.ensureParentDir(ctx, fullPath); err != nil {
		return err
	}
	var body io.Reader = r
	if size == 0 {
		body = bytes.NewReader(nil)
	}
	req, err := w.newRequest(ctx, http.MethodPut, fullPath, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if size >= 0 {
		req.ContentLength = size
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("WebDAV 上传失败: %w", err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("WebDAV 认证失败或无写入权限")
	case resp.StatusCode == http.StatusConflict:
		return fmt.Errorf("WebDAV 上传失败：目标目录不存在（HTTP 409）")
	case resp.StatusCode >= 400:
		return fmt.Errorf("WebDAV 上传 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// PutMount 将文件写入挂载路径 rel（相对挂载根，保持原文件名与目录）。
func (w *WebDAV) PutMount(ctx context.Context, rel string, r io.Reader, size int64) error {
	if rel == "" {
		return storage.ErrInvalidKey
	}
	target, err := w.joinPath(rel)
	if err != nil {
		return err
	}
	return w.putFile(ctx, target, r, size)
}

// Put 实现 storage.Driver：将对象写入内容寻址键（挂载目录 + key）。
func (w *WebDAV) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if key == "" {
		return storage.ErrInvalidKey
	}
	target, err := w.joinPath(key)
	if err != nil {
		return err
	}
	return w.putFile(ctx, target, r, size)
}

// Get 实现 storage.Driver：按内容寻址键读取对象。
func (w *WebDAV) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if key == "" {
		return nil, storage.ErrInvalidKey
	}
	rc, _, err := w.OpenMount(ctx, key)
	return rc, err
}

// Delete 实现 storage.Driver：删除对象（不存在视为成功）。
func (w *WebDAV) Delete(ctx context.Context, keys []string) error {
	var firstErr error
	for _, key := range keys {
		target, err := w.joinPath(key)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		req, err := w.newRequest(ctx, http.MethodDelete, target, nil)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		resp, err := w.client.Do(req)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("WebDAV 删除失败: %w", err)
			}
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
			if firstErr == nil {
				firstErr = fmt.Errorf("WebDAV 删除 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
			}
		}
	}
	return firstErr
}

// Stat 实现 storage.Driver：查询对象大小与修改时间。
func (w *WebDAV) Stat(ctx context.Context, key string) (*storage.ObjectInfo, error) {
	if key == "" {
		return nil, storage.ErrInvalidKey
	}
	st, err := w.StatMount(ctx, key)
	if err != nil {
		return nil, err
	}
	if st.IsDir {
		return nil, storage.ErrNotFound
	}
	return &storage.ObjectInfo{Key: key, Size: st.Size, Modified: st.Modified}, nil
}

// Caps 能力声明：普通 WebDAV 无预签名直链 / 分片 / 服务端复制 / 重定向。
func (w *WebDAV) Caps() storage.Caps {
	return storage.Caps{}
}

// Test 连通性测试：对挂载根目录执行 PROPFIND（Depth 0），校验认证与路径可达。
func (w *WebDAV) Test(ctx context.Context) error {
	target, err := w.joinPath("")
	if err != nil {
		return err
	}
	_, err = w.propfind(ctx, target, 0)
	if errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("WebDAV 挂载路径 %q 不存在", target)
	}
	return err
}
