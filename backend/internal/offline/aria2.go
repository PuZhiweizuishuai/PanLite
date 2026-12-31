package offline

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

type aria2Client struct {
	rpcURL string
	secret string
	dir    string
	http   *http.Client
}

func newAria2Client(cfg Config) *aria2Client {
	return &aria2Client{
		rpcURL: cfg.Aria2RPCURL,
		secret: cfg.Aria2Secret,
		dir:    cfg.DownloadDir,
		http:   &http.Client{Timeout: 20 * time.Second},
	}
}

type aria2RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type aria2Response struct {
	Result json.RawMessage `json:"result"`
	Error  *aria2RPCError  `json:"error"`
}

func (c *aria2Client) call(ctx context.Context, method string, params []any, out any) error {
	if c.secret != "" {
		params = append([]any{"token:" + c.secret}, params...)
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "panlite",
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.rpcURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("构造 aria2 请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("连接 aria2 RPC 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("读取 aria2 响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("aria2 RPC 返回 HTTP %d: %s", resp.StatusCode, truncateText(string(body), 200))
	}
	var rpcResp aria2Response
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return fmt.Errorf("aria2 响应不是合法 JSON: %w", err)
	}
	if rpcResp.Error != nil {
		msg := rpcResp.Error.Message
		if msg == "" {
			msg = fmt.Sprintf("错误码 %d", rpcResp.Error.Code)
		}
		if rpcResp.Error.Code == 1 && strings.Contains(strings.ToLower(msg), "not found") {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, msg)
		}
		return fmt.Errorf("aria2 RPC 错误: %s", msg)
	}
	if out != nil && len(rpcResp.Result) > 0 {
		if err := json.Unmarshal(rpcResp.Result, out); err != nil {
			return fmt.Errorf("解析 aria2 结果失败: %w", err)
		}
	}
	return nil
}

func (c *aria2Client) Test(ctx context.Context) (string, error) {
	var res struct {
		Version string `json:"version"`
	}
	if err := c.call(ctx, "aria2.getVersion", []any{}, &res); err != nil {
		return "", err
	}
	if res.Version == "" {
		return "aria2", nil
	}
	return res.Version, nil
}

func (c *aria2Client) options() map[string]string {
	opts := map[string]string{}
	if c.dir != "" {
		opts["dir"] = c.dir
	}
	return opts
}

func (c *aria2Client) Add(ctx context.Context, req AddRequest) (string, error) {
	var gid string
	switch req.SourceType {
	case SourceMagnet, SourceHTTP:
		if err := c.call(ctx, "aria2.addUri", []any{[]string{req.Source}, c.options()}, &gid); err != nil {
			return "", err
		}
	case SourceTorrent:
		encoded := base64.StdEncoding.EncodeToString(req.Torrent)
		if err := c.call(ctx, "aria2.addTorrent", []any{encoded, []string{}, c.options()}, &gid); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("不支持的下载来源类型: %s", req.SourceType)
	}
	if gid == "" {
		return "", errors.New("aria2 未返回任务 GID")
	}
	return gid, nil
}

type aria2File struct {
	Path            string `json:"path"`
	Length          string `json:"length"`
	CompletedLength string `json:"completedLength"`
	Selected        string `json:"selected"`
}

type aria2StatusResult struct {
	GID             string      `json:"gid"`
	Status          string      `json:"status"`
	TotalLength     string      `json:"totalLength"`
	CompletedLength string      `json:"completedLength"`
	Dir             string      `json:"dir"`
	ErrorCode       string      `json:"errorCode"`
	ErrorMessage    string      `json:"errorMessage"`
	Files           []aria2File `json:"files"`
	Bittorrent      *struct {
		Info struct {
			Name string `json:"name"`
		} `json:"info"`
	} `json:"bittorrent"`
}

func (c *aria2Client) Status(ctx context.Context, id string) (*Status, error) {
	var raw aria2StatusResult
	keys := []string{"gid", "status", "totalLength", "completedLength", "dir", "files", "bittorrent", "errorCode", "errorMessage"}
	if err := c.call(ctx, "aria2.tellStatus", []any{id, keys}, &raw); err != nil {
		return nil, err
	}
	return convertAria2Status(&raw), nil
}

