package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	pkgzip "panlite/internal/pkg/zip"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// DownloadInfo 是代理下载所需的文件、驱动与策略信息。
type DownloadInfo struct {
	File   *model.File
	Driver storage.Driver
	Policy *model.StoragePolicy
}

// DownloadURLDTO 是 GET /files/:id/download-url 的返回结构。
type DownloadURLDTO struct {
	URL      string `json:"url"`
	Mode     string `json:"mode"`
	FileName string `json:"file_name"`
	Size     int64  `json:"size"`
}

// ZipEntry 是 ZIP 打包计划中的一个条目（目录条目 File == nil）。
type ZipEntry struct {
	Name     string
	Size     int64
	Modified time.Time
	File     *model.File
	Driver   storage.Driver
}

// ZipPlan 是批量打包的预处理结果。
type ZipPlan struct {
	Entries   []ZipEntry
	TotalSize int64
	FileCount int
}

// PrepareDownload 校验所有权并解析待下载文件所在策略的存储驱动。
func (s *FileService) PrepareDownload(ctx context.Context, userID, id uint64) (*DownloadInfo, error) {
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureNode(ctx, id); err != nil {
			return nil, err
		}
	}
	f, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if f.Kind != model.FileKindFile {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持直接下载")
	}
	if f.ObjectKey == "" {
		return nil, errs.ErrFileNotFound
	}
	driver, policy, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, err
	}
	// 下载 / 预览访问更新最近访问时间（供「最近使用」使用）
	if at, touchErr := s.touchAccessed(ctx, f.ID); touchErr == nil {
		f.LastAccessedAt = &at
	}
	return &DownloadInfo{File: f, Driver: driver, Policy: policy}, nil
}

// DownloadURL 返回下载地址信息：
// 策略为 S3 direct 或 OpenList redirect 且驱动实现 Redirector 时返回短时效预签名 / raw_url；
// 其余情况返回应用代理下载地址。
func (s *FileService) DownloadURL(ctx context.Context, userID, id uint64) (*DownloadURLDTO, error) {
	info, err := s.PrepareDownload(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if info.Policy != nil && (info.Policy.TransferMode == model.TransferDirect || info.Policy.TransferMode == model.TransferRedirect) && info.File.ObjectKey != "" {
		if redirector, ok := info.Driver.(storage.Redirector); ok {
			if u, err := redirector.DownloadURL(ctx, info.File.ObjectKey); err == nil && u != "" {
				return &DownloadURLDTO{
					URL:      u,
					Mode:     info.Policy.TransferMode,
					FileName: info.File.Name,
					Size:     info.File.Size,
				}, nil
			}
		}
	}
	return &DownloadURLDTO{
		URL:      fmt.Sprintf("/api/v1/files/%d/download", info.File.ID),
		Mode:     "proxy",
		FileName: info.File.Name,
		Size:     info.File.Size,
	}, nil
}

// PrepareZip 校验并展开待打包的节点（文件夹递归其未删除子树），生成不重名的 ZIP 条目计划。
func (s *FileService) PrepareZip(ctx context.Context, userID uint64, rawIDs []uint64) (*ZipPlan, error) {
	ids := dedupeIDs(rawIDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要打包的文件或文件夹")
	}
	sources, err := s.store.Files.ListByIDsForUser(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	if len(sources) != len(ids) {
		return nil, errs.ErrFileNotFound
	}
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		for i := range sources {
			if sources[i].Kind == model.FileKindDir {
				if err := checker.EnsureSubtreeUnlocked(ctx, sources[i].ID); err != nil {
					return nil, err
				}
			} else if err := checker.EnsureNode(ctx, sources[i].ID); err != nil {
				return nil, err
			}
		}
	}

	plan := &ZipPlan{Entries: []ZipEntry{}}
	used := map[string]struct{}{}
	driverCache := map[uint64]storage.Driver{}
	getDriver := func(policyID uint64) (storage.Driver, error) {
		if d, ok := driverCache[policyID]; ok {
			return d, nil
		}
		d, _, err := s.driverForPolicy(ctx, s.store, policyID)
		if err != nil {
			return nil, err
		}
		driverCache[policyID] = d
		return d, nil
	}
	// reserve 生成 ZIP 内不重复的名称
	reserve := func(name, kind string) string {
		if _, ok := used[name]; !ok {
			used[name] = struct{}{}
			return name
		}
		for i := 1; i <= 9999; i++ {
			candidate := numberedName(name, kind, i)
			if _, ok := used[candidate]; !ok {
				used[candidate] = struct{}{}
				return candidate
			}
		}
		return name
	}

	type queueItem struct {
		node   model.File
		prefix string
	}
	for i := range sources {
		src := &sources[i]
		topName := reserve(src.Name, src.Kind)
		if src.Kind != model.FileKindDir {
			driver, err := getDriver(src.PolicyID)
			if err != nil {
				return nil, err
			}
			plan.Entries = append(plan.Entries, ZipEntry{Name: topName, Size: src.Size, Modified: src.UpdatedAt, File: src, Driver: driver})
			plan.TotalSize += src.Size
			plan.FileCount++
			continue
		}
		plan.Entries = append(plan.Entries, ZipEntry{Name: topName + "/", Modified: src.UpdatedAt})
		queue := []queueItem{{node: *src, prefix: topName}}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			children, err := s.store.Files.ListChildrenAll(ctx, userID, cur.node.ID)
			if err != nil {
				return nil, err
			}
			for j := range children {
				ch := &children[j]
				fullName := cur.prefix + "/" + ch.Name
				fullName = reserve(fullName, ch.Kind)
				if ch.Kind == model.FileKindDir {
					plan.Entries = append(plan.Entries, ZipEntry{Name: fullName + "/", Modified: ch.UpdatedAt})
					queue = append(queue, queueItem{node: *ch, prefix: fullName})
					continue
				}
				driver, err := getDriver(ch.PolicyID)
				if err != nil {
					return nil, err
				}
				plan.Entries = append(plan.Entries, ZipEntry{Name: fullName, Size: ch.Size, Modified: ch.UpdatedAt, File: ch, Driver: driver})
				plan.TotalSize += ch.Size
				plan.FileCount++
			}
		}
	}
	return plan, nil
}

