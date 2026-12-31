package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"panlite/internal/auth"
	"panlite/internal/model"
	"panlite/internal/offline"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

const (
	// offlinePollInterval 离线下载任务轮询间隔（查询下载器进度）。
	offlinePollInterval = 2 * time.Second
	// offlineErrorMaxLen 离线任务失败原因最大长度。
	offlineErrorMaxLen = 1000
	// offlineMaxResultErrors 文件夹导入结果中最多保留的错误摘要条数。
	offlineMaxResultErrors = 20
	// offlineMaxSourceLen 磁力链接 / HTTP 直链最大长度（与 transfer_tasks.source 列宽度匹配）。
	offlineMaxSourceLen = 2048
)

// OfflineResult 是离线下载完成并导入网盘后的任务结果（写入 transfer_tasks.result）。
type OfflineResult struct {
	Name          string   `json:"name"`
	Size          int64    `json:"size"`
	IsDir         bool     `json:"is_dir"`
	File          *FileDTO `json:"file,omitempty"`
	ImportedCount int      `json:"imported_count"`
	SkippedCount  int      `json:"skipped_count"`
	FailedCount   int      `json:"failed_count"`
	Errors        []string `json:"errors,omitempty"`
	Downloader    string   `json:"downloader"`
}

// OfflineAvailability 是离线下载可用状态（GET /offline/availability）。
type OfflineAvailability struct {
	Enabled         bool   `json:"enabled"`
	Configured      bool   `json:"configured"`
	Available       bool   `json:"available"`
	Downloader      string `json:"downloader"`
	SupportsHTTP    bool   `json:"supports_http"`
	SupportsMagnet  bool   `json:"supports_magnet"`
	SupportsTorrent bool   `json:"supports_torrent"`
}

// OfflineTestResult 是管理后台下载器连通性测试结果。
type OfflineTestResult struct {
	Downloader string `json:"downloader"`
	Version    string `json:"version"`
}

// EnqueueOfflineInput 是创建离线下载任务的输入。
type EnqueueOfflineInput struct {
	SourceType      string
	Source          string
	Torrent         []byte
	TorrentFilename string
	ParentID        uint64
	Conflict        string
}