func convertAria2Status(raw *aria2StatusResult) *Status {
	out := &Status{}
	total := parseInt64(raw.TotalLength)
	completed := parseInt64(raw.CompletedLength)
	out.Size = total
	out.Completed = completed
	if total > 0 {
		out.Progress = clampProgress(float64(completed) / float64(total) * 100)
	}
	dir := normalizeSlash(raw.Dir)

	var files []aria2File
	for _, f := range raw.Files {
		if f.Selected == "false" {
			continue
		}
		if strings.TrimSpace(f.Path) == "" {
			continue
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	btName := ""
	if raw.Bittorrent != nil {
		btName = cleanTorrentPathPart(raw.Bittorrent.Info.Name)
	}
	switch {
	case btName != "" && len(files) == 1 && normalizeSlash(files[0].Path) == joinSlash(dir, btName):
		out.Name = btName
		out.IsDir = false
		out.Files = []FileEntry{{
			Path:    files[0].Path,
			RelPath: btName,
			Size:    parseInt64(files[0].Length),
		}}
	case btName != "" && len(files) > 0:
		root := joinSlash(dir, btName)
		out.Name = btName
		out.IsDir = true
		out.RootPath = root
		for _, f := range files {
			np := normalizeSlash(f.Path)
			rel := strings.TrimPrefix(np, root+"/")
			if rel == np {
				rel = path.Base(np)
			}
			rel = cleanRelPath(rel)
			if rel == "" {
				continue
			}
			out.Files = append(out.Files, FileEntry{
				Path:    f.Path,
				RelPath: rel,
				Size:    parseInt64(f.Length),
			})
		}
	case len(files) > 0:
		np := normalizeSlash(files[0].Path)
		name := path.Base(np)
		out.Name = name
		out.IsDir = false
		out.Files = []FileEntry{{
			Path:    files[0].Path,
			RelPath: name,
			Size:    parseInt64(files[0].Length),
		}}
		if out.Size == 0 {
			out.Size = parseInt64(files[0].Length)
		}
		if out.Progress == 0 && total > 0 && completed > 0 {
			out.Progress = clampProgress(float64(completed) / float64(total) * 100)
		}
	}

	if out.IsDir {
		out.CurrentFile = findAria2CurrentFile(files)
	} else if len(out.Files) > 0 {
		out.CurrentFile = out.Files[0].RelPath
	} else if raw.Bittorrent != nil && raw.Bittorrent.Info.Name != "" {
		out.Name = btName
	}

	switch raw.Status {
	case "complete":
		out.State = StateCompleted
		out.Progress = 100
		if out.Size > 0 {
			out.Completed = out.Size
		}
	case "error":
		out.State = StateError
		msg := strings.TrimSpace(raw.ErrorMessage)
		if msg == "" {
			msg = aria2ErrorText(raw.ErrorCode)
		}
		out.Error = msg
	case "removed":
		out.State = StateError
		out.Error = "任务已被下载器移除"
	case "waiting":
		out.State = StateQueued
	case "active", "paused":
		out.State = StateDownloading
	default:
		out.State = StateDownloading
	}
	return out
}

func findAria2CurrentFile(files []aria2File) string {
	for _, f := range files {
		if parseInt64(f.CompletedLength) < parseInt64(f.Length) {
			return path.Base(normalizeSlash(f.Path))
		}
	}
	if len(files) > 0 {
		return path.Base(normalizeSlash(files[0].Path))
	}
	return ""
}

func (c *aria2Client) Cancel(ctx context.Context, id string) error {
	if err := c.call(ctx, "aria2.forceRemove", []any{id}, nil); err != nil && !errors.Is(err, ErrTaskNotFound) {
		return err
	}
	_ = c.call(ctx, "aria2.removeDownloadResult", []any{id}, nil)
	return nil
}

func (c *aria2Client) Cleanup(ctx context.Context, id string) error {
	// aria2 的记录清理不删除文件，下载临时文件由上层导入成功后在本机删除。
	_ = c.call(ctx, "aria2.removeDownloadResult", []any{id}, nil)
	return nil
}

func aria2ErrorText(code string) string {
	switch strings.TrimSpace(code) {
	case "1":
		return "发生未知错误"
	case "2":
		return "下载超时"
	case "3":
		return "资源不存在"
	case "4":
		return "资源不存在（达到最大尝试次数）"
	case "5":
		return "下载速度过慢，任务被中止"
	case "6":
		return "网络异常"
	case "7":
		return "存在未完成的下载"
	case "8":
		return "服务器不支持断点续传"
	case "9":
		return "磁盘空间不足"
	case "10":
		return "分片长度不匹配"
	case "11":
		return "已有相同文件正在下载"
	case "12":
		return "已有相同种子任务"
	case "13":
		return "目标文件已存在"
	case "14":
		return "文件重命名失败"
	case "15":
		return "无法打开已有文件"
	case "16":
		return "无法创建新文件"
	case "17":
		return "文件读写错误"
	case "18":
		return "无法创建目录"
	case "19":
		return "域名解析失败"
	case "20":
		return "无法解析 Metalink 文件"
	case "21":
		return "FTP 命令执行失败"
	case "22":
		return "HTTP 响应头异常"
	case "23":
		return "重定向次数过多"
	case "24":
		return "HTTP 认证失败"
	case "25":
		return "无法解析种子文件"
	case "26":
		return "种子文件损坏或缺少 info"
	case "27":
		return "磁力链接格式错误"
	case "28":
		return "下载参数错误"
	case "29":
		return "远程服务器无法处理请求"
	case "30":
		return "JSON-RPC 解析错误"
	case "32":
		return "文件校验失败"
	default:
		if code == "" {
			return "下载失败"
		}
		return "下载失败（错误码 " + code + "）"
	}
}

func parseInt64(v string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func clampProgress(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func joinSlash(dir, name string) string {
	dir = strings.TrimRight(normalizeSlash(dir), "/")
	if dir == "" {
		return normalizeSlash(name)
	}
	return normalizeSlash(dir + "/" + name)
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