// 大批量打包阈值：超过后转 tasks 异步打包并返回临时下载链接（docs/06 §7）。
const (
	zipAsyncThresholdBytes   = 512 << 20 // 512MB
	zipAsyncThresholdEntries = 2000
)

// ZipRequestResult 是 RequestZip 的决策结果：同步返回 Plan，异步返回 TaskID。
type ZipRequestResult struct {
	Plan   *ZipPlan
	Async  bool
	TaskID uint64
}

// RequestZip 决定同步流式打包还是异步任务打包。
func (s *FileService) RequestZip(ctx context.Context, userID uint64, rawIDs []uint64, forceAsync bool) (*ZipRequestResult, error) {
	ids := dedupeIDs(rawIDs)
	if len(ids) == 0 {
		return nil, validationError("请选择要打包的文件或文件夹")
	}
	enqueue := func() (*ZipRequestResult, error) {
		if s.pool == nil {
			return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "打包任务队列不可用", fmt.Errorf("task pool not initialized"))
		}
		sources, err := s.store.Files.ListByIDsForUser(ctx, userID, ids)
		if err != nil {
			return nil, err
		}
		if len(sources) != len(ids) {
			return nil, errs.ErrFileNotFound
		}
		t, err := s.pool.Enqueue(ctx, model.TaskTypeZip, map[string]any{"user_id": userID, "ids": ids}, 0)
		if err != nil {
			return nil, err
		}
		return &ZipRequestResult{Async: true, TaskID: t.ID}, nil
	}
	if forceAsync {
		return enqueue()
	}
	plan, err := s.PrepareZip(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	if s.pool != nil && (plan.TotalSize > zipAsyncThresholdBytes || len(plan.Entries) > zipAsyncThresholdEntries) {
		return enqueue()
	}
	return &ZipRequestResult{Plan: plan}, nil
}

// StreamZip 将打包计划流式写入 w（不落地大临时文件）。
func (s *FileService) StreamZip(ctx context.Context, w io.Writer, plan *ZipPlan) error {
	entries := make([]pkgzip.Entry, 0, len(plan.Entries))
	for i := range plan.Entries {
		e := plan.Entries[i]
		if e.File == nil {
			entries = append(entries, pkgzip.Entry{Name: e.Name, Modified: e.Modified})
			continue
		}
		file := e.File
		driver := e.Driver
		entries = append(entries, pkgzip.Entry{
			Name:     e.Name,
			Size:     e.Size,
			Modified: e.Modified,
			Open: func() (io.ReadCloser, error) {
				return driver.Get(ctx, file.ObjectKey)
			},
		})
	}
	return pkgzip.Write(ctx, w, entries)
}

