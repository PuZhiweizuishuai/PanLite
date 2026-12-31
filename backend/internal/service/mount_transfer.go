package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// 挂载空间 ↔「全部文件」跨服务器互传（WebDAV / S3 / OpenList 挂载通用）：
//   - 导入（Import / pull）：把挂载服务器上的文件下载到 PanLite 自己的「全部文件」VFS，
//     走完整上传管线（内容寻址 / 去重秒传 / 配额 / 单文件上限 / 缩略图 / 冲突策略 / 审计）；
//   - 导出（Export / push）：把 PanLite「全部文件」中的文件上传到挂载服务器指定目录，
//     保持原文件名与目录（不自动重命名、不覆盖同名文件），与挂载空间本地上传语义保持一致。

// MountTransferResult 是导入 / 导出结果。
type MountTransferResult struct {
	PolicyID   uint64   `json:"policy_id"`
	Direction  string   `json:"direction"` // import（远端→本机）| export（本机→远端）
	RemotePath string   `json:"remote_path"`
	Name       string   `json:"name"`
	Size       int64    `json:"size"`
	IsDir      bool     `json:"is_dir,omitempty"` // 导入远端文件夹时为 true
	File       *FileDTO `json:"file,omitempty"`   // 导入时返回新建的 VFS 文件 / 文件夹 DTO
	// 文件夹导入统计（逐文件尽力导入，单个失败不中断整个目录）
	ImportedCount int      `json:"imported_count,omitempty"`
	SkippedCount  int      `json:"skipped_count,omitempty"`
	FailedCount   int      `json:"failed_count,omitempty"`
	Errors        []string `json:"errors,omitempty"` // 失败 / 跳过原因摘要（最多 20 条）
}

// 文件夹导入保护上限：避免一次请求遍历 / 创建无限多条目。
const (
	maxImportFolderEntries = 5000
	maxImportFolderErrors  = 20
	maxImportFolderDepth   = 32
)

type folderImportStats struct {
	visited   int
	imported  int
	skipped   int
	failed    int
	totalSize int64
	errors    []string
	aborted   bool
}

func (st *folderImportStats) addError(msg string) {
	st.failed++
	if len(st.errors) < maxImportFolderErrors {
		st.errors = append(st.errors, msg)
	}
}

// SaveStreamInput 是 UploadService.SaveStream 的输入。
type SaveStreamInput struct {
	ParentID    uint64
	Name        string
	Conflict    string
	AuditAction string
	AuditExtra  map[string]any
	// Progress 可选进度回调：参数为已从输入流累计读取的字节数（用于后台传输任务实时进度）。
	Progress func(read int64)
}

// MountTransferProgress 描述一次挂载互传的实时进度（供传输列表展示）。
type MountTransferProgress struct {
	IsDir       bool   // 是否文件夹导入
	CurrentFile string // 正在传输的文件名
	CurrentRead int64  // 当前文件已传输字节
	CurrentSize int64  // 当前文件总字节（0 = 未知）
	TotalRead   int64  // 累计传输字节（文件夹 = 已完成文件累计 + 当前文件已传输）
	Imported    int    // 文件夹导入：已成功文件数
	Skipped     int    // 文件夹导入：已跳过条目数
	Failed      int    // 文件夹导入：已失败条目数
}

// MountProgressFunc 是挂载互传进度回调（nil 表示不需要进度）。
type MountProgressFunc func(MountTransferProgress)

func firstMountProgress(fns []MountProgressFunc) MountProgressFunc {
	if len(fns) > 0 {
		return fns[0]
	}
	return nil
}

// progressReader 包装输入流：每次 Read 后回调累计字节数，并感知 context 取消
// （远端 / 本地驱动不感知 ctx 时也能在下一个数据块及时中断传输）。
type progressReader struct {
	ctx  context.Context
	r    io.Reader
	read int64
	cb   func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	if n > 0 {
		p.read += int64(n)
		if p.cb != nil {
			p.cb(p.read)
		}
	}
	return n, err
}

