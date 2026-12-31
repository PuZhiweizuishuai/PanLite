package offline

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type qbClient struct {
	baseURL  string
	username string
	password string
	dir      string
	http     *http.Client
	mu       sync.Mutex
	loggedIn bool
}

func newQBittorrentClient(cfg Config) *qbClient {
	jar, _ := cookiejar.New(nil)
	return &qbClient{
		baseURL:  strings.TrimRight(cfg.QBittorrentURL, "/"),
		username: cfg.QBittorrentUsername,
		password: cfg.QBittorrentPassword,
		dir:      cfg.DownloadDir,
		http:     &http.Client{Timeout: 25 * time.Second, Jar: jar},
	}
}

func (c *qbClient) login(ctx context.Context) error {
	form := url.Values{}
	form.Set("username", c.username)
	form.Set("password", c.password)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("构造 qBittorrent 登录请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.baseURL+"/")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("连接 qBittorrent 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	text := strings.TrimSpace(string(body))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("qBittorrent 登录失败（HTTP %d）", resp.StatusCode)
	}
	if !strings.HasPrefix(text, "Ok") {
		if text == "" || strings.Contains(strings.ToLower(text), "fail") {
			return errors.New("qBittorrent 登录失败，请检查用户名和密码")
		}
		return fmt.Errorf("qBittorrent 登录失败: %s", truncateText(text, 120))
	}
	return nil
}

// do 发起 API 请求；未登录时自动登录，遇到 403 会话失效时重新登录并重试一次。
func (c *qbClient) do(ctx context.Context, method, apiPath, contentType string, body []byte) (int, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedIn {
		if err := c.login(ctx); err != nil {
			return 0, nil, err
		}
		c.loggedIn = true
	}
	status, data, err := c.rawRequest(ctx, method, apiPath, contentType, body)
	if err == nil && status == http.StatusForbidden {
		c.loggedIn = false
		if loginErr := c.login(ctx); loginErr != nil {
			return 0, nil, loginErr
		}
		c.loggedIn = true
		status, data, err = c.rawRequest(ctx, method, apiPath, contentType, body)
	}
	return status, data, err
}

func (c *qbClient) rawRequest(ctx context.Context, method, apiPath, contentType string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+apiPath, reader)
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Referer", c.baseURL+"/")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("请求 qBittorrent 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("读取 qBittorrent 响应失败: %w", err)
	}
	return resp.StatusCode, data, nil
}

func (c *qbClient) Test(ctx context.Context) (string, error) {
	status, data, err := c.do(ctx, http.MethodGet, "/api/v2/app/version", "", nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("qBittorrent 返回 HTTP %d", status)
	}
	version := strings.TrimSpace(string(data))
	if version == "" {
		version = "qBittorrent"
	}
	return version, nil
}

func (c *qbClient) Add(ctx context.Context, req AddRequest) (string, error) {
	if req.SourceType == SourceHTTP {
		return "", errors.New("qBittorrent 不支持 HTTP 直链下载，请使用磁力链接或种子文件，或在管理后台改用 aria2")
	}
	if req.SourceType != SourceMagnet && req.SourceType != SourceTorrent {
		return "", fmt.Errorf("不支持的下载来源类型: %s", req.SourceType)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if c.dir != "" {
		_ = mw.WriteField("savepath", c.dir)
		_ = mw.WriteField("autoTMM", "false")
	}
	if req.Tag != "" {
		_ = mw.WriteField("tags", req.Tag)
	}
	if req.SourceType == SourceTorrent {
		filename := req.TorrentName
		if filename == "" {
			filename = "upload.torrent"
		}
		if !strings.HasSuffix(strings.ToLower(filename), ".torrent") {
			filename += ".torrent"
		}
		fw, err := mw.CreateFormFile("torrents", filename)
		if err != nil {
			return "", err
		}
		if _, err := fw.Write(req.Torrent); err != nil {
			return "", err
		}
	} else {
		_ = mw.WriteField("urls", req.Source)
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	status, data, err := c.do(ctx, http.MethodPost, "/api/v2/torrents/add", mw.FormDataContentType(), buf.Bytes())
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(data))
	if status != http.StatusOK || !strings.HasPrefix(text, "Ok") {
		if text == "" {
			text = fmt.Sprintf("HTTP %d", status)
		}
		return "", fmt.Errorf("qBittorrent 添加任务失败: %s", truncateText(text, 160))
	}

	// qBittorrent 添加接口不返回 hash，通过本次任务的唯一 tag 回查。
	if req.Tag != "" {
		for attempt := 0; attempt < 4; attempt++ {
			h, found, err := c.findHashByTag(ctx, req.Tag)
			if err == nil && found {
				return h, nil
			}
			if attempt < 3 {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(120 * time.Millisecond):
				}
			}
		}
	}
	if req.SourceType == SourceMagnet {
		if h := magnetInfoHash(req.Source); h != "" {
			return h, nil
		}
	}
	return "", errors.New("qBittorrent 已接受任务，但无法获取任务标识（hash）")
}