// OfflineService 管理离线下载任务：提交到 aria2 / qBittorrent、轮询进度、完成后导入用户网盘。
// 任务记录复用 transfer_tasks（type=offline），前端在传输列表「离线下载」分栏查看进度。
type OfflineService struct {
	store    *repository.Store
	settings *SettingService
	files    *FileService
	uploads  *UploadService
	rbac     *auth.RBAC
	logger   *slog.Logger
	interval time.Duration

	wake chan struct{}

	clientMu  sync.Mutex
	clientKey string
	client    offline.Client

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewOfflineService 创建离线下载服务。
func NewOfflineService(store *repository.Store, settings *SettingService, files *FileService, uploads *UploadService, rbac *auth.RBAC, logger *slog.Logger) *OfflineService {
	if logger == nil {
		logger = slog.Default()
	}
	return &OfflineService{
		store:    store,
		settings: settings,
		files:    files,
		uploads:  uploads,
		rbac:     rbac,
		logger:   logger,
		interval: offlinePollInterval,
		wake:     make(chan struct{}, 1),
	}
}

func (s *OfflineService) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Availability 返回当前离线下载功能状态与下载器支持能力。
func (s *OfflineService) Availability(ctx context.Context) *OfflineAvailability {
	cfg := s.settings.OfflineConfig(ctx)
	configured := cfg.Validate() == nil
	enabled := s.settings.OfflineEnabled(ctx)
	return &OfflineAvailability{
		Enabled:         enabled,
		Configured:      configured,
		Available:       enabled && configured,
		Downloader:      cfg.Downloader,
		SupportsHTTP:    cfg.Supports(offline.SourceHTTP),
		SupportsMagnet:  cfg.Supports(offline.SourceMagnet),
		SupportsTorrent: cfg.Supports(offline.SourceTorrent),
	}
}

// downloaderClient 按当前（或任务指定的）下载器配置返回缓存的客户端。
func (s *OfflineService) downloaderClient(ctx context.Context, override string) (offline.Client, offline.Config, error) {
	cfg := s.settings.OfflineConfig(ctx)
	if override != "" {
		cfg.Downloader = override
		cfg.Normalize()
	}
	if err := cfg.Validate(); err != nil {
		return nil, cfg, errs.WithMessage(errs.ErrOfflineNotConfigured, "离线下载尚未配置可用下载器："+err.Error())
	}
	key := cfg.ConfigKey()
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if s.client != nil && s.clientKey == key {
		return s.client, cfg, nil
	}
	c, err := offline.NewClient(cfg)
	if err != nil {
		return nil, cfg, errs.WithMessage(errs.ErrOfflineNotConfigured, "离线下载下载器配置无效："+err.Error())
	}
	s.client = c
	s.clientKey = key
	return c, cfg, nil
}

// Test 测试当前已保存下载器配置的连通性（管理后台使用，不要求功能已开启）。
func (s *OfflineService) Test(ctx context.Context, meta RequestMeta, actorID uint64) (*OfflineTestResult, error) {
	client, cfg, err := s.downloaderClient(ctx, "")
	if err != nil {
		return nil, err
	}
	version, err := client.Test(ctx)
	if err != nil {
		msg := truncate(err.Error(), 240)
		s.logger.Warn("测试离线下载器连接失败", "downloader", cfg.Downloader, "error", err)
		return nil, errs.Wrap(errs.CodeOfflineDownloaderError, http.StatusBadGateway, "连接下载器失败："+msg, err)
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "setting.offline_test", "setting", 0, map[string]any{"downloader": cfg.Downloader, "version": version})
	return &OfflineTestResult{Downloader: cfg.Downloader, Version: version}, nil
}

// Enqueue 校验来源与目标目录后创建离线下载任务，立即返回任务记录，由后台循环提交到下载器。
func (s *OfflineService) Enqueue(ctx context.Context, userID uint64, meta RequestMeta, in EnqueueOfflineInput) (*TransferDTO, error) {
	if !s.settings.OfflineEnabled(ctx) {
		return nil, errs.ErrOfflineDisabled
	}
	clientCfg := s.settings.OfflineConfig(ctx)
	sourceType := strings.ToLower(strings.TrimSpace(in.SourceType))
	switch sourceType {
	case offline.SourceMagnet, offline.SourceHTTP, offline.SourceTorrent:
	default:
		return nil, validationError("下载来源类型仅支持 magnet / http / torrent")
	}
	if sourceType == offline.SourceHTTP && !clientCfg.Supports(offline.SourceHTTP) {
		return nil, errs.WithMessage(errs.ErrOfflineSourceUnsupported, "qBittorrent 不支持 HTTP 直链下载，请使用磁力链接或种子文件（或在管理后台改用 aria2）")
	}
	if _, _, err := s.downloaderClient(ctx, clientCfg.Downloader); err != nil {
		return nil, err
	}

	conflict, err := normalizeConflict(in.Conflict)
	if err != nil {
		return nil, err
	}
	// 目标目录与隐私空间门禁先行校验，避免下载完成后才发现无权保存
	if _, err := s.files.resolveParent(ctx, s.store, userID, in.ParentID); err != nil {
		return nil, err
	}
	if checker, err := s.files.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, in.ParentID); err != nil {
			return nil, err
		}
	}

	task := &model.TransferTask{
		UserID:     userID,
		Type:       model.TransferTypeOffline,
		SourceType: sourceType,
		ParentID:   in.ParentID,
		Conflict:   conflict,
		Status:     model.TransferStatusPending,
		MetaIP:     meta.IP,
		MetaUA:     meta.UserAgent,
	}
	switch sourceType {
	case offline.SourceMagnet:
		magnet := strings.TrimSpace(in.Source)
		if len(magnet) > offlineMaxSourceLen || !strings.HasPrefix(strings.ToLower(magnet), "magnet:?") {
			return nil, errs.WithMessage(errs.ErrOfflineSourceInvalid, "磁力链接格式不正确，应以 magnet:? 开头")
		}
		query, err := url.ParseQuery(magnet[len("magnet:?"):])
		hasXT := false
		if err == nil {
			for _, xt := range query["xt"] {
				if strings.TrimSpace(xt) != "" {
					hasXT = true
					break
				}
			}
		}
		if err != nil || !hasXT {
			return nil, errs.WithMessage(errs.ErrOfflineSourceInvalid, "磁力链接格式不正确，缺少 xt 参数")
		}
		name := offline.CleanPathPart(query.Get("dn"))
		if name == "" {
			name = "磁力链接任务"
		}
		task.Name = name
		task.Source = magnet
	case offline.SourceHTTP:
		raw := strings.TrimSpace(in.Source)
		if len(raw) > offlineMaxSourceLen {
			return nil, errs.WithMessage(errs.ErrOfflineSourceInvalid, "下载链接过长")
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, errs.WithMessage(errs.ErrOfflineSourceInvalid, "下载链接格式不正确，应为 http(s):// 开头的有效地址")
		}
		name := ""
		if unescaped, err := url.PathUnescape(u.Path); err == nil {
			name = offline.CleanPathPart(path.Base(unescaped))
		}
		if name == "" || name == "/" {
			name = "HTTP 下载任务"
		}
		task.Name = truncate(name, 200)
		task.Source = raw
	case offline.SourceTorrent:
		if len(in.Torrent) == 0 {
			return nil, validationError("请上传 .torrent 种子文件")
		}
		parsedName, err := offline.ValidateTorrent(in.Torrent)
		if err != nil {
			return nil, errs.WithMessage(errs.ErrOfflineSourceInvalid, err.Error())
		}
		filename := strings.TrimSpace(in.TorrentFilename)
		if idx := strings.LastIndexAny(filename, `/\`); idx >= 0 {
			filename = filename[idx+1:]
		}
		if len(filename) > 255 {
			filename = filename[:255]
		}
		name := parsedName
		if name == "" {
			base := strings.TrimSuffix(filename, ".torrent")
			name = offline.CleanPathPart(base)
		}
		if name == "" {
			name = "种子下载任务"
		}
		encoded := base64.StdEncoding.EncodeToString(in.Torrent)
		task.Name = truncate(name, 200)
		task.Source = filename
		task.TorrentData = &encoded
	}

	now := time.Now()
	task.CreatedAt = now
	task.UpdatedAt = now
	if err := s.store.Transfers.Create(ctx, task); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建离线下载任务失败", err)
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "offline.create", "transfer_task", task.ID, map[string]any{
		"source_type": sourceType,
		"name":        task.Name,
	})
	s.notify()
	dto := toTransferDTO(task)
	return &dto, nil
}

// CancelTask 取消离线下载任务：排队中直接取消；运行中通知下载器取消并尽力清理临时文件。
func (s *OfflineService) CancelTask(ctx context.Context, userID, id uint64, meta RequestMeta) error {
	t, err := s.store.Transfers.FindByID(ctx, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.WithMessage(errs.ErrFileNotFound, "传输任务不存在")
		}
		return err
	}
	if t.UserID != userID || t.Type != model.TransferTypeOffline {
		return errs.WithMessage(errs.ErrFileNotFound, "传输任务不存在")
	}
	switch t.Status {
	case model.TransferStatusPending:
		now := time.Now()
		ok, err := s.store.Transfers.CancelPending(ctx, id, now)
		if err != nil {
			return err
		}
		if !ok {
			// 刚好被后台领取：重新读取后按运行中处理
			latest, getErr := s.store.Transfers.FindByID(ctx, id)
			if getErr != nil {
				return getErr
			}
			t = latest
			if t.Status != model.TransferStatusRunning {
				return nil
			}
			return s.cancelRunning(ctx, t, meta)
		}
		writeAudit(ctx, s.store, s.logger, meta, userID, "offline.cancel", "transfer_task", id, map[string]any{"name": t.Name})
		return nil
	case model.TransferStatusRunning:
		return s.cancelRunning(ctx, t, meta)
	default:
		return validationError("任务已结束，无法取消")
	}
}

func (s *OfflineService) cancelRunning(ctx context.Context, t *model.TransferTask, meta RequestMeta) error {
	if t.ExternalID != "" {
		if client, _, err := s.downloaderClient(ctx, t.Downloader); err == nil {
			if cancelErr := client.Cancel(ctx, t.ExternalID); cancelErr != nil {
				s.logger.Warn("通知下载器取消离线任务失败", "task_id", t.ID, "downloader", t.Downloader, "error", cancelErr)
			}
		}
	}
	if err := s.store.Transfers.MarkCanceled(ctx, t.ID, time.Now()); err != nil {
		return err
	}
	writeAudit(ctx, s.store, s.logger, meta, t.UserID, "offline.cancel", "transfer_task", t.ID, map[string]any{"name": t.Name})
	return nil
}

// RetryTask 重试失败 / 已取消的离线任务：校验权限与开关后重置为 pending 重新提交下载器。
func (s *OfflineService) RetryTask(ctx context.Context, userID, id uint64, meta RequestMeta) (*TransferDTO, error) {
	t, err := s.store.Transfers.FindByID(ctx, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.WithMessage(errs.ErrFileNotFound, "传输任务不存在")
		}
		return nil, err
	}
	if t.UserID != userID || t.Type != model.TransferTypeOffline {
		return nil, errs.WithMessage(errs.ErrFileNotFound, "传输任务不存在")
	}
	if t.Status != model.TransferStatusFailed && t.Status != model.TransferStatusCanceled {
		return nil, validationError("仅失败或已取消的任务可重试")
	}
	if s.rbac != nil {
		allowed, err := s.rbac.Enforce(userID, "offline", "use")
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, errs.ErrNoPermission
		}
	}
	if !s.settings.OfflineEnabled(ctx) {
		return nil, errs.ErrOfflineDisabled
	}
	cfg := s.settings.OfflineConfig(ctx)
	if _, _, err := s.downloaderClient(ctx, cfg.Downloader); err != nil {
		return nil, err
	}
	if !cfg.Supports(t.SourceType) {
		return nil, errs.WithMessage(errs.ErrOfflineSourceUnsupported, "当前下载器不支持该来源类型，请先在管理后台配置 aria2")
	}
	if err := s.store.Transfers.ResetOfflineForRetry(ctx, id, time.Now()); err != nil {
		return nil, err
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "offline.retry", "transfer_task", id, map[string]any{"name": t.Name})
	s.notify()
	refreshed, err := s.store.Transfers.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	dto := toTransferDTO(refreshed)
	return &dto, nil
}

// Start 启动离线下载后台循环（重复调用无效果）；启动时把已领取但尚未提交下载器的任务重置为待提交。
func (s *OfflineService) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.started = true
	s.mu.Unlock()

	if n, err := s.store.Transfers.ResetRunningOfflineWithoutExternalID(runCtx, time.Now()); err != nil {
		s.logger.Warn("恢复遗留离线下载任务失败", "error", err)
	} else if n > 0 {
		s.logger.Info("已将未提交下载器的离线下载任务重新入队", "count", n)
	}
	s.wg.Add(1)
	go s.loop(runCtx)
}

// Stop 停止离线下载后台循环并等待退出（已提交下载器的任务保持 running，重启后继续轮询）。
func (s *OfflineService) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.started = false
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *OfflineService) loop(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		s.ProcessOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// ProcessOnce 执行一轮离线下载调度：提交待处理任务 + 轮询运行中任务（测试中可直接调用驱动）。
func (s *OfflineService) ProcessOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	s.submitPending(ctx)
	if ctx.Err() != nil {
		return
	}
	s.pollRunning(ctx)
}

func (s *OfflineService) submitPending(ctx context.Context) {
	pending, err := s.store.Transfers.ListPendingOffline(ctx, 20)
	if err != nil {
		s.logger.Warn("查询待提交离线任务失败", "error", err)
		return
	}
	for i := range pending {
		t := pending[i]
		now := time.Now()
		claimed, err := s.store.Transfers.ClaimOfflineSubmission(ctx, t.ID, now)
		if err != nil {
			s.logger.Warn("领取离线下载任务失败", "task_id", t.ID, "error", err)
			continue
		}
		if !claimed {
			continue
		}
		t.Status = model.TransferStatusRunning
		if err := s.submitTask(ctx, &t); err != nil {
			msg := truncate(err.Error(), offlineErrorMaxLen)
			s.logger.Warn("提交离线下载任务失败", "task_id", t.ID, "name", t.Name, "error", msg)
			_ = s.store.Transfers.MarkOfflineFailed(ctx, t.ID, msg, time.Now())
			writeAudit(ctx, s.store, s.logger, RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}, t.UserID, "offline.failed", "transfer_task", t.ID, map[string]any{"name": t.Name, "error": msg})
		}
	}
}

func (s *OfflineService) submitTask(ctx context.Context, t *model.TransferTask) error {
	// 二次确认任务仍处于运行态（避免与用户取消产生竞态）
	latest, err := s.store.Transfers.FindByID(ctx, t.ID)
	if err != nil {
		return err
	}
	if latest.Status != model.TransferStatusRunning {
		return nil
	}
	client, cfg, err := s.downloaderClient(ctx, "")
	if err != nil {
		return err
	}
	req := offline.AddRequest{
		SourceType:  t.SourceType,
		Source:      t.Source,
		TorrentName: t.Name,
		Tag:         fmt.Sprintf("panlite-%d", t.ID),
	}
	if t.SourceType == offline.SourceTorrent {
		if t.TorrentData == nil || *t.TorrentData == "" {
			return errors.New("缺少种子文件内容，请重新提交任务")
		}
		raw, err := base64.StdEncoding.DecodeString(*t.TorrentData)
		if err != nil {
			return fmt.Errorf("种子文件内容损坏: %w", err)
		}
		req.Torrent = raw
	}
	externalID, err := client.Add(ctx, req)
	if err != nil {
		return fmt.Errorf("提交下载任务失败：%s", truncate(err.Error(), 400))
	}
	if err := s.store.Transfers.MarkOfflineSubmitted(ctx, t.ID, externalID, cfg.Downloader, t.Name, 0, time.Now()); err != nil {
		s.logger.Warn("记录离线下载任务标识失败", "task_id", t.ID, "error", err)
	}
	return nil
}

func (s *OfflineService) pollRunning(ctx context.Context) {
	running, err := s.store.Transfers.ListRunningOffline(ctx)
	if err != nil {
		s.logger.Warn("查询运行中离线任务失败", "error", err)
		return
	}
	for i := range running {
		if ctx.Err() != nil {
			return
		}
		s.pollTask(ctx, &running[i])
	}
}

func (s *OfflineService) pollTask(ctx context.Context, t *model.TransferTask) {
	client, _, err := s.downloaderClient(ctx, t.Downloader)
	if err != nil {
		// 下载器配置缺失：无法继续追踪任务，标记失败提示用户检查配置后重试
		msg := truncate("无法连接下载器："+err.Error(), offlineErrorMaxLen)
		_ = s.store.Transfers.MarkOfflineFailed(ctx, t.ID, msg, time.Now())
		writeAudit(ctx, s.store, s.logger, RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}, t.UserID, "offline.failed", "transfer_task", t.ID, map[string]any{"name": t.Name, "error": msg})
		return
	}
	st, err := client.Status(ctx, t.ExternalID)
	if err != nil {
		if errors.Is(err, offline.ErrTaskNotFound) {
			msg := "下载器中的任务已被移除（下载器可能已重启或任务记录被清理），请重试"
			_ = s.store.Transfers.MarkOfflineFailed(ctx, t.ID, msg, time.Now())
			writeAudit(ctx, s.store, s.logger, RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}, t.UserID, "offline.failed", "transfer_task", t.ID, map[string]any{"name": t.Name, "error": msg})
			return
		}
		// 网络抖动等临时错误：保留运行状态，下一轮继续查询
		s.logger.Warn("查询离线下载进度失败", "task_id", t.ID, "downloader", t.Downloader, "error", err)
		return
	}
	now := time.Now()
	switch st.State {
	case offline.StateQueued, offline.StateDownloading:
		name := st.Name
		if name == "" {
			name = t.Name
		}
		if err := s.store.Transfers.UpdateOfflineProgress(ctx, t.ID, st.Progress, st.Completed, st.Size, st.CurrentFile, name, now); err != nil {
			s.logger.Warn("刷新离线下载进度失败", "task_id", t.ID, "error", err)
		}
	case offline.StateError:
		msg := strings.TrimSpace(st.Error)
		if msg == "" {
			msg = "下载失败"
		}
		msg = truncate(msg, offlineErrorMaxLen)
		_ = s.store.Transfers.MarkOfflineFailed(ctx, t.ID, msg, now)
		writeAudit(ctx, s.store, s.logger, RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}, t.UserID, "offline.failed", "transfer_task", t.ID, map[string]any{"name": t.Name, "error": msg})
	case offline.StateCompleted:
		s.finishTask(ctx, t, st, now)
	}
}

func (s *OfflineService) finishTask(ctx context.Context, t *model.TransferTask, st *offline.Status, now time.Time) {
	name := st.Name
	if name == "" {
		name = t.Name
	}
	size := st.Size
	if size < 0 {
		size = 0
	}
	if err := s.store.Transfers.UpdateOfflineProgress(ctx, t.ID, 100, size, size, "正在导入到网盘...", name, now); err != nil {
		s.logger.Warn("更新离线任务导入状态失败", "task_id", t.ID, "error", err)
	}
	res, importErr := s.importResult(ctx, t, st, name)
	meta := RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}
	if importErr != nil {
		msg := truncate("导入网盘失败："+importErr.Error(), offlineErrorMaxLen)
		s.logger.Warn("离线下载导入网盘失败", "task_id", t.ID, "name", name, "error", importErr)
		_ = s.store.Transfers.MarkOfflineFailed(ctx, t.ID, msg, time.Now())
		writeAudit(ctx, s.store, s.logger, meta, t.UserID, "offline.failed", "transfer_task", t.ID, map[string]any{"name": name, "error": msg})
		return
	}
	if res.ImportedCount == 0 && res.FailedCount > 0 && res.SkippedCount == 0 {
		msg := "导入网盘失败"
		if len(res.Errors) > 0 {
			msg += "：" + res.Errors[0]
		}
		msg = truncate(msg, offlineErrorMaxLen)
		_ = s.store.Transfers.MarkOfflineFailed(ctx, t.ID, msg, time.Now())
		writeAudit(ctx, s.store, s.logger, meta, t.UserID, "offline.failed", "transfer_task", t.ID, map[string]any{"name": name, "error": msg})
		return
	}
	resultJSON := ""
	if b, err := json.Marshal(res); err == nil {
		resultJSON = string(b)
	}
	var resultPtr *string
	if resultJSON != "" {
		resultPtr = &resultJSON
	}
	doneAt := time.Now()
	if err := s.store.Transfers.MarkOfflineDone(ctx, t.ID, resultPtr, size, size, res.ImportedCount, res.SkippedCount, res.FailedCount, doneAt); err != nil {
		s.logger.Warn("标记离线任务完成失败", "task_id", t.ID, "error", err)
	}
	writeAudit(ctx, s.store, s.logger, meta, t.UserID, "offline.complete", "transfer_task", t.ID, map[string]any{
		"name":     name,
		"size":     size,
		"imported": res.ImportedCount,
		"skipped":  res.SkippedCount,
		"failed":   res.FailedCount,
	})
	// 导入成功后清理下载器记录与下载临时文件（失败不影响已导入的网盘文件）
	cleanupOfflineLocalFiles(st)
	if client, _, err := s.downloaderClient(ctx, t.Downloader); err == nil {
		if err := client.Cleanup(ctx, t.ExternalID); err != nil {
			s.logger.Warn("清理下载器任务失败", "task_id", t.ID, "error", err)
		}
	}
}

// importResult 把下载器完成后的本地文件导入用户「全部文件」。
// 单文件直接保存；多文件任务（种子目录）创建根文件夹并按相对路径还原目录结构。
func (s *OfflineService) importResult(ctx context.Context, t *model.TransferTask, st *offline.Status, fallbackName string) (*OfflineResult, error) {
	if len(st.Files) == 0 {
		return nil, errors.New("下载器未返回可导入的文件")
	}
	meta := RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}
	res := &OfflineResult{
		Name:       fallbackName,
		IsDir:      st.IsDir,
		Downloader: t.Downloader,
	}
	if !st.IsDir {
		f := st.Files[0]
		filePath := filepath.FromSlash(normalizeSlashPath(f.Path))
		name := strings.TrimSpace(f.RelPath)
		if name == "" {
			name = fallbackName
		}
		if name == "" {
			name = path.Base(normalizeSlashPath(f.Path))
		}
		info, err := os.Stat(filePath)
		if err != nil {
			return nil, fmt.Errorf("下载文件不存在或无法访问: %w", err)
		}
		if info.IsDir() {
			return nil, errors.New("下载源不是普通文件")
		}
		fh, err := os.Open(filePath)
		if err != nil {
			return nil, fmt.Errorf("打开下载文件失败: %w", err)
		}
		dto, saveErr := s.uploads.SaveStream(ctx, t.UserID, meta, fh, SaveStreamInput{
			ParentID:    t.ParentID,
			Name:        name,
			Conflict:    t.Conflict,
			AuditAction: "file.offline_import",
			AuditExtra: map[string]any{
				"offline_task_id": t.ID,
				"source_type":     t.SourceType,
			},
		})
		_ = fh.Close()
		if saveErr != nil {
			return nil, saveErr
		}
		res.File = dto
		res.Name = dto.Name
		res.Size = dto.Size
		res.ImportedCount = 1
		return res, nil
	}

	conflict, err := normalizeConflict(t.Conflict)
	if err != nil {
		return nil, err
	}
	rootName := strings.TrimSpace(fallbackName)
	if cleaned, err := cleanEntryName(rootName); err == nil {
		rootName = cleaned
	} else {
		rootName = "离线下载"
	}
	rootFolder, action, err := s.ensureOfflineFolder(ctx, t.UserID, meta, t.ParentID, rootName, conflict)
	if err != nil {
		return nil, err
	}
	res.File = rootFolder
	res.Name = rootFolder.Name
	if action == "skip" {
		res.SkippedCount = 1
		return res, nil
	}
	folderCache := map[string]uint64{"": rootFolder.ID}
	files := append([]offline.FileEntry(nil), st.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	for _, f := range files {
		rel := offline.CleanRelPath(f.RelPath)
		if rel == "" {
			res.FailedCount++
			addOfflineResultError(res, fmt.Sprintf("跳过非法文件路径 %q", f.RelPath))
			continue
		}
		dirRel := path.Dir(rel)
		if dirRel == "." {
			dirRel = ""
		}
		fileName, nameErr := cleanEntryName(path.Base(rel))
		if nameErr != nil {
			res.FailedCount++
			addOfflineResultError(res, fmt.Sprintf("跳过非法文件名 %s: %s", rel, truncate(nameErr.Error(), 80)))
			continue
		}
		dirID, dirErr := s.ensureOfflineSubdir(ctx, t.UserID, meta, rootFolder.ID, folderCache, dirRel, conflict)
		if dirErr != nil {
			res.FailedCount++
			addOfflineResultError(res, fmt.Sprintf("创建文件夹 %s 失败: %s", dirRel, truncate(dirErr.Error(), 120)))
			continue
		}
		if conflict == ConflictSkip {
			if existing, findErr := s.findOfflineChild(ctx, t.UserID, dirID, fileName); findErr == nil && existing != nil {
				res.SkippedCount++
				continue
			}
		}
		filePath := filepath.FromSlash(normalizeSlashPath(f.Path))
		fh, openErr := os.Open(filePath)
		if openErr != nil {
			res.FailedCount++
			addOfflineResultError(res, fmt.Sprintf("打开文件 %s 失败: %s", rel, truncate(openErr.Error(), 120)))
			continue
		}
		dto, saveErr := s.uploads.SaveStream(ctx, t.UserID, meta, fh, SaveStreamInput{
			ParentID:    dirID,
			Name:        fileName,
			Conflict:    conflict,
			AuditAction: "file.offline_import",
			AuditExtra: map[string]any{
				"offline_task_id": t.ID,
				"source_type":     t.SourceType,
			},
		})
		_ = fh.Close()
		if saveErr != nil {
			res.FailedCount++
			addOfflineResultError(res, fmt.Sprintf("导入 %s 失败: %s", rel, truncate(saveErr.Error(), 120)))
			continue
		}
		res.ImportedCount++
		res.Size += dto.Size
	}
	return res, nil
}

func addOfflineResultError(res *OfflineResult, msg string) {
	if len(res.Errors) >= offlineMaxResultErrors {
		return
	}
	res.Errors = append(res.Errors, msg)
}

func (s *OfflineService) findOfflineChild(ctx context.Context, userID, parentID uint64, name string) (*model.File, error) {
	item, err := s.store.Files.FindChildByName(ctx, userID, parentID, name)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if item == nil || item.ID == 0 {
		return nil, nil
	}
	return item, nil
}

// ensureOfflineFolder 在目标目录下确保离线下载根文件夹存在（语义与挂载导入保持一致）。
func (s *OfflineService) ensureOfflineFolder(ctx context.Context, userID uint64, meta RequestMeta, parentID uint64, name, conflict string) (*FileDTO, string, error) {
	name, err := cleanEntryName(name)
	if err != nil {
		return nil, "", err
	}
	existing, err := s.findOfflineChild(ctx, userID, parentID, name)
	if err != nil {
		return nil, "", err
	}
	if existing != nil {
		if existing.Kind == model.FileKindDir {
			if conflict != ConflictRename {
				d := toFileDTO(existing)
				return &d, "existing", nil
			}
			name, err = resolveAvailableName(ctx, s.store, userID, parentID, name, model.FileKindDir, nil)
			if err != nil {
				return nil, "", err
			}
		} else {
			switch conflict {
			case ConflictSkip:
				d := toFileDTO(existing)
				return &d, "skip", nil
			case ConflictOverwrite:
				if err := s.store.Transaction(ctx, func(tx *repository.Store) error {
					return s.uploads.moveToTrash(ctx, tx, userID, existing)
				}); err != nil {
					return nil, "", err
				}
			default:
				name, err = resolveAvailableName(ctx, s.store, userID, parentID, name, model.FileKindDir, nil)
				if err != nil {
					return nil, "", err
				}
			}
		}
	}
	folder, err := s.files.CreateFolder(ctx, userID, meta, CreateFolderInput{ParentID: parentID, Name: name})
	if err != nil {
		if errors.Is(err, errs.ErrNameConflict) {
			if conflict != ConflictRename {
				if again, ferr := s.findOfflineChild(ctx, userID, parentID, name); ferr == nil && again != nil && again.Kind == model.FileKindDir {
					d := toFileDTO(again)
					return &d, "existing", nil
				}
			}
			if conflict == ConflictRename {
				if alt, rerr := resolveAvailableName(ctx, s.store, userID, parentID, name, model.FileKindDir, nil); rerr == nil {
					if f2, cerr := s.files.CreateFolder(ctx, userID, meta, CreateFolderInput{ParentID: parentID, Name: alt}); cerr == nil {
						return f2, "created", nil
					}
				}
			}
		}
		return nil, "", err
	}
	return folder, "created", nil
}

// ensureOfflineSubdir 按相对目录逐级确保子文件夹存在（按 dirRel 缓存结果）。
func (s *OfflineService) ensureOfflineSubdir(ctx context.Context, userID uint64, meta RequestMeta, rootID uint64, cache map[string]uint64, dirRel, conflict string) (uint64, error) {
	if dirRel == "" || dirRel == "." {
		return rootID, nil
	}
	if id, ok := cache[dirRel]; ok {
		return id, nil
	}
	parts := strings.Split(dirRel, "/")
	current := rootID
	prefix := ""
	for _, part := range parts {
		cleanPart, err := cleanEntryName(part)
		if err != nil {
			return 0, err
		}
		if prefix == "" {
			prefix = cleanPart
		} else {
			prefix = prefix + "/" + cleanPart
		}
		if id, ok := cache[prefix]; ok {
			current = id
			continue
		}
		existing, err := s.findOfflineChild(ctx, userID, current, cleanPart)
		if err != nil {
			return 0, err
		}
		if existing != nil {
			if existing.Kind == model.FileKindDir {
				cache[prefix] = existing.ID
				current = existing.ID
				continue
			}
			if conflict == ConflictSkip {
				return 0, errors.New("同名文件已存在")
			}
			if conflict == ConflictOverwrite {
				if err := s.store.Transaction(ctx, func(tx *repository.Store) error {
					return s.uploads.moveToTrash(ctx, tx, userID, existing)
				}); err != nil {
					return 0, err
				}
			} else {
				alt, altErr := resolveAvailableName(ctx, s.store, userID, current, cleanPart, model.FileKindDir, nil)
				if altErr != nil {
					return 0, altErr
				}
				cleanPart = alt
			}
		}
		folder, err := s.files.CreateFolder(ctx, userID, meta, CreateFolderInput{ParentID: current, Name: cleanPart})
		if err != nil {
			if errors.Is(err, errs.ErrNameConflict) {
				if again, ferr := s.findOfflineChild(ctx, userID, current, cleanPart); ferr == nil && again != nil && again.Kind == model.FileKindDir {
					cache[prefix] = again.ID
					current = again.ID
					continue
				}
			}
			return 0, err
		}
		cache[prefix] = folder.ID
		current = folder.ID
	}
	return current, nil
}

func normalizeSlashPath(p string) string {
	return strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
}

// cleanupOfflineLocalFiles 在导入成功后尽力删除下载器产生的本地临时文件（仅限任务文件路径范围内）。
func cleanupOfflineLocalFiles(st *offline.Status) {
	if st == nil || len(st.Files) == 0 {
		return
	}
	if st.IsDir && st.RootPath != "" {
		root := normalizeSlashPath(st.RootPath)
		dirs := map[string]struct{}{}
		for _, f := range st.Files {
			np := normalizeSlashPath(f.Path)
			if !strings.HasPrefix(np, root+"/") {
				continue
			}
			_ = os.Remove(filepath.FromSlash(np))
			d := path.Dir(np)
			for strings.HasPrefix(d, root) && d != "." && d != "/" {
				dirs[d] = struct{}{}
				if d == root {
					break
				}
				next := path.Dir(d)
				if next == d {
					break
				}
				d = next
			}
		}
		ordered := make([]string, 0, len(dirs))
		for d := range dirs {
			ordered = append(ordered, d)
		}
		sort.Slice(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
		for _, d := range ordered {
			_ = os.Remove(filepath.FromSlash(d))
		}
		return
	}
	for _, f := range st.Files {
		_ = os.Remove(filepath.FromSlash(normalizeSlashPath(f.Path)))
	}
}