// SaveStream 将任意输入流保存为「全部文件」中的新文件（服务端落盘，用于挂载空间导入等场景）。
// 流程：先落本地临时文件并同步计算 SHA-256 / 大小 → 解析目标存储策略并校验单文件上限与配额
// → 按内容寻址复用已有对象或写入驱动 → 事务内处理同名冲突、扣配额、建元数据。
func (u *UploadService) SaveStream(ctx context.Context, userID uint64, meta RequestMeta, r io.Reader, in SaveStreamInput) (*FileDTO, error) {
	name, err := cleanEntryName(in.Name)
	if err != nil {
		return nil, err
	}
	conflict, err := normalizeConflict(in.Conflict)
	if err != nil {
		return nil, err
	}
	parent, err := u.files.resolveParent(ctx, u.store, userID, in.ParentID)
	if err != nil {
		return nil, err
	}
	if checker, err := u.files.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, in.ParentID); err != nil {
			return nil, err
		}
	}
	user, err := u.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}

	// 1) 流式落临时文件，同时计算 SHA-256 与真实大小（支持响应未带 Content-Length 的远端）
	importsDir := filepath.Join(u.uploadTempRoot(), "imports")
	if err := os.MkdirAll(importsDir, 0o755); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建导入临时目录失败", err)
	}
	tmp, err := os.CreateTemp(importsDir, "imp-*.tmp")
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建导入临时文件失败", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	// 受全局单文件上限约束的读取，避免异常流写满临时磁盘
	var reader io.Reader = r
	var hardLimit int64
	if u.cfg != nil && u.cfg.Upload.MaxFileSizeGB > 0 {
		hardLimit = int64(u.cfg.Upload.MaxFileSizeGB) << 30
		reader = io.LimitReader(r, hardLimit+1)
	}
	if in.Progress != nil {
		reader = &progressReader{ctx: ctx, r: reader, cb: in.Progress}
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), reader)
	if copyErr != nil {
		_ = tmp.Close()
		return nil, errs.Wrap(errs.CodeInvalidParams, http.StatusBadRequest, "读取远端文件失败", copyErr)
	}
	if hardLimit > 0 && written > hardLimit {
		_ = tmp.Close()
		return nil, errs.ErrFileTooLarge
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "写入导入临时文件失败", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "写入导入临时文件失败", err)
	}
	actualSize := written
	hashHex := hex.EncodeToString(hasher.Sum(nil))

	// 读取文件头用于 MIME 嗅探
	var sample []byte
	if tf, openErr := os.Open(tmpPath); openErr == nil {
		buf := make([]byte, 512)
		n, _ := tf.Read(buf)
		if n > 0 {
			sample = buf[:n]
		}
		_ = tf.Close()
	}
	mimeType := detectMimeType(name, sample)

	// 2) 解析目标存储策略（用户默认 / 系统级存储池分配）并校验上限与配额
	policy, err := u.files.resolveUploadPolicy(ctx, user, 0, parent, actualSize)
	if err != nil {
		return nil, err
	}
	if actualSize > effectiveMaxFileSize(u.files.uploadCfg(), policy) {
		return nil, errs.ErrFileTooLarge
	}
	if err := requireQuota(ctx, u.store, userID, policy.ID, actualSize); err != nil {
		return nil, err
	}
	driver, err := u.files.drivers.ForPolicy(ctx, policy)
	if err != nil {
		return nil, err
	}

	// 3) 内容寻址：同策略已有相同 SHA-256 + 大小的物理对象时直接复用（秒传 / 去重）
	objectKey := storage.ObjectKeyWithExt(policy.ID, hashHex, storage.ExtFromFileName(name))
	reused := false
	ref, refErr := u.store.Files.FindObjectRef(ctx, policy.ID, hashHex, actualSize)
	if refErr != nil && !repository.IsNotFound(refErr) {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "查询已有对象失败", refErr)
	}
	if refErr == nil && ref.ObjectKey != "" {
		if info, statErr := driver.Stat(ctx, ref.ObjectKey); statErr == nil && info.Size == actualSize {
			objectKey = ref.ObjectKey
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用", statErr)
		}
	}
	if !reused {
		if info, statErr := driver.Stat(ctx, objectKey); statErr == nil && info.Size == actualSize {
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用", statErr)
		}
	}
	newlyPut := false
	if !reused {
		tf, openErr := os.Open(tmpPath)
		if openErr != nil {
			return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "读取导入临时文件失败", openErr)
		}
		putErr := driver.Put(ctx, objectKey, tf, actualSize)
		_ = tf.Close()
		if putErr != nil {
			return nil, errs.Wrap(errs.CodeMergeFailed, http.StatusInternalServerError, "保存文件对象失败", putErr)
		}
		newlyPut = true
	}
	thumbnailStatus := ""
	if u.files != nil && u.files.ShouldScheduleThumbnail(ctx, name, mimeType) {
		thumbnailStatus = model.ThumbnailStatusPending
	}

	// 4) 事务：同名冲突处理 + 扣配额 + 建元数据
	created := false
	var dto *FileDTO
	var auditFileID uint64
	var auditFileName string
	var auditFileSize int64
	err = u.store.Transaction(ctx, func(tx *repository.Store) error {
		finalName := name
		existing, err := tx.Files.FindChildByName(ctx, userID, in.ParentID, finalName)
		if err != nil && !repository.IsNotFound(err) {
			return err
		}
		if existing != nil {
			switch conflict {
			case ConflictSkip:
				d := toFileDTO(existing)
				dto = &d
				return nil
			case ConflictOverwrite:
				if err := u.moveToTrash(ctx, tx, userID, existing); err != nil {
					return err
				}
			default:
				finalName, err = resolveAvailableName(ctx, tx, userID, in.ParentID, finalName, model.FileKindFile, nil)
				if err != nil {
					return err
				}
			}
		}
		if err := consumeQuota(ctx, tx, userID, policy.ID, actualSize); err != nil {
			return err
		}
		now := time.Now()
		hashCopy := hashHex
		f := &model.File{
			UserID:          userID,
			PolicyID:        policy.ID,
			ParentID:        in.ParentID,
			Name:            finalName,
			Kind:            model.FileKindFile,
			Size:            actualSize,
			SHA256:          &hashCopy,
			ObjectKey:       objectKey,
			ThumbnailKey:    "",
			ThumbnailStatus: thumbnailStatus,
			MimeType:        mimeType,
			Extension:       fileExtension(finalName),
			CreatedAt:       now,
			UpdatedAt:       now,
			LastAccessedAt:  &now,
		}
		if err := tx.Files.Create(ctx, f); err != nil {
			return err
		}
		created = true
		auditFileID = f.ID
		auditFileName = finalName
		auditFileSize = actualSize
		d := toFileDTO(f)
		dto = &d
		return nil
	})
	if err != nil {
		if newlyPut {
			if refs, countErr := u.store.Files.CountObjectRefs(ctx, policy.ID, hashHex); countErr == nil && refs == 0 {
				_ = driver.Delete(ctx, []string{objectKey})
			}
		}
		return nil, err
	}
	auditAction := in.AuditAction
	if auditAction == "" {
		auditAction = "file.upload"
	}
	if created {
		details := map[string]any{"name": auditFileName, "size": auditFileSize, "sha256": hashHex, "dedup": reused}
		for k, v := range in.AuditExtra {
			details[k] = v
		}
		writeAudit(ctx, u.store, u.logger, meta, userID, auditAction, "file", auditFileID, details)
	}
	// skip 场景或重复内容无人引用时回收本次新写入的对象
	if newlyPut && !created {
		if refs, countErr := u.store.Files.CountObjectRefs(ctx, policy.ID, hashHex); countErr == nil && refs == 0 {
			_ = driver.Delete(ctx, []string{objectKey})
		}
	}
	if created && thumbnailStatus == model.ThumbnailStatusPending && dto != nil {
		u.files.ScheduleThumbnail(ctx, dto.ID)
	}
	return dto, nil
}

