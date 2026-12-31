package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"sync"
	"time"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// 跨服务器传输任务（docs/04 §3.14 传输列表）：
// 挂载空间「保存到我的文件」（import）与「上传到挂载空间」（export）改为后台异步执行——
// 用户点击保存后接口立即返回任务记录，由本服务的进程内 worker 后台传输并持续记录进度，
// 前端右上角「传输列表」轮询 GET /transfers 查看进度，支持取消 / 重试 / 移除 / 清理，
// 大文件传输无需停留在页面等待（对标百度网盘传输列表）。
//
// 与 tasks 表（系统级后台任务 worker pool）分离：传输任务归属用户、带实时进度与取消语义；
// 执行核心复用 StorageService.ImportMountPath / ExportFileToMount（完整上传管线 / 配额 / 审计）。
const (
	// defaultTransferWorkers 传输 worker 数：跨服务器传输为网络 / 磁盘密集，2 个并发足够且避免挤占带宽。
	defaultTransferWorkers = 2
	// transferPollInterval 无唤醒信号时的兜底轮询间隔。
	transferPollInterval = time.Second
	// transferProgressFlushInterval 进度落库最小间隔：避免高频小写入（SQLite 单连接场景尤为重要）。
	transferProgressFlushInterval = 800 * time.Millisecond
	// transferErrorMaxLen 失败原因最大长度。
	transferErrorMaxLen = 1000
)