func (c *qbClient) findHashByTag(ctx context.Context, tag string) (string, bool, error) {
	status, data, err := c.do(ctx, http.MethodGet, "/api/v2/torrents/info?tag="+url.QueryEscape(tag), "", nil)
	if err != nil {
		return "", false, err
	}
	if status != http.StatusOK {
		return "", false, fmt.Errorf("qBittorrent 查询任务失败（HTTP %d）", status)
	}
	var list []struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return "", false, fmt.Errorf("解析 qBittorrent 任务列表失败: %w", err)
	}
	if len(list) == 0 || list[0].Hash == "" {
		return "", false, nil
	}
	return list[0].Hash, true, nil
}

type qbTorrentInfo struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	TotalSize   int64   `json:"total_size"`
	State       string  `json:"state"`
	SavePath    string  `json:"save_path"`
	ContentPath string  `json:"content_path"`
	AmountLeft  int64   `json:"amount_left"`
	Downloaded  int64   `json:"downloaded"`
}

type qbTorrentFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (c *qbClient) Status(ctx context.Context, id string) (*Status, error) {
	status, data, err := c.do(ctx, http.MethodGet, "/api/v2/torrents/info?hashes="+url.QueryEscape(id), "", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("qBittorrent 查询任务失败（HTTP %d）", status)
	}
	var list []qbTorrentInfo
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("解析 qBittorrent 任务信息失败: %w", err)
	}
	if len(list) == 0 {
		return nil, ErrTaskNotFound
	}
	info := list[0]
	out := &Status{Name: cleanTorrentPathPart(info.Name)}
	size := info.Size
	if size <= 0 {
		size = info.TotalSize
	}
	out.Size = size
	completed := size - info.AmountLeft
	if completed < 0 {
		completed = 0
	}
	if completed > size && size > 0 {
		completed = size
	}
	out.Completed = completed
	out.Progress = clampProgress(info.Progress * 100)

	switch info.State {
	case "error":
		out.State = StateError
		out.Error = "下载出错，请检查种子或下载源"
	case "missingFiles":
		out.State = StateError
		out.Error = "下载文件缺失"
	case "uploading", "stalledUP", "queuedUP", "forcedUP", "pausedUP", "checkingUP", "moving":
		if out.Progress >= 99.9 || info.Progress >= 1 {
			out.State = StateCompleted
		} else {
			out.State = StateDownloading
		}
	case "downloading", "metaDL", "forcedDL", "stalledDL", "queuedDL", "pausedDL", "checkingDL", "allocating", "checkingResumeData", "forcedMetaDL":
		if info.Progress >= 1 {
			out.State = StateCompleted
		} else if info.State == "queuedDL" {
			out.State = StateQueued
		} else {
			out.State = StateDownloading
		}
	default:
		if info.Progress >= 1 {
			out.State = StateCompleted
		} else {
			out.State = StateDownloading
		}
	}
	if out.State == StateCompleted {
		out.State = StateCompleted
		out.Progress = 100
		if out.Size > 0 {
			out.Completed = out.Size
		}
	}
	out.CurrentFile = out.Name

	if out.State != StateCompleted {
		return out, nil
	}

	// 下载完成后获取文件列表以确定待导入的本地路径。
	fStatus, fData, err := c.do(ctx, http.MethodGet, "/api/v2/torrents/files?hash="+url.QueryEscape(id), "", nil)
	if err != nil {
		return nil, err
	}
	if fStatus != http.StatusOK {
		return nil, fmt.Errorf("qBittorrent 查询任务文件失败（HTTP %d）", fStatus)
	}
	var rawFiles []qbTorrentFile
	if err := json.Unmarshal(fData, &rawFiles); err != nil {
		return nil, fmt.Errorf("解析 qBittorrent 文件列表失败: %w", err)
	}
	torrentName := out.Name
	if torrentName == "" {
		torrentName = "离线下载"
	}
	savePath := normalizeSlash(info.SavePath)
	contentPath := normalizeSlash(info.ContentPath)

	cleanFiles := make([]qbTorrentFile, 0, len(rawFiles))
	for _, f := range rawFiles {
		if strings.TrimSpace(f.Name) == "" {
			continue
		}
		cleanFiles = append(cleanFiles, f)
	}
	sort.Slice(cleanFiles, func(i, j int) bool { return cleanFiles[i].Name < cleanFiles[j].Name })

	isMulti := len(cleanFiles) > 1 || (len(cleanFiles) == 1 && strings.Contains(normalizeSlash(cleanFiles[0].Name), "/") && cleanTorrentPathPart(cleanFiles[0].Name) != cleanFiles[0].Name)
	if !isMulti && len(cleanFiles) > 0 {
		filePath := contentPath
		if filePath == "" {
			base := cleanRelPath(cleanFiles[0].Name)
			if base == "" {
				base = torrentName
			}
			filePath = joinSlash(savePath, base)
		}
		fileSize := cleanFiles[0].Size
		if fileSize == 0 && out.Size > 0 {
			fileSize = out.Size
		}
		out.IsDir = false
		out.Name = torrentName
		out.Files = []FileEntry{{
			Path:    filePath,
			RelPath: path.Base(filePath),
			Size:    fileSize,
		}}
		return out, nil
	}

	root := contentPath
	if root == "" {
		root = joinSlash(savePath, torrentName)
	}
	out.IsDir = true
	out.RootPath = root
	out.Name = torrentName
	for _, f := range cleanFiles {
		rel := normalizeSlash(f.Name)
		rel = strings.TrimPrefix(rel, torrentName+"/")
		rel = cleanRelPath(rel)
		if rel == "" {
			continue
		}
		out.Files = append(out.Files, FileEntry{
			Path:    joinSlash(root, rel),
			RelPath: rel,
			Size:    f.Size,
		})
	}
	return out, nil
}