// ImportMountPath 把挂载空间中的远端路径（文件或文件夹）下载并保存到「全部文件」VFS
// （支持 WebDAV / S3 / OpenList 挂载）。目标目录 parentID=0 表示「全部文件」根目录；
// 文件夹递归导入并保留目录结构，conflict 支持 rename（默认）/ overwrite / skip。
// 可选 progress 回调用于后台传输任务实时上报进度。
func (s *StorageService) ImportMountPath(ctx context.Context, userID, policyID uint64, rawPath string, parentID uint64, conflict string, meta RequestMeta, progress ...MountProgressFunc) (*MountTransferResult, error) {
	reporter := firstMountProgress(progress)
	if s.uploads == nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "上传服务未初始化", errors.New("upload service not configured"))
	}
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少远程路径")
	}
	p, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	info, err := browser.StatMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	if info.IsDir {
		return s.importMountFolder(ctx, userID, policyID, p, browser, rel, parentID, conflict, meta, reporter)
	}
	name := path.Base(rel)
	var onRead func(int64)
	if reporter != nil {
		onRead = func(n int64) {
			reporter(MountTransferProgress{CurrentFile: name, CurrentRead: n, CurrentSize: info.Size, TotalRead: n})
		}
	}
	dto, err := s.importRemoteFile(ctx, userID, policyID, p, browser, rel, name, info.Size, parentID, conflict, meta, onRead)
	if err != nil {
		return nil, err
	}
	return &MountTransferResult{
		PolicyID: policyID, Direction: "import", RemotePath: rel,
		Name: dto.Name, Size: dto.Size, File: dto,
	}, nil
}