// handleZipTask 是 zip 异步打包任务：生成临时 ZIP 归档并记录结果（路径 / 过期时间 / 所属用户）。
func (s *FileService) handleZipTask(ctx context.Context, payload json.RawMessage) (any, error) {
	var p struct {
		UserID uint64   `json:"user_id"`
		IDs    []uint64 `json:"ids"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("解析 zip 任务参数: %w", err)
	}
	if p.UserID == 0 || len(p.IDs) == 0 {
		return nil, fmt.Errorf("zip 任务参数不完整")
	}
	plan, err := s.PrepareZip(ctx, p.UserID, p.IDs)
	if err != nil {
		return nil, err
	}
	zipsDir := filepath.Join(s.tempRoot(), "zips")
	if err := os.MkdirAll(zipsDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建打包临时目录: %w", err)
	}
	tmp, err := os.CreateTemp(zipsDir, ".zip-*")
	if err != nil {
		return nil, fmt.Errorf("创建打包临时文件: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := s.StreamZip(ctx, tmp, plan); err != nil {
		cleanupTmp()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return nil, fmt.Errorf("刷盘打包文件: %w", err)
	}
	var size int64
	if info, statErr := tmp.Stat(); statErr == nil {
		size = info.Size()
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("关闭打包文件: %w", err)
	}
	finalName := strings.TrimPrefix(filepath.Base(tmpPath), ".") + ".zip"
	finalPath := filepath.Join(zipsDir, finalName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("保存打包文件: %w", err)
	}
	expires := time.Now().Add(24 * time.Hour)
	return map[string]any{
		"user_id":    p.UserID,
		"path":       finalPath,
		"size":       size,
		"expires_at": expires.Format(time.RFC3339Nano),
	}, nil
}

// TaskZipDownload 返回异步打包任务的归档文件路径（校验任务归属与有效期），供下载处理器发送。
func (s *FileService) TaskZipDownload(ctx context.Context, userID, taskID uint64) (path string, downloadName string, modtime time.Time, err error) {
	t, err := s.store.Tasks.FindByID(ctx, taskID)
	if err != nil {
		if repository.IsNotFound(err) {
			return "", "", time.Time{}, errs.ErrResourceNotFound
		}
		return "", "", time.Time{}, err
	}
	if t.Type != model.TaskTypeZip {
		return "", "", time.Time{}, errs.ErrResourceNotFound
	}
	if t.Status != model.TaskStatusDone {
		return "", "", time.Time{}, errs.New(errs.CodeInvalidParams, http.StatusConflict, "打包任务尚未完成")
	}
	if t.Result == nil || strings.TrimSpace(*t.Result) == "" {
		return "", "", time.Time{}, errs.ErrResourceNotFound
	}
	var res struct {
		UserID    uint64 `json:"user_id"`
		Path      string `json:"path"`
		Size      int64  `json:"size"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(*t.Result), &res); err != nil {
		return "", "", time.Time{}, fmt.Errorf("解析打包任务结果: %w", err)
	}
	if res.UserID != userID {
		return "", "", time.Time{}, errs.ErrResourceNotFound
	}
	if exp, parseErr := time.Parse(time.RFC3339Nano, res.ExpiresAt); parseErr != nil || time.Now().After(exp) {
		return "", "", time.Time{}, errs.ErrResourceNotFound
	}
	zipsDir, err := filepath.Abs(filepath.Join(s.tempRoot(), "zips"))
	if err != nil {
		return "", "", time.Time{}, err
	}
	absPath, err := filepath.Abs(res.Path)
	if err != nil {
		return "", "", time.Time{}, err
	}
	rel, err := filepath.Rel(zipsDir, absPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", "", time.Time{}, errs.ErrResourceNotFound
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return "", "", time.Time{}, errs.ErrResourceNotFound
	}
	return absPath, fmt.Sprintf("panlite-%d.zip", taskID), info.ModTime(), nil
}
