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
	File       *FileDTO `json:"file,omitempty"` // 导入时返回新建的 VFS 文件 DTO
}

// SaveStreamInput 是 UploadService.SaveStream 的输入。
type SaveStreamInput struct {
	ParentID    uint64
	Name        string
	Conflict    string
	AuditAction string
	AuditExtra  map[string]any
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

// ImportMountFile 把挂载空间中的远端文件下载并保存到「全部文件」VFS（支持 WebDAV / S3 / OpenList 挂载）。
// 目标目录 parentID=0 表示「全部文件」根目录；conflict 支持 rename（默认）/ overwrite / skip。
func (s *StorageService) ImportMountFile(ctx context.Context, userID, policyID uint64, rawPath string, parentID uint64, conflict string, meta RequestMeta) (*MountTransferResult, error) {
	if s.uploads == nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "上传服务未初始化", errors.New("upload service not configured"))
	}
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少远程文件路径")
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
		return nil, validationError("暂不支持直接下载文件夹，请进入文件夹选择文件")
	}
	name := path.Base(rel)
	if p.MaxFileSize > 0 && info.Size > p.MaxFileSize {
		return nil, errs.New(errs.CodeFileTooLarge, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("文件超出该存储允许的单文件大小上限（%d 字节）", p.MaxFileSize))
	}
	rc, size, err := browser.OpenMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	defer func() { _ = rc.Close() }()
	_ = size
	dto, err := s.uploads.SaveStream(ctx, userID, meta, rc, SaveStreamInput{
		ParentID:    parentID,
		Name:        name,
		Conflict:    conflict,
		AuditAction: "file.import_mount",
		AuditExtra:  map[string]any{"policy_id": policyID, "remote_path": rel},
	})
	if err != nil {
		return nil, err
	}
	return &MountTransferResult{
		PolicyID: policyID, Direction: "import", RemotePath: rel,
		Name: dto.Name, Size: dto.Size, File: dto,
	}, nil
}

// ExportFileToMount 把「全部文件」中的文件上传到挂载空间指定目录（支持 WebDAV / S3 / OpenList 挂载）。
// 严格保持原文件名与目录：目标目录已存在同名文件 / 文件夹时拒绝并返回冲突错误（不自动重命名、不覆盖）。
func (s *StorageService) ExportFileToMount(ctx context.Context, userID, policyID, fileID uint64, rawDir string, meta RequestMeta) (*MountTransferResult, error) {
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
	if err := uploader.PutMount(ctx, rel, rc, size); err != nil {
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