func (c *qbClient) deleteTorrent(ctx context.Context, id string, deleteFiles bool) error {
	form := url.Values{}
	form.Set("hashes", id)
	form.Set("deleteFiles", strconv.FormatBool(deleteFiles))
	status, data, err := c.do(ctx, http.MethodPost, "/api/v2/torrents/delete", "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return ErrTaskNotFound
	}
	if status != http.StatusOK {
		return fmt.Errorf("qBittorrent 删除任务失败（HTTP %d）: %s", status, truncateText(string(data), 160))
	}
	return nil
}

func (c *qbClient) Cancel(ctx context.Context, id string) error {
	if err := c.deleteTorrent(ctx, id, true); err != nil && !errors.Is(err, ErrTaskNotFound) {
		return err
	}
	return nil
}

func (c *qbClient) Cleanup(ctx context.Context, id string) error {
	// 删除种子任务记录与下载临时文件；失败不影响已完成导入的网盘文件。
	if err := c.deleteTorrent(ctx, id, true); err != nil && !errors.Is(err, ErrTaskNotFound) {
		return err
	}
	return nil
}

// magnetInfoHash 从磁力链接中提取 btih info hash（hex 40 位或 base32 32 位）。
func magnetInfoHash(magnet string) string {
	idx := strings.Index(strings.ToLower(magnet), "magnet:?")
	if idx < 0 {
		return ""
	}
	query, err := url.ParseQuery(magnet[idx+len("magnet:?"):])
	if err != nil {
		return ""
	}
	for _, xt := range query["xt"] {
		lower := strings.ToLower(strings.TrimSpace(xt))
		if !strings.HasPrefix(lower, "urn:btih:") {
			continue
		}
		raw := lower[len("urn:btih:"):]
		if len(raw) == 40 {
			if _, err := hex.DecodeString(raw); err == nil {
				return raw
			}
		}
		if len(raw) == 32 {
			if decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(raw)); err == nil && len(decoded) == 20 {
				return hex.EncodeToString(decoded)
			}
		}
	}
	return ""
}