// importRemoteFile 下载单个远端文件并写入 VFS（校验单文件上限）；onRead 可选上报已读字节。
func (s *StorageService) importRemoteFile(ctx context.Context, userID, policyID uint64, p *model.StoragePolicy, browser storage.MountBrowser, remotePath, name string, sizeHint int64, parentID uint64, conflict string, meta RequestMeta, onRead func(int64)) (*FileDTO, error) {
	if p.MaxFileSize > 0 && sizeHint > p.MaxFileSize {
		return nil, errs.New(errs.CodeFileTooLarge, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("文件超出该存储允许的单文件大小上限（%d 字节）", p.MaxFileSize))
	}
	rc, _, err := browser.OpenMount(ctx, remotePath)
	if err != nil {
		return nil, mountStorageError(err)
	}
	defer func() { _ = rc.Close() }()
	return s.uploads.SaveStream(ctx, userID, meta, rc, SaveStreamInput{
		ParentID:    parentID,
		Name:        name,
		Conflict:    conflict,
		AuditAction: "file.import_mount",
		AuditExtra:  map[string]any{"policy_id": policyID, "remote_path": remotePath},
		Progress:    onRead,
	})
}

// findChild 查询 VFS 指定父目录下的同名存活条目；不存在返回 (nil, nil)。
func (s *StorageService) findChild(ctx context.Context, userID, parentID uint64, name string) (*model.File, error) {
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

// ensureImportFolder 在 VFS 指定父目录下确保导入目标文件夹存在：
//   - 同名文件夹已存在：直接复用（合并导入）；
//   - 同名文件已存在：rename → 新建带序号文件夹；overwrite → 旧文件进回收站后新建同名文件夹；
//     skip → 返回 action="skip"（整目录跳过）；
//   - 不存在：新建文件夹。
//
// 返回 (文件夹 DTO, action, error)，action 为 created / existing / skip。
func (s *StorageService) ensureImportFolder(ctx context.Context, userID uint64, meta RequestMeta, parentID uint64, name, conflict string) (*FileDTO, string, error) {
	name, err := cleanEntryName(name)
	if err != nil {
		return nil, "", err
	}
	existing, err := s.findChild(ctx, userID, parentID, name)
	if err != nil {
		return nil, "", err
	}
	if existing != nil {
		if existing.Kind == model.FileKindDir {
			// 同名文件夹：skip / overwrite 合并进既有目录（文件级再按冲突处理）；rename 新建别名目录
			if conflict != ConflictRename {
				d := toFileDTO(existing)
				return &d, "existing", nil
			}
			newName, err := resolveAvailableName(ctx, s.store, userID, parentID, name, model.FileKindDir, nil)
			if err != nil {
				return nil, "", err
			}
			name = newName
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
				newName, err := resolveAvailableName(ctx, s.store, userID, parentID, name, model.FileKindDir, nil)
				if err != nil {
					return nil, "", err
				}
				name = newName
			}
		}
	}
	folder, err := s.files.CreateFolder(ctx, userID, meta, CreateFolderInput{ParentID: parentID, Name: name})
	if err != nil {
		// 并发场景下同名文件夹已被创建：skip / overwrite 直接复用
		if errors.Is(err, errs.ErrNameConflict) {
			if conflict != ConflictRename {
				if again, ferr := s.findChild(ctx, userID, parentID, name); ferr == nil && again != nil && again.Kind == model.FileKindDir {
					d := toFileDTO(again)
					return &d, "existing", nil
				}
			}
			// 并发同名冲突且策略为 rename：再次解析可用名重试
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

// importMountFolder 递归下载远端文件夹并保留目录结构保存到 VFS。
// 顶层与内部同名条目按 conflict 处理；单个文件失败不会中断整个目录，结果中返回成功 / 跳过 / 失败计数与原因摘要。
func (s *StorageService) importMountFolder(ctx context.Context, userID, policyID uint64, p *model.StoragePolicy, browser storage.MountBrowser, rel string, parentID uint64, conflict string, meta RequestMeta, reporter MountProgressFunc) (*MountTransferResult, error) {
	conflict, err := normalizeConflict(conflict)
	if err != nil {
		return nil, err
	}
	name, err := cleanEntryName(path.Base(rel))
	if err != nil {
		return nil, validationError("远端文件夹名称非法: " + truncate(err.Error(), 120))
	}
	if _, err := s.files.resolveParent(ctx, s.store, userID, parentID); err != nil {
		return nil, err
	}
	if checker, err := s.files.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, parentID); err != nil {
			return nil, err
		}
	}
	stats := &folderImportStats{}
	rootFolder, action, err := s.ensureImportFolder(ctx, userID, meta, parentID, name, conflict)
	if err != nil {
		return nil, err
	}
	if action == "skip" {
		stats.skipped++
	} else {
		s.walkImportFolder(ctx, userID, policyID, meta, p, browser, rel, rootFolder.ID, conflict, stats, 1, reporter)
	}
	reportFolderStats(reporter, stats, "")
	return &MountTransferResult{
		PolicyID: policyID, Direction: "import", RemotePath: rel,
		Name: rootFolder.Name, Size: stats.totalSize, IsDir: true, File: rootFolder,
		ImportedCount: stats.imported, SkippedCount: stats.skipped,
		FailedCount: stats.failed, Errors: stats.errors,
	}, nil
}

// reportFolderStats 上报文件夹导入的阶段性统计（reporter 为 nil 时无操作）。
func reportFolderStats(reporter MountProgressFunc, stats *folderImportStats, current string) {
	if reporter == nil {
		return
	}
	reporter(MountTransferProgress{
		IsDir: true, CurrentFile: current, TotalRead: stats.totalSize,
		Imported: stats.imported, Skipped: stats.skipped, Failed: stats.failed,
	})
}

// walkImportFolder 递归遍历远端目录并逐项导入到 VFS targetFolderID。
func (s *StorageService) walkImportFolder(ctx context.Context, userID, policyID uint64, meta RequestMeta, p *model.StoragePolicy, browser storage.MountBrowser, relDir string, targetFolderID uint64, conflict string, stats *folderImportStats, depth int, reporter MountProgressFunc) {
	if depth > maxImportFolderDepth {
		stats.addError(fmt.Sprintf("目录层级超过 %d 层，已跳过更深内容", maxImportFolderDepth))
		return
	}
	entries, err := browser.ListDir(ctx, relDir)
	if err != nil {
		stats.addError(fmt.Sprintf("读取远端目录 %s 失败: %s", relDir, truncate(err.Error(), 120)))
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Name < entries[j].Name
	})
	for _, e := range entries {
		// 后台任务被取消 / 进程退出时及时停止遍历
		if ctx.Err() != nil {
			return
		}
		if stats.visited >= maxImportFolderEntries {
			if !stats.aborted {
				stats.aborted = true
				stats.addError(fmt.Sprintf("文件夹条目数超过 %d 上限，已停止导入剩余内容", maxImportFolderEntries))
			}
			return
		}
		stats.visited++
		remotePath := e.Path
		if remotePath == "" {
			if relDir == "" {
				remotePath = e.Name
			} else {
				remotePath = relDir + "/" + e.Name
			}
		}
		if e.IsDir {
			subName, nerr := cleanEntryName(e.Name)
			if nerr != nil {
				stats.addError(fmt.Sprintf("跳过非法文件夹名 %q: %s", e.Name, truncate(nerr.Error(), 80)))
				continue
			}
			folder, action, ferr := s.ensureImportFolder(ctx, userID, meta, targetFolderID, subName, conflict)
			if ferr != nil {
				stats.addError(fmt.Sprintf("创建文件夹 %s 失败: %s", subName, truncate(ferr.Error(), 120)))
				continue
			}
			if action == "skip" {
				stats.skipped++
				continue
			}
			s.walkImportFolder(ctx, userID, policyID, meta, p, browser, remotePath, folder.ID, conflict, stats, depth+1, reporter)
			continue
		}
		fileName, nerr := cleanEntryName(e.Name)
		if nerr != nil {
			stats.addError(fmt.Sprintf("跳过非法文件名 %q: %s", e.Name, truncate(nerr.Error(), 80)))
			continue
		}
		if p.MaxFileSize > 0 && e.Size > p.MaxFileSize {
			stats.addError(fmt.Sprintf("%s 超出该存储允许的单文件大小上限，已跳过", remotePath))
			continue
		}
		// skip 策略：同名文件已存在时直接跳过（不下载、不占用配额）
		if conflict == ConflictSkip {
			existing, ferr := s.findChild(ctx, userID, targetFolderID, fileName)
			if ferr != nil {
				stats.addError(fmt.Sprintf("检查同名文件 %s 失败: %s", remotePath, truncate(ferr.Error(), 120)))
				continue
			}
			if existing != nil {
				stats.skipped++
				reportFolderStats(reporter, stats, "")
				continue
			}
		}
		var onRead func(int64)
		if reporter != nil {
			onRead = func(n int64) {
				reporter(MountTransferProgress{
					IsDir: true, CurrentFile: fileName, CurrentRead: n, CurrentSize: e.Size,
					TotalRead: stats.totalSize + n,
					Imported:  stats.imported, Skipped: stats.skipped, Failed: stats.failed,
				})
			}
		}
		dto, ierr := s.importRemoteFile(ctx, userID, policyID, p, browser, remotePath, fileName, e.Size, targetFolderID, conflict, meta, onRead)
		if ierr != nil {
			stats.addError(fmt.Sprintf("导入 %s 失败: %s", remotePath, truncate(ierr.Error(), 140)))
			reportFolderStats(reporter, stats, "")
			continue
		}
		stats.imported++
		stats.totalSize += dto.Size
		reportFolderStats(reporter, stats, "")
	}
}