// TransferDTO 是传输任务对外结构。
type TransferDTO struct {
	ID         uint64 `json:"id"`
	Type       string `json:"type"` // import（下载任务）| export（上传任务）
	PolicyID   uint64 `json:"policy_id"`
	PolicyName string `json:"policy_name"`
	Name       string `json:"name"`
	// RemotePath：import 为远端源路径；export 为目标目录相对路径。
	RemotePath       string          `json:"remote_path"`
	ParentID         uint64          `json:"parent_id"`
	FileID           uint64          `json:"file_id,omitempty"`
	IsDir            bool            `json:"is_dir"`
	Conflict         string          `json:"conflict,omitempty"`
	Size             int64           `json:"size"`
	TransferredBytes int64           `json:"transferred_bytes"`
	CurrentFile      string          `json:"current_file,omitempty"`
	ImportedCount    int             `json:"imported_count"`
	SkippedCount     int             `json:"skipped_count"`
	FailedCount      int             `json:"failed_count"`
	Status           string          `json:"status"`
	Error            string          `json:"error,omitempty"`
	Result           json.RawMessage `json:"result,omitempty"`
	// 离线下载（type=offline）专属字段：来源类型、来源、进度百分比与下载器类型。
	SourceType string     `json:"source_type,omitempty"`
	Source     string     `json:"source,omitempty"`
	Progress   float64    `json:"progress,omitempty"`
	Downloader string     `json:"downloader,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// TransferListResult 是 GET /transfers 的返回：任务列表 + 各类型进行中数量（顶栏角标 / 分栏角标）。
type TransferListResult struct {
	Items         []TransferDTO `json:"items"`
	ImportActive  int64         `json:"import_active"`
	ExportActive  int64         `json:"export_active"`
	OfflineActive int64         `json:"offline_active"`
}

// TransferService 管理用户级跨服务器传输任务的入队、后台执行、进度与生命周期。
type TransferService struct {
	store    *repository.Store
	storages *StorageService
	logger   *slog.Logger
	workers  int
	// offline 离线下载服务：负责 offline 类型任务的取消 / 重试委托。
	offline *OfflineService

	wake chan struct{}

	mu              sync.Mutex
	cancels         map[uint64]context.CancelFunc
	cancelRequested map[uint64]bool
	started         bool
	cancel          context.CancelFunc
	wg              sync.WaitGroup
}

// NewTransferService 创建传输服务（workers 固定为 defaultTransferWorkers）。
func NewTransferService(store *repository.Store, storages *StorageService, logger *slog.Logger) *TransferService {
	if logger == nil {
		logger = slog.Default()
	}
	return &TransferService{
		store:           store,
		storages:        storages,
		logger:          logger,
		workers:         defaultTransferWorkers,
		wake:            make(chan struct{}, 1),
		cancels:         map[uint64]context.CancelFunc{},
		cancelRequested: map[uint64]bool{},
	}
}

// SetOfflineService 注入离线下载服务（由 Services 初始化时调用）。
func (s *TransferService) SetOfflineService(offline *OfflineService) {
	s.offline = offline
}

func (s *TransferService) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// EnqueueImport 校验远端路径与目标目录后入队「保存到我的文件」后台任务，立即返回任务记录。
// 路径非法 / 远端不存在 / 目标目录无权访问等错误在入队时同步返回；传输过程中的失败记录在任务上。
func (s *TransferService) EnqueueImport(ctx context.Context, userID, policyID uint64, rawPath string, parentID uint64, conflict string, meta RequestMeta) (*TransferDTO, error) {
	if s.storages == nil || s.storages.uploads == nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "上传服务未初始化", errors.New("upload service not configured"))
	}
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少远程路径")
	}
	conflict, err = normalizeConflict(conflict)
	if err != nil {
		return nil, err
	}
	p, browser, err := s.storages.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	info, err := browser.StatMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	// 目标目录与隐私空间门禁在入队时先行校验，避免后台执行才发现无权保存
	if _, err := s.storages.files.resolveParent(ctx, s.store, userID, parentID); err != nil {
		return nil, err
	}
	if checker, err := s.storages.files.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, parentID); err != nil {
			return nil, err
		}
	}
	now := time.Now()
	size := int64(0)
	if !info.IsDir {
		size = info.Size
	}
	t := &model.TransferTask{
		UserID:     userID,
		Type:       model.TransferTypeImport,
		PolicyID:   policyID,
		PolicyName: p.Name,
		Name:       path.Base(rel),
		RemotePath: rel,
		ParentID:   parentID,
		IsDir:      info.IsDir,
		Conflict:   conflict,
		Size:       size,
		Status:     model.TransferStatusPending,
		MetaIP:     meta.IP,
		MetaUA:     meta.UserAgent,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.store.Transfers.Create(ctx, t); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建传输任务失败", err)
	}
	s.notify()
	dto := toTransferDTO(t)
	return &dto, nil
}

// EnqueueExport 校验源文件与远端目标目录后入队「上传到挂载空间」后台任务，立即返回任务记录。
// 与同步导出语义一致：保持原文件名，目标已存在同名条目 / 目录不存在等错误在入队时同步返回。
func (s *TransferService) EnqueueExport(ctx context.Context, userID, policyID, fileID uint64, rawDir string, meta RequestMeta) (*TransferDTO, error) {
	if s.storages == nil || s.storages.files == nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "文件服务未初始化", errors.New("file service not configured"))
	}
	dir, err := normalizeMountPath(rawDir)
	if err != nil {
		return nil, err
	}
	p, browser, err := s.storages.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	if _, ok := browser.(storage.MountUploader); !ok {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该存储类型不支持上传")
	}
	dirInfo, err := browser.StatMount(ctx, dir)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, errs.New(errs.CodeFileNotFound, http.StatusNotFound, "上传目录不存在")
		}
		return nil, mountStorageError(err)
	}
	if !dirInfo.IsDir {
		return nil, validationError("上传路径不是文件夹")
	}
	file, err := s.store.Files.FindByIDForUser(ctx, userID, fileID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrFileNotFound
		}
		return nil, err
	}
	if file.Kind != model.FileKindFile {
		return nil, validationError("仅支持上传文件，文件夹不支持上传到挂载空间")
	}
	name := file.Name
	if err := validateMountFileName(name); err != nil {
		return nil, err
	}
	rel := name
	if dir != "" {
		rel = dir + "/" + name
	}
	if err := storage.ValidateKey(rel); err != nil {
		return nil, validationError("文件名或上传路径非法")
	}
	if p.MaxFileSize > 0 && file.Size > p.MaxFileSize {
		return nil, errs.New(errs.CodeFileTooLarge, http.StatusRequestEntityTooLarge,
			"文件超出该存储允许的单文件大小上限")
	}
	if _, err := browser.StatMount(ctx, rel); err == nil {
		return nil, conflictError(errs.CodeNameConflict, "目标目录已存在同名文件或文件夹，不会自动重命名或覆盖，请调整后重试")
	} else if !errors.Is(err, storage.ErrNotFound) {
		return nil, mountStorageError(err)
	}
	now := time.Now()
	t := &model.TransferTask{
		UserID:     userID,
		Type:       model.TransferTypeExport,
		PolicyID:   policyID,
		PolicyName: p.Name,
		Name:       name,
		RemotePath: dir,
		FileID:     fileID,
		Size:       file.Size,
		Status:     model.TransferStatusPending,
		MetaIP:     meta.IP,
		MetaUA:     meta.UserAgent,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.store.Transfers.Create(ctx, t); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建传输任务失败", err)
	}
	s.notify()
	dto := toTransferDTO(t)
	return &dto, nil
}

// List 返回用户的传输任务列表（最新在前）与各类型进行中数量。
func (s *TransferService) List(ctx context.Context, userID uint64, typ string, limit int) (*TransferListResult, error) {
	if typ != "" && typ != model.TransferTypeImport && typ != model.TransferTypeExport && typ != model.TransferTypeOffline {
		return nil, validationError("type 仅支持 import / export / offline")
	}
	items, err := s.store.Transfers.ListByUser(ctx, userID, typ, limit)
	if err != nil {
		return nil, err
	}
	active, err := s.store.Transfers.CountActiveByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := &TransferListResult{
		Items:         make([]TransferDTO, 0, len(items)),
		ImportActive:  active[model.TransferTypeImport],
		ExportActive:  active[model.TransferTypeExport],
		OfflineActive: active[model.TransferTypeOffline],
	}
	for i := range items {
		out.Items = append(out.Items, toTransferDTO(&items[i]))
	}
	return out, nil
}

// Get 返回单个传输任务（仅本人可见）。
func (s *TransferService) Get(ctx context.Context, userID, id uint64) (*TransferDTO, error) {
	t, err := s.getOwned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	dto := toTransferDTO(t)
	return &dto, nil
}

// Cancel 取消传输任务：排队中直接置为已取消；运行中通知 worker 中断（下一个数据块生效）。
func (s *TransferService) Cancel(ctx context.Context, userID, id uint64) error {
	t, err := s.getOwned(ctx, userID, id)
	if err != nil {
		return err
	}
	if t.Type == model.TransferTypeOffline && s.offline != nil {
		return s.offline.CancelTask(ctx, userID, id, RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA})
	}
	switch t.Status {
	case model.TransferStatusPending:
		ok, err := s.store.Transfers.CancelPending(ctx, id, time.Now())
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		// 刚好被 worker 领取：按运行中处理
		s.requestCancel(id)
		return nil
	case model.TransferStatusRunning:
		s.requestCancel(id)
		return nil
	default:
		return validationError("任务已结束，无法取消")
	}
}

// Retry 重试失败 / 已取消的任务：清空进度重新入队。
func (s *TransferService) Retry(ctx context.Context, userID, id uint64) (*TransferDTO, error) {
	t, err := s.getOwned(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if t.Type == model.TransferTypeOffline {
		if s.offline == nil {
			return nil, errs.New(errs.CodeInternal, http.StatusInternalServerError, "离线下载服务未初始化")
		}
		return s.offline.RetryTask(ctx, userID, id, RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA})
	}
	if t.Status != model.TransferStatusFailed && t.Status != model.TransferStatusCanceled {
		return nil, validationError("仅失败或已取消的任务可重试")
	}
	if err := s.store.Transfers.ResetForRetry(ctx, id, time.Now()); err != nil {
		return nil, err
	}
	s.notify()
	return s.Get(ctx, userID, id)
}

// Remove 移除已结束的任务记录（运行中 / 排队中需先取消）。
func (s *TransferService) Remove(ctx context.Context, userID, id uint64) error {
	if _, err := s.getOwned(ctx, userID, id); err != nil {
		return err
	}
	ok, err := s.store.Transfers.DeleteFinished(ctx, id, userID)
	if err != nil {
		return err
	}
	if !ok {
		return validationError("仅已结束的任务可移除，请先取消")
	}
	return nil
}

// ClearFinished 清理用户全部已结束任务记录（typ 为空时清理所有类型）。
func (s *TransferService) ClearFinished(ctx context.Context, userID uint64, typ string) (int64, error) {
	if typ != "" && typ != model.TransferTypeImport && typ != model.TransferTypeExport && typ != model.TransferTypeOffline {
		return 0, validationError("type 仅支持 import / export / offline")
	}
	return s.store.Transfers.ClearFinished(ctx, userID, typ)
}

func (s *TransferService) getOwned(ctx context.Context, userID, id uint64) (*model.TransferTask, error) {
	t, err := s.store.Transfers.FindByID(ctx, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.WithMessage(errs.ErrFileNotFound, "传输任务不存在")
		}
		return nil, err
	}
	if t.UserID != userID {
		return nil, errs.WithMessage(errs.ErrFileNotFound, "传输任务不存在")
	}
	return t, nil
}

// ---------- 后台执行 ----------

// Start 启动传输 worker（重复调用无效果）；启动时把进程退出前遗留的 running 任务重置为 pending。
func (s *TransferService) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.started = true
	s.mu.Unlock()

	if n, err := s.store.Transfers.RecoverStale(runCtx, time.Now()); err != nil {
		s.logger.Warn("恢复遗留传输任务失败", "error", err)
	} else if n > 0 {
		s.logger.Info("已将进程退出前运行中的传输任务重新入队", "count", n)
	}
	for i := 0; i < s.workers; i++ {
		s.wg.Add(1)
		go s.workerLoop(runCtx)
	}
}

// Stop 取消 worker 并等待退出（运行中任务保持 running，由下次启动恢复重新执行）。
func (s *TransferService) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.started = false
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *TransferService) workerLoop(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(transferPollInterval)
	defer ticker.Stop()
	for {
		for {
			processed, err := s.ProcessOne(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				s.logger.Warn("领取传输任务失败", "error", err)
				break
			}
			if !processed || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// ProcessOne 领取并执行一个 pending 传输任务；没有可执行任务时返回 (false, nil)。
// worker 循环与测试均通过该方法驱动，便于确定性验证。
func (s *TransferService) ProcessOne(ctx context.Context) (bool, error) {
	t, err := s.store.Transfers.ClaimNext(ctx, time.Now())
	if err != nil {
		return false, err
	}
	if t == nil {
		return false, nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.registerCancel(t.ID, cancel)
	defer func() {
		s.clearCancel(t.ID)
		cancel()
	}()

	meta := RequestMeta{IP: t.MetaIP, UserAgent: t.MetaUA}
	reporter := s.progressReporter(t.ID)
	var res *MountTransferResult
	var runErr error
	if t.Type == model.TransferTypeImport {
		res, runErr = s.storages.ImportMountPath(runCtx, t.UserID, t.PolicyID, t.RemotePath, t.ParentID, t.Conflict, meta, reporter)
	} else {
		res, runErr = s.storages.ExportFileToMount(runCtx, t.UserID, t.PolicyID, t.FileID, t.RemotePath, meta, reporter)
	}
	finished := time.Now()

	// 用户取消（运行上下文被取消而父上下文仍存活）：标记已取消，不写失败原因
	if runCtx.Err() != nil && ctx.Err() == nil {
		if err := s.store.Transfers.MarkCanceled(ctx, t.ID, finished); err != nil {
			s.logger.Warn("标记传输任务取消状态出错", "transfer_id", t.ID, "error", err)
		}
		return true, nil
	}
	if runErr != nil {
		msg := truncate(runErr.Error(), transferErrorMaxLen)
		s.logger.Warn("传输任务失败", "transfer_id", t.ID, "type", t.Type, "name", t.Name, "error", msg)
		if err := s.store.Transfers.MarkFailed(ctx, t.ID, msg, finished); err != nil {
			s.logger.Warn("标记传输任务失败状态出错", "transfer_id", t.ID, "error", err)
		}
		return true, nil
	}
	var resultJSON *string
	transferred := int64(0)
	imported, skipped, failed := 0, 0, 0
	if res != nil {
		if b, err := json.Marshal(res); err == nil {
			str := string(b)
			resultJSON = &str
		}
		transferred = res.Size
		imported, skipped, failed = res.ImportedCount, res.SkippedCount, res.FailedCount
	}
	if err := s.store.Transfers.MarkDone(ctx, t.ID, resultJSON, transferred, imported, skipped, failed, finished); err != nil {
		s.logger.Warn("标记传输任务完成状态出错", "transfer_id", t.ID, "error", err)
	}
	return true, nil
}

// progressReporter 构造节流落库的进度回调（运行中每 ≥800ms 写一次，完成时由 MarkDone 写最终值）。
func (s *TransferService) progressReporter(id uint64) MountProgressFunc {
	var last time.Time
	return func(p MountTransferProgress) {
		now := time.Now()
		if now.Sub(last) < transferProgressFlushInterval {
			return
		}
		last = now
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.store.Transfers.UpdateProgress(ctx, id, p.TotalRead, p.CurrentFile, p.Imported, p.Skipped, p.Failed, now); err != nil {
			s.logger.Warn("刷新传输进度失败", "transfer_id", id, "error", err)
		}
	}
}

func (s *TransferService) registerCancel(id uint64, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancels[id] = cancel
	if s.cancelRequested[id] {
		cancel()
		delete(s.cancelRequested, id)
	}
}

func (s *TransferService) requestCancel(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel, ok := s.cancels[id]; ok {
		cancel()
		return
	}
	// worker 刚领取尚未注册取消函数：记录请求，注册时立即生效
	s.cancelRequested[id] = true
}

func (s *TransferService) clearCancel(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cancels, id)
	delete(s.cancelRequested, id)
}

func toTransferDTO(t *model.TransferTask) TransferDTO {
	dto := TransferDTO{
		ID:               t.ID,
		Type:             t.Type,
		PolicyID:         t.PolicyID,
		PolicyName:       t.PolicyName,
		Name:             t.Name,
		RemotePath:       t.RemotePath,
		ParentID:         t.ParentID,
		FileID:           t.FileID,
		IsDir:            t.IsDir,
		Conflict:         t.Conflict,
		Size:             t.Size,
		TransferredBytes: t.TransferredBytes,
		CurrentFile:      t.CurrentFile,
		ImportedCount:    t.ImportedCount,
		SkippedCount:     t.SkippedCount,
		FailedCount:      t.FailedCount,
		Status:           t.Status,
		Error:            t.Error,
		SourceType:       t.SourceType,
		Source:           t.Source,
		Progress:         t.Progress,
		Downloader:       t.Downloader,
		CreatedAt:        t.CreatedAt,
		UpdatedAt:        t.UpdatedAt,
		StartedAt:        t.StartedAt,
		FinishedAt:       t.FinishedAt,
	}
	if t.Result != nil && *t.Result != "" {
		dto.Result = json.RawMessage(*t.Result)
	}
	return dto
}
