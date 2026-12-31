package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"panlite/internal/config"
	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// 同名冲突处理策略（docs/06 §6）。
const (
	ConflictRename    = "rename"
	ConflictOverwrite = "overwrite"
	ConflictSkip      = "skip"
)

// InstantUploadInput 是 POST /uploads/instant 输入。
type InstantUploadInput struct {
	ParentID uint64
	PolicyID uint64
	Name     string
	Size     int64
	SHA256   string
	Conflict string
}

// InstantUploadResult 是秒传结果（命中时 instant=true 并返回新建的文件元数据）。
type InstantUploadResult struct {
	Instant bool     `json:"instant"`
	File    *FileDTO `json:"file"`
}

// InitUploadInput 是 POST /uploads/init 输入。
type InitUploadInput struct {
	ParentID uint64
	PolicyID uint64
	Name     string
	Size     int64
	SHA256   string
}

// UploadSessionDTO 是上传会话状态（init / 查询断点续传状态共用）。
type UploadSessionDTO struct {
	SessionID   string    `json:"session_id"`
	FileName    string    `json:"file_name"`
	FileSize    int64     `json:"file_size"`
	ChunkSize   int64     `json:"chunk_size"`
	TotalChunks int       `json:"total_chunks"`
	Uploaded    []int     `json:"uploaded"`
	Status      string    `json:"status"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// UploadPartDTO 是分片上传结果。
type UploadPartDTO struct {
	PartIndex int    `json:"part_index"`
	Size      int64  `json:"size"`
	ETag      string `json:"etag"`
}

// CompleteUploadInput 是 POST /uploads/:sid/complete 输入。
type CompleteUploadInput struct {
	Conflict string
}

// UploadService 负责秒传 / 去重、分片上传会话、断点续传、合并校验与过期分片清理。
type UploadService struct {
	cfg    *config.Config
	store  *repository.Store
	files  *FileService
	logger *slog.Logger
}

// NewUploadService 创建上传服务。
func NewUploadService(cfg *config.Config, store *repository.Store, files *FileService, logger *slog.Logger) *UploadService {
	if logger == nil {
		logger = slog.Default()
	}
	return &UploadService{cfg: cfg, store: store, files: files, logger: logger}
}

func normalizeConflict(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", ConflictRename:
		return ConflictRename, nil
	case ConflictOverwrite, ConflictSkip:
		return v, nil
	default:
		return "", validationError("conflict 仅支持 rename / overwrite / skip")
	}
}

func (u *UploadService) sessionTTL() time.Duration {
	if u.cfg != nil && u.cfg.Upload.SessionTTL > 0 {
		return u.cfg.Upload.SessionTTL
	}
	return 24 * time.Hour
}

func (u *UploadService) uploadTempRoot() string {
	if u.cfg != nil && strings.TrimSpace(u.cfg.Upload.TempDir) != "" {
		return u.cfg.Upload.TempDir
	}
	return "./data/tmp"
}

func (u *UploadService) sessionDir(sid string) string {
	return filepath.Join(u.uploadTempRoot(), "uploads", sid)
}

// moveToTrash 将已存在节点（含未删除子树）软删除进回收站；回收站不计配额时同步释放配额。
func (u *UploadService) moveToTrash(ctx context.Context, tx *repository.Store, userID uint64, item *model.File) error {
	now := time.Now()
	desc, err := tx.Files.CollectDescendants(ctx, userID, []uint64{item.ID}, false)
	if err != nil {
		return err
	}
	descIDs := make([]uint64, 0, len(desc))
	for i := range desc {
		descIDs = append(descIDs, desc[i].ID)
	}
	if err := tx.Files.SetTrashedRoot(ctx, item.ID, now, item.ParentID); err != nil {
		return err
	}
	if err := tx.Files.SetTrashed(ctx, descIDs, now); err != nil {
		return err
	}
	if !u.cfg.Trash.CountInQuota {
		usage := map[uint64]int64{}
		if item.Kind == model.FileKindFile {
			usage[item.PolicyID] += item.Size
		}
		for i := range desc {
			if desc[i].Kind == model.FileKindFile {
				usage[desc[i].PolicyID] += desc[i].Size
			}
		}
		for policyID, size := range usage {
			if err := releaseQuota(ctx, tx, userID, policyID, size); err != nil {
				return err
			}
		}
	}
	return nil
}

// Instant 秒传 / 去重探测（docs/06 §5）：
// 同策略下已存在相同 SHA-256 + 大小且物理对象存在的文件时，直接新建元数据（复用对象），校验配额。
// 未命中返回 40004，客户端应走 init → 分片上传。
func (u *UploadService) Instant(ctx context.Context, userID uint64, meta RequestMeta, in InstantUploadInput) (*InstantUploadResult, error) {
	if u.cfg != nil && !u.cfg.Upload.InstantEnabled {
		return nil, errs.ErrInstantMiss
	}
	name, err := cleanEntryName(in.Name)
	if err != nil {
		return nil, err
	}
	conflict, err := normalizeConflict(in.Conflict)
	if err != nil {
		return nil, err
	}
	if in.Size < 0 {
		return nil, validationError("文件大小不能为负数")
	}
	hash, err := normalizeSHA256(in.SHA256)
	if err != nil {
		return nil, err
	}
	if hash == "" {
		return nil, validationError("sha256 不能为空")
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
	policy, err := u.files.resolveUploadPolicy(ctx, user, in.PolicyID, parent, in.Size)
	if err != nil {
		return nil, err
	}
	if in.Size > effectiveMaxFileSize(u.files.uploadCfg(), policy) {
		return nil, errs.ErrFileTooLarge
	}
	driver, _, err := u.files.driverForPolicy(ctx, u.store, policy.ID)
	if err != nil {
		return nil, err
	}
	ref, err := u.store.Files.FindObjectRef(ctx, policy.ID, hash, in.Size)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrInstantMiss
		}
		return nil, err
	}
	if ref.ObjectKey == "" {
		return nil, errs.ErrInstantMiss
	}
	// 物理对象必须真实存在且大小一致，避免脏元数据导致秒传指向空对象
	info, statErr := driver.Stat(ctx, ref.ObjectKey)
	if statErr != nil || info.Size != in.Size {
		return nil, errs.ErrInstantMiss
	}
	if err := requireQuota(ctx, u.store, userID, policy.ID, in.Size); err != nil {
		return nil, err
	}
	instantMimeType := detectMimeType(name, nil)
	if instantMimeType == "application/octet-stream" && ref.MimeType != "" {
		instantMimeType = ref.MimeType
	}
	// 缩略图异步生成：仅登记 pending 状态，事务提交后再入队后台任务，不阻塞秒传请求
	thumbnailStatus := ""
	if u.files != nil && u.files.ShouldScheduleThumbnail(ctx, name, instantMimeType) {
		thumbnailStatus = model.ThumbnailStatusPending
	}

	created := false
	var dto *FileDTO
	err = u.store.Transaction(ctx, func(tx *repository.Store) error {
		existing, err := tx.Files.FindChildByName(ctx, userID, in.ParentID, name)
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
				name, err = resolveAvailableName(ctx, tx, userID, in.ParentID, name, model.FileKindFile, nil)
				if err != nil {
					return err
				}
			}
		}
		if err := consumeQuota(ctx, tx, userID, policy.ID, in.Size); err != nil {
			return err
		}
		now := time.Now()
		hashCopy := hash
		f := &model.File{
			UserID:          userID,
			PolicyID:        policy.ID,
			ParentID:        in.ParentID,
			Name:            name,
			Kind:            model.FileKindFile,
			Size:            in.Size,
			SHA256:          &hashCopy,
			ObjectKey:       ref.ObjectKey,
			ThumbnailKey:    "",
			ThumbnailStatus: thumbnailStatus,
			MimeType:        instantMimeType,
			Extension:       fileExtension(name),
			CreatedAt:       now,
			UpdatedAt:       now,
			LastAccessedAt:  &now,
		}
		if err := tx.Files.Create(ctx, f); err != nil {
			return err
		}
		created = true
		writeAudit(ctx, tx, u.logger, meta, userID, "file.instant_upload", "file", f.ID, map[string]any{
			"name": name, "size": in.Size, "sha256": hash, "dedup": true,
		})
		d := toFileDTO(f)
		dto = &d
		return nil
	})
	if err != nil {
		return nil, err
	}
	if created && thumbnailStatus == model.ThumbnailStatusPending && dto != nil {
		u.files.ScheduleThumbnail(ctx, dto.ID)
	}
	return &InstantUploadResult{Instant: true, File: dto}, nil
}

// Init 创建分片上传会话并返回分片规划。
func (u *UploadService) Init(ctx context.Context, userID uint64, in InitUploadInput) (*UploadSessionDTO, error) {
	name, err := cleanEntryName(in.Name)
	if err != nil {
		return nil, err
	}
	if in.Size < 0 {
		return nil, validationError("文件大小不能为负数")
	}
	hash, err := normalizeSHA256(in.SHA256)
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
	policy, err := u.files.resolveUploadPolicy(ctx, user, in.PolicyID, parent, in.Size)
	if err != nil {
		return nil, err
	}
	if in.Size > effectiveMaxFileSize(u.files.uploadCfg(), policy) {
		return nil, errs.ErrFileTooLarge
	}
	if err := requireQuota(ctx, u.store, userID, policy.ID, in.Size); err != nil {
		return nil, err
	}
	chunkSize := effectiveChunkSize(u.files.uploadCfg(), policy)
	if chunkSize <= 0 {
		chunkSize = 4 * 1024 * 1024
	}
	totalChunks := 0
	if in.Size > 0 {
		totalChunks = int((in.Size + chunkSize - 1) / chunkSize)
	}
	now := time.Now()
	session := &model.UploadSession{
		ID:          uuid.NewString(),
		UserID:      userID,
		PolicyID:    policy.ID,
		ParentID:    in.ParentID,
		FileName:    name,
		FileSize:    in.Size,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
		Status:      model.UploadStatusInit,
		ExpiresAt:   now.Add(u.sessionTTL()),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if hash != "" {
		session.SHA256 = &hash
	}
	if err := u.store.Uploads.CreateSession(ctx, session); err != nil {
		return nil, err
	}
	return &UploadSessionDTO{
		SessionID:   session.ID,
		FileName:    session.FileName,
		FileSize:    session.FileSize,
		ChunkSize:   session.ChunkSize,
		TotalChunks: session.TotalChunks,
		Uploaded:    []int{},
		Status:      session.Status,
		ExpiresAt:   session.ExpiresAt,
	}, nil
}

func (u *UploadService) findOwnedSession(ctx context.Context, userID uint64, sid string) (*model.UploadSession, error) {
	s, err := u.store.Uploads.FindSession(ctx, sid)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUploadSessionExpired
		}
		return nil, err
	}
	if s.UserID != userID {
		return nil, errs.ErrUploadSessionExpired
	}
	return s, nil
}

func (u *UploadService) sessionDTO(ctx context.Context, s *model.UploadSession) (*UploadSessionDTO, error) {
	parts, err := u.store.Uploads.ListParts(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	uploaded := make([]int, 0, len(parts))
	for _, p := range parts {
		uploaded = append(uploaded, p.PartIndex)
	}
	return &UploadSessionDTO{
		SessionID:   s.ID,
		FileName:    s.FileName,
		FileSize:    s.FileSize,
		ChunkSize:   s.ChunkSize,
		TotalChunks: s.TotalChunks,
		Uploaded:    uploaded,
		Status:      s.Status,
		ExpiresAt:   s.ExpiresAt,
	}, nil
}

// GetSession 查询上传会话与已上传分片列表（断点续传）。
func (u *UploadService) GetSession(ctx context.Context, userID uint64, sid string) (*UploadSessionDTO, error) {
	s, err := u.findOwnedSession(ctx, userID, sid)
	if err != nil {
		return nil, err
	}
	if s.Status != model.UploadStatusDone && s.Status != model.UploadStatusFailed && time.Now().After(s.ExpiresAt) {
		u.expireSession(ctx, s)
		return nil, errs.ErrUploadSessionExpired
	}
	return u.sessionDTO(ctx, s)
}

func (u *UploadService) expireSession(ctx context.Context, s *model.UploadSession) {
	_ = u.store.Uploads.UpdateSessionFields(ctx, s.ID, map[string]any{"status": model.UploadStatusExpired})
	_ = os.RemoveAll(u.sessionDir(s.ID))
}

func uploadPartSize(s *model.UploadSession, index int) int64 {
	if s.TotalChunks == 0 {
		return 0
	}
	if index == s.TotalChunks-1 {
		return s.FileSize - int64(s.TotalChunks-1)*s.ChunkSize
	}
	return s.ChunkSize
}

// PutPart 接收单个分片（原始字节流）：落临时文件 → 校验大小 → 记录分片。
// 重复上传同一分片为幂等覆盖，支持断网后重传。
func (u *UploadService) PutPart(ctx context.Context, userID uint64, sid string, index int, body io.Reader, contentLength int64) (*UploadPartDTO, error) {
	s, err := u.findOwnedSession(ctx, userID, sid)
	if err != nil {
		return nil, err
	}
	if s.Status == model.UploadStatusFailed {
		return nil, errs.ErrUploadSessionExpired
	}
	if s.Status == model.UploadStatusDone {
		return nil, validationError("上传会话已完成")
	}
	if time.Now().After(s.ExpiresAt) {
		u.expireSession(ctx, s)
		return nil, errs.ErrUploadSessionExpired
	}
	if index < 0 || index >= s.TotalChunks {
		return nil, validationError("分片序号越界")
	}
	expected := uploadPartSize(s, index)
	if contentLength >= 0 && contentLength != expected {
		return nil, errs.WithMessage(errs.ErrPartChecksumFailed, fmt.Sprintf("分片 %d 大小不符：期望 %d 字节，实际 %d 字节", index, expected, contentLength))
	}
	dir := u.sessionDir(sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建分片临时目录: %w", err)
	}
	tmp, err := os.CreateTemp(dir, fmt.Sprintf("part-%d-*.tmp", index))
	if err != nil {
		return nil, fmt.Errorf("创建分片临时文件: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	hasher := sha256.New()
	// 多读 1 字节用于识别超长分片；不信任 Content-Length 单独校验
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(body, expected+1))
	if copyErr != nil {
		cleanupTmp()
		return nil, errs.Wrap(errs.CodeInvalidParams, 400, "读取分片数据失败", copyErr)
	}
	if written != expected {
		cleanupTmp()
		if written > expected {
			return nil, errs.WithMessage(errs.ErrPartChecksumFailed, fmt.Sprintf("分片 %d 超出期望大小 %d 字节", index, expected))
		}
		return nil, errs.WithMessage(errs.ErrPartChecksumFailed, fmt.Sprintf("分片 %d 大小不符：期望 %d 字节，实际 %d 字节", index, expected, written))
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return nil, fmt.Errorf("刷盘分片临时文件: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("关闭分片临时文件: %w", err)
	}
	finalPath := filepath.Join(dir, strconv.Itoa(index))
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("保存分片临时文件: %w", err)
	}
	etag := hex.EncodeToString(hasher.Sum(nil))
	now := time.Now()
	part := &model.UploadPart{SessionID: sid, PartIndex: index, Size: expected, ETag: etag, UploadedAt: now}
	if err := u.store.Uploads.UpsertPart(ctx, part); err != nil {
		return nil, err
	}
	fields := map[string]any{"updated_at": now}
	if s.Status == model.UploadStatusInit || s.Status == model.UploadStatusUploading {
		fields["status"] = model.UploadStatusUploading
	}
	if err := u.store.Uploads.UpdateSessionFields(ctx, sid, fields); err != nil {
		return nil, err
	}
	return &UploadPartDTO{PartIndex: index, Size: expected, ETag: etag}, nil
}

// Complete 合并分片并落库（docs/06 §5 时序）：
// 校验分片齐全 → 顺序合并并计算 SHA-256 / 大小 → 内容寻址落存储（命中已有对象则复用）→ 事务建元数据 + 扣配额。
// complete 幂等：会话已完成时直接返回首次生成的文件。
func (u *UploadService) Complete(ctx context.Context, userID uint64, sid string, meta RequestMeta, in CompleteUploadInput) (*FileDTO, error) {
	s, err := u.findOwnedSession(ctx, userID, sid)
	if err != nil {
		return nil, err
	}
	if checker, err := u.files.privacyChecker(ctx, userID); err != nil {
		return nil, err
	} else if checker != nil {
		if err := checker.EnsureParent(ctx, s.ParentID); err != nil {
			return nil, err
		}
	}
	conflict, err := normalizeConflict(in.Conflict)
	if err != nil {
		return nil, err
	}
	if s.Status == model.UploadStatusDone && s.FileID != nil {
		if f, findErr := u.store.Files.FindByIDForUser(ctx, userID, *s.FileID); findErr == nil {
			dto := toFileDTO(f)
			return &dto, nil
		}
		return nil, errs.ErrUploadSessionExpired
	}
	if s.Status == model.UploadStatusFailed || s.Status == model.UploadStatusExpired || time.Now().After(s.ExpiresAt) {
		u.expireSession(ctx, s)
		return nil, errs.ErrUploadSessionExpired
	}

	policy, err := u.store.Policies.FindByID(ctx, s.PolicyID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrPolicyNotFound
		}
		return nil, err
	}
	if policy.Status != model.PolicyStatusActive {
		if policy.OwnerID == 0 {
			// 系统存储池在会话期间被停用：按系统级分配切换到其他可用池
			newPolicy, rerr := u.files.resolveSystemPolicy(ctx, s.FileSize)
			if rerr != nil {
				return nil, rerr
			}
			policy = newPolicy
			_ = u.store.Uploads.UpdateSessionFields(ctx, sid, map[string]any{"policy_id": policy.ID})
			s.PolicyID = policy.ID
		} else {
			return nil, errs.ErrPolicyDisabled
		}
	} else if policy.OwnerID == 0 || policy.OwnerID == userID {
		// 会话初始化后存储池写满（或容量上限已满）：按默认策略切换到下一个可用存储池
		if ok, roomErr := u.files.policyHasRoom(ctx, policy, s.FileSize); roomErr == nil && !ok {
			newPolicy, rerr := u.files.resolveSystemPolicy(ctx, s.FileSize)
			if rerr != nil {
				return nil, rerr
			}
			if newPolicy.ID != policy.ID {
				policy = newPolicy
				_ = u.store.Uploads.UpdateSessionFields(ctx, sid, map[string]any{"policy_id": policy.ID})
				s.PolicyID = policy.ID
			}
		}
	}
	driver, err := u.files.drivers.ForPolicy(ctx, policy)
	if err != nil {
		return nil, err
	}

	parts, err := u.store.Uploads.ListParts(ctx, sid)
	if err != nil {
		return nil, err
	}
	partSet := make(map[int]struct{}, len(parts))
	for _, p := range parts {
		partSet[p.PartIndex] = struct{}{}
	}
	for i := 0; i < s.TotalChunks; i++ {
		if _, ok := partSet[i]; !ok {
			return nil, errs.WithMessage(errs.ErrPartChecksumFailed, fmt.Sprintf("缺少分片 %d，无法合并", i))
		}
	}
	if err := u.store.Uploads.UpdateSessionFields(ctx, sid, map[string]any{"status": model.UploadStatusMerging}); err != nil {
		return nil, err
	}
	s.Status = model.UploadStatusMerging

	dir := u.sessionDir(sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, errs.Wrap(errs.CodeMergeFailed, 500, "分片合并失败", err)
	}
	mergedPath := filepath.Join(dir, "merged.tmp")
	merged, err := os.Create(mergedPath)
	if err != nil {
		u.resetUploading(ctx, s)
		return nil, errs.Wrap(errs.CodeMergeFailed, 500, "分片合并失败", err)
	}
	hasher := sha256.New()
	var total int64
	for i := 0; i < s.TotalChunks; i++ {
		partPath := filepath.Join(dir, strconv.Itoa(i))
		pf, openErr := os.Open(partPath)
		if openErr != nil {
			_ = merged.Close()
			_ = os.Remove(mergedPath)
			u.failSession(ctx, s)
			return nil, errs.WithMessage(errs.ErrMergeFailed, fmt.Sprintf("缺少分片文件 %d，无法合并", i))
		}
		n, copyErr := io.Copy(io.MultiWriter(merged, hasher), pf)
		_ = pf.Close()
		expected := uploadPartSize(s, i)
		if copyErr != nil {
			_ = merged.Close()
			_ = os.Remove(mergedPath)
			u.resetUploading(ctx, s)
			return nil, errs.Wrap(errs.CodeMergeFailed, 500, "分片合并失败", copyErr)
		}
		if n != expected {
			_ = merged.Close()
			_ = os.Remove(mergedPath)
			u.failSession(ctx, s)
			return nil, errs.WithMessage(errs.ErrPartChecksumFailed, fmt.Sprintf("分片 %d 数据损坏：期望 %d 字节，实际 %d 字节", i, expected, n))
		}
		total += n
	}
	if total != s.FileSize {
		_ = merged.Close()
		_ = os.Remove(mergedPath)
		u.failSession(ctx, s)
		return nil, errs.WithMessage(errs.ErrPartChecksumFailed, "合并后文件大小与声明不一致")
	}
	hashHex := hex.EncodeToString(hasher.Sum(nil))
	if s.SHA256 != nil && *s.SHA256 != "" && *s.SHA256 != hashHex {
		_ = merged.Close()
		_ = os.Remove(mergedPath)
		u.failSession(ctx, s)
		return nil, errs.WithMessage(errs.ErrPartChecksumFailed, "文件 SHA-256 校验失败")
	}
	if err := merged.Sync(); err != nil {
		_ = merged.Close()
		_ = os.Remove(mergedPath)
		u.resetUploading(ctx, s)
		return nil, errs.Wrap(errs.CodeMergeFailed, 500, "分片合并失败", err)
	}
	if err := merged.Close(); err != nil {
		_ = os.Remove(mergedPath)
		u.resetUploading(ctx, s)
		return nil, errs.Wrap(errs.CodeMergeFailed, 500, "分片合并失败", err)
	}

	// 读取文件头用于 MIME 嗅探
	var sample []byte
	if mf, openErr := os.Open(mergedPath); openErr == nil {
		buf := make([]byte, 512)
		n, _ := mf.Read(buf)
		if n > 0 {
			sample = buf[:n]
		}
		_ = mf.Close()
	}
	mimeType := detectMimeType(s.FileName, sample)

	// 对象键附加文件名扩展名，便于在服务器存储介质上直接辨认文件类型；
	// 同内容只存一份：优先复用已登记引用（含历史无后缀对象）的键，
	// 其次复用同键已有对象（此前事务失败遗留的孤儿对象），否则落盘到带后缀的新键。
	objectKey := storage.ObjectKeyWithExt(policy.ID, hashHex, storage.ExtFromFileName(s.FileName))
	reused := false
	ref, refErr := u.store.Files.FindObjectRef(ctx, policy.ID, hashHex, s.FileSize)
	if refErr != nil && !repository.IsNotFound(refErr) {
		_ = os.Remove(mergedPath)
		u.resetUploading(ctx, s)
		return nil, errs.Wrap(errs.CodeMergeFailed, 500, "查询已有对象失败", refErr)
	}
	if refErr == nil && ref.ObjectKey != "" {
		if info, statErr := driver.Stat(ctx, ref.ObjectKey); statErr == nil && info.Size == s.FileSize {
			objectKey = ref.ObjectKey
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			_ = os.Remove(mergedPath)
			u.resetUploading(ctx, s)
			return nil, errs.Wrap(errs.CodeDriverUnavailable, 503, "存储驱动不可用", statErr)
		}
	}
	if !reused {
		if info, statErr := driver.Stat(ctx, objectKey); statErr == nil && info.Size == s.FileSize {
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			_ = os.Remove(mergedPath)
			u.resetUploading(ctx, s)
			return nil, errs.Wrap(errs.CodeDriverUnavailable, 503, "存储驱动不可用", statErr)
		}
	}
	newlyPut := false
	if !reused {
		mf, openErr := os.Open(mergedPath)
		if openErr != nil {
			u.resetUploading(ctx, s)
			return nil, errs.Wrap(errs.CodeMergeFailed, 500, "分片合并失败", openErr)
		}
		putErr := driver.Put(ctx, objectKey, mf, s.FileSize)
		_ = mf.Close()
		if putErr != nil {
			u.resetUploading(ctx, s)
			return nil, errs.Wrap(errs.CodeMergeFailed, 500, "保存文件对象失败", putErr)
		}
		newlyPut = true
	}
	// 缩略图异步生成：先登记 pending，事务提交后入队后台任务，避免大图 / 批量图片拖慢上传与系统运行
	thumbnailStatus := ""
	if u.files != nil && u.files.ShouldScheduleThumbnail(ctx, s.FileName, mimeType) {
		thumbnailStatus = model.ThumbnailStatusPending
	}
	_ = os.Remove(mergedPath)

	created := false
	var dto *FileDTO
	// 审计日志在事务提交后写入（失败不影响业务，也避免拉长写事务持锁时间），这里先记录所需字段
	var auditFileID uint64
	var auditFileName string
	var auditFileSize int64
	err = u.store.Transaction(ctx, func(tx *repository.Store) error {
		cur, err := tx.Uploads.FindSession(ctx, sid)
		if err != nil {
			return err
		}
		if cur.Status == model.UploadStatusDone && cur.FileID != nil {
			if f, findErr := tx.Files.FindByIDForUser(ctx, userID, *cur.FileID); findErr == nil {
				d := toFileDTO(f)
				dto = &d
				return nil
			}
		}
		name := cur.FileName
		existing, err := tx.Files.FindChildByName(ctx, userID, cur.ParentID, name)
		if err != nil && !repository.IsNotFound(err) {
			return err
		}
		if existing != nil {
			switch conflict {
			case ConflictSkip:
				d := toFileDTO(existing)
				dto = &d
				if err := tx.Uploads.UpdateSessionFields(ctx, sid, map[string]any{
					"status": model.UploadStatusDone, "file_id": existing.ID, "object_key": "",
				}); err != nil {
					return err
				}
				return nil
			case ConflictOverwrite:
				if err := u.moveToTrash(ctx, tx, userID, existing); err != nil {
					return err
				}
			default:
				name, err = resolveAvailableName(ctx, tx, userID, cur.ParentID, name, model.FileKindFile, nil)
				if err != nil {
					return err
				}
			}
		}
		if err := consumeQuota(ctx, tx, userID, cur.PolicyID, cur.FileSize); err != nil {
			return err
		}
		now := time.Now()
		hashCopy := hashHex
		f := &model.File{
			UserID:          userID,
			PolicyID:        cur.PolicyID,
			ParentID:        cur.ParentID,
			Name:            name,
			Kind:            model.FileKindFile,
			Size:            cur.FileSize,
			SHA256:          &hashCopy,
			ObjectKey:       objectKey,
			ThumbnailKey:    "",
			ThumbnailStatus: thumbnailStatus,
			MimeType:        mimeType,
			Extension:       fileExtension(name),
			CreatedAt:       now,
			UpdatedAt:       now,
			LastAccessedAt:  &now,
		}
		if err := tx.Files.Create(ctx, f); err != nil {
			return err
		}
		created = true
		auditFileID = f.ID
		auditFileName = name
		auditFileSize = cur.FileSize
		if err := tx.Uploads.UpdateSessionFields(ctx, sid, map[string]any{
			"status": model.UploadStatusDone, "file_id": f.ID, "object_key": objectKey,
		}); err != nil {
			return err
		}
		if err := tx.Uploads.DeleteParts(ctx, sid); err != nil {
			return err
		}
		d := toFileDTO(f)
		dto = &d
		return nil
	})
	if err != nil {
		// 元数据事务失败：回滚会话状态；若本次新落盘的对象已无引用则清除，避免孤儿对象
		u.resetUploading(ctx, s)
		if newlyPut {
			if refs, countErr := u.store.Files.CountObjectRefs(ctx, policy.ID, hashHex); countErr == nil && refs == 0 {
				_ = driver.Delete(ctx, []string{objectKey})
			}
		}
		return nil, err
	}
	if created {
		writeAudit(ctx, u.store, u.logger, meta, userID, "file.upload", "file", auditFileID, map[string]any{
			"name": auditFileName, "size": auditFileSize, "sha256": hashHex, "dedup": reused, "session_id": sid,
		})
	}
	// 收尾：清理临时分片目录；skip 场景若本次新落盘对象无人引用则删除
	_ = os.RemoveAll(dir)
	if newlyPut {
		if refs, countErr := u.store.Files.CountObjectRefs(ctx, policy.ID, hashHex); countErr == nil && refs == 0 {
			_ = driver.Delete(ctx, []string{objectKey})
		}
	}
	if created && thumbnailStatus == model.ThumbnailStatusPending && dto != nil {
		u.files.ScheduleThumbnail(ctx, dto.ID)
	}
	return dto, nil
}

func isStorageNotFound(err error) bool {
	return errors.Is(err, storage.ErrNotFound)
}

func (u *UploadService) failSession(ctx context.Context, s *model.UploadSession) {
	_ = u.store.Uploads.UpdateSessionFields(ctx, s.ID, map[string]any{"status": model.UploadStatusFailed})
	_ = u.store.Uploads.DeleteParts(ctx, s.ID)
	_ = os.RemoveAll(u.sessionDir(s.ID))
}

func (u *UploadService) resetUploading(ctx context.Context, s *model.UploadSession) {
	_ = u.store.Uploads.UpdateSessionFields(ctx, s.ID, map[string]any{"status": model.UploadStatusUploading})
}

// Cancel 取消上传会话并清理临时分片（不存在 / 非本人视为幂等成功）。
func (u *UploadService) Cancel(ctx context.Context, userID uint64, sid string) error {
	s, err := u.store.Uploads.FindSession(ctx, sid)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil
		}
		return err
	}
	if s.UserID != userID {
		return nil
	}
	if err := u.store.Uploads.DeleteSession(ctx, sid); err != nil {
		return err
	}
	return os.RemoveAll(u.sessionDir(sid))
}

// handleCleanUploadsTask 是 clean_uploads 周期任务：
// 清理过期的上传会话（记录 + 临时分片）与超期的异步打包临时文件。
func (u *UploadService) handleCleanUploadsTask(ctx context.Context, _ json.RawMessage) (any, error) {
	now := time.Now()
	removedSessions := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sessions, err := u.store.Uploads.ListExpiredSessions(ctx, now, 100)
		if err != nil {
			return nil, err
		}
		if len(sessions) == 0 {
			break
		}
		for i := range sessions {
			sid := sessions[i].ID
			if err := u.store.Uploads.DeleteSession(ctx, sid); err != nil {
				return nil, err
			}
			_ = os.RemoveAll(u.sessionDir(sid))
			removedSessions++
		}
		if len(sessions) < 100 {
			break
		}
	}

	removedZips := 0
	zipsDir := filepath.Join(u.uploadTempRoot(), "zips")
	if entries, err := os.ReadDir(zipsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			if now.Sub(info.ModTime()) > 24*time.Hour {
				if os.Remove(filepath.Join(zipsDir, entry.Name())) == nil {
					removedZips++
				}
			}
		}
	}

	// 清理异常中断遗留的 WebDAV 上传 / 读取临时文件（超过 24 小时未修改才删除，避免误删进行中的请求）
	removedWebDAVTemp := 0
	webdavDir := filepath.Join(u.uploadTempRoot(), "webdav")
	if entries, err := os.ReadDir(webdavDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tmp") {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			if now.Sub(info.ModTime()) > 24*time.Hour {
				if os.Remove(filepath.Join(webdavDir, entry.Name())) == nil {
					removedWebDAVTemp++
				}
			}
		}
	}
	// 清理异常中断遗留的挂载空间导入临时文件（{temp_dir}/imports/imp-*.tmp，超过 24 小时才删除）
	removedImports := 0
	importsDir := filepath.Join(u.uploadTempRoot(), "imports")
	if entries, err := os.ReadDir(importsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tmp") {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			if now.Sub(info.ModTime()) > 24*time.Hour {
				if os.Remove(filepath.Join(importsDir, entry.Name())) == nil {
					removedImports++
				}
			}
		}
	}
	return map[string]any{"sessions": removedSessions, "zip_files": removedZips, "webdav_temp_files": removedWebDAVTemp, "import_temp_files": removedImports}, nil
}