// ExportFileToMount 把「全部文件」中的文件上传到挂载空间指定目录（支持 WebDAV / S3 / OpenList 挂载）。
// 严格保持原文件名与目录：目标目录已存在同名文件 / 文件夹时拒绝并返回冲突错误（不自动重命名、不覆盖）。
// 可选 progress 回调用于后台传输任务实时上报进度。
func (s *StorageService) ExportFileToMount(ctx context.Context, userID, policyID, fileID uint64, rawDir string, meta RequestMeta, progress ...MountProgressFunc) (*MountTransferResult, error) {
	reporter := firstMountProgress(progress)
	if s.files == nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "文件服务未初始化", errors.New("file service not configured"))
	}
	dir, err := normalizeMountPath(rawDir)
	if err != nil {
		return nil, err
	}
	p, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	uploader, ok := browser.(storage.MountUploader)
	if !ok {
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
	info, err := s.files.PrepareDownload(ctx, userID, fileID)
	if err != nil {
		return nil, err
	}
	name := info.File.Name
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
	size := info.File.Size
	if p.MaxFileSize > 0 && size > p.MaxFileSize {
		return nil, errs.New(errs.CodeFileTooLarge, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("文件超出该存储允许的单文件大小上限（%d 字节）", p.MaxFileSize))
	}
	if _, err := browser.StatMount(ctx, rel); err == nil {
		return nil, conflictError(errs.CodeNameConflict, "目标目录已存在同名文件或文件夹，不会自动重命名或覆盖，请调整后重试")
	} else if !errors.Is(err, storage.ErrNotFound) {
		return nil, mountStorageError(err)
	}
	rc, err := info.Driver.Get(ctx, info.File.ObjectKey)
	if err != nil {
		if isStorageNotFound(err) {
			return nil, errs.New(errs.CodeFileNotFound, http.StatusNotFound, "文件对象不存在")
		}
		return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取本机文件失败: "+truncate(err.Error(), 200), err)
	}
	defer func() { _ = rc.Close() }()
	var reader io.Reader = rc
	if reporter != nil {
		reader = &progressReader{ctx: ctx, r: rc, cb: func(n int64) {
			reporter(MountTransferProgress{CurrentFile: name, CurrentRead: n, CurrentSize: size, TotalRead: n})
		}}
	}
	if err := uploader.PutMount(ctx, rel, reader, size); err != nil {
		if errors.Is(err, storage.ErrInvalidKey) {
			return nil, validationError("文件名或上传路径非法")
		}
		if errors.Is(err, storage.ErrSizeMismatch) {
			return nil, validationError("上传数据不完整，请重试")
		}
		return nil, errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway,
			"上传到挂载空间失败: "+truncate(err.Error(), 200), err)
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "storage.export_mount_file", "storage_policy", policyID, map[string]any{
		"file_id": fileID, "path": rel, "size": size,
	})
	return &MountTransferResult{
		PolicyID: policyID, Direction: "export", RemotePath: rel, Name: name, Size: size,
	}, nil
}
