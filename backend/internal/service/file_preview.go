package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

const (
	// previewURLTTL 浏览器原生预览签名链接的有效期（短时效，防链接扩散）。
	previewURLTTL = 10 * time.Minute
	// maxTextPreviewBytes 文本 / 代码 / Markdown 在线预览的最大体积（2MB）。
	maxTextPreviewBytes = 2 << 20
)

// 预览类型常量（docs/05 §6）。
const (
	PreviewKindImage    = "image"
	PreviewKindVideo    = "video"
	PreviewKindAudio    = "audio"
	PreviewKindPDF      = "pdf"
	PreviewKindText     = "text"
	PreviewKindMarkdown = "markdown"
	PreviewKindArchive  = "archive"
	PreviewKindNone     = "none"
)

// PreviewURLDTO 是 GET /files/:id/preview-url 的返回：按类型给出签名资源地址或内容接口标记。
type PreviewURLDTO struct {
	FileID    uint64 `json:"file_id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Supported bool   `json:"supported"`
	Mode      string `json:"mode"` // signed（浏览器原生内联资源）| api（/content 取文本）| none
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	MimeType  string `json:"mime_type"`
	Size      int64  `json:"size"`
}

// ContentResult 是 GET /files/:id/content 的返回：文本 / 代码 / Markdown 原文与语言标识。
type ContentResult struct {
	FileID    uint64 `json:"file_id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Extension string `json:"extension"`
	Language  string `json:"language"`
	MimeType  string `json:"mime_type"`
	Size      int64  `json:"size"`
	Content   string `json:"content"`
}

var imageExts = map[string]struct{}{
	"jpg": {}, "jpeg": {}, "png": {}, "gif": {}, "webp": {}, "bmp": {}, "ico": {}, "avif": {},
}
var videoExts = map[string]struct{}{
	"mp4": {}, "m4v": {}, "webm": {}, "mov": {}, "mkv": {}, "ogv": {}, "avi": {},
}
var audioExts = map[string]struct{}{
	"mp3": {}, "wav": {}, "ogg": {}, "flac": {}, "m4a": {}, "aac": {}, "opus": {}, "weba": {},
}
var textExts = map[string]struct{}{
	"txt": {}, "log": {}, "json": {}, "xml": {}, "yaml": {}, "yml": {}, "csv": {}, "ini": {}, "conf": {},
	"cfg": {}, "toml": {}, "env": {}, "properties": {}, "css": {}, "js": {}, "mjs": {}, "cjs": {}, "ts": {},
	"tsx": {}, "jsx": {}, "vue": {}, "svelte": {}, "go": {}, "py": {}, "java": {}, "kt": {}, "kts": {},
	"c": {}, "h": {}, "cc": {}, "cpp": {}, "hpp": {}, "cs": {}, "rs": {}, "rb": {}, "php": {}, "sh": {},
	"bash": {}, "zsh": {}, "bat": {}, "ps1": {}, "sql": {}, "html": {}, "htm": {}, "srt": {}, "vtt": {},
	"tex": {}, "graphql": {}, "proto": {}, "dockerfile": {}, "gitignore": {}, "editorconfig": {},
}

// PreviewKindFor 按扩展名与 MIME 判断文件预览类型。
// 注意：SVG 可内嵌脚本，不纳入内联图片预览（由前端提示下载）。
func PreviewKindFor(name, mimeType string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	mime := strings.ToLower(strings.TrimSpace(mimeType))
	if ext == "svg" || mime == "image/svg+xml" {
		return PreviewKindNone
	}
	if archiveFormatFor(name) != "" {
		return PreviewKindArchive
	}
	switch ext {
	case "md", "markdown":
		return PreviewKindMarkdown
	case "pdf":
		return PreviewKindPDF
	}
	if _, ok := imageExts[ext]; ok {
		return PreviewKindImage
	}
	if _, ok := videoExts[ext]; ok {
		return PreviewKindVideo
	}
	if _, ok := audioExts[ext]; ok {
		return PreviewKindAudio
	}
	if _, ok := textExts[ext]; ok {
		return PreviewKindText
	}
	switch {
	case mime == "application/pdf":
		return PreviewKindPDF
	case mime == "text/markdown":
		return PreviewKindMarkdown
	case strings.HasPrefix(mime, "image/"):
		return PreviewKindImage
	case strings.HasPrefix(mime, "video/"):
		return PreviewKindVideo
	case strings.HasPrefix(mime, "audio/"):
		return PreviewKindAudio
	case strings.HasPrefix(mime, "text/"), mime == "application/json", mime == "application/javascript",
		mime == "application/xml", mime == "application/x-yaml":
		return PreviewKindText
	}
	return PreviewKindNone
}

func isRawInlineKind(kind string) bool {
	switch kind {
	case PreviewKindImage, PreviewKindVideo, PreviewKindAudio, PreviewKindPDF:
		return true
	}
	return false
}

// IsRawInlineKind 对外暴露「是否可作为浏览器原生内联资源」判断（分享预览 / 便签附件复用）。
func IsRawInlineKind(kind string) bool { return isRawInlineKind(kind) }

// previewLanguage 返回 Vditor 代码围栏使用的语言标识（hljs）。
func previewLanguage(ext string) string {
	switch ext {
	case "js", "mjs", "cjs", "jsx":
		return "javascript"
	case "ts", "tsx":
		return "typescript"
	case "vue", "html", "htm", "xml":
		return "html"
	case "go":
		return "go"
	case "py":
		return "python"
	case "java":
		return "java"
	case "kt", "kts":
		return "kotlin"
	case "c", "h":
		return "c"
	case "cc", "cpp", "hpp":
		return "cpp"
	case "cs":
		return "csharp"
	case "rs":
		return "rust"
	case "rb":
		return "ruby"
	case "php":
		return "php"
	case "sh", "bash", "zsh":
		return "bash"
	case "bat", "ps1":
		return "powershell"
	case "sql":
		return "sql"
	case "json":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "toml", "ini", "conf", "cfg", "env", "properties":
		return "ini"
	case "css":
		return "css"
	case "md", "markdown":
		return "markdown"
	case "csv":
		return "csv"
	case "dockerfile":
		return "dockerfile"
	default:
		return "plaintext"
	}
}

// PreviewURL 返回文件的预览方式与地址：图片 / 音视频 / PDF 返回短时效签名内联链接，
// 文本 / 代码 / Markdown 返回 api 模式（前端调用 /content 取原文），其余类型 supported=false。
func (s *FileService) PreviewURL(ctx context.Context, userID, id uint64) (*PreviewURLDTO, error) {
	checker, err := s.privacyChecker(ctx, userID)
	if err != nil {
		return nil, err
	}
	if checker != nil {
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
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持在线预览")
	}
	kind := PreviewKindFor(f.Name, f.MimeType)
	dto := &PreviewURLDTO{
		FileID:   f.ID,
		Name:     f.Name,
		Kind:     kind,
		MimeType: f.MimeType,
		Size:     f.Size,
		Mode:     "none",
	}
	if kind == PreviewKindNone {
		return dto, nil
	}
	dto.Supported = true
	if kind == PreviewKindArchive {
		// 压缩包预览 / 解压走专用归档接口（/files/:id/archive*、/files/:id/extract），不拉取整包内容
		dto.Mode = "archive"
		return dto, nil
	}
	if isRawInlineKind(kind) {
		if s.signer == nil {
			return nil, errs.Wrap(errs.CodeInternal, 500, "预览签名器未初始化", fmt.Errorf("resource signer not configured"))
		}
		exp, sig := s.signer.SignPreview(userID, f.ID, previewURLTTL)
		dto.Mode = "signed"
		dto.ExpiresAt = exp
		dto.URL = fmt.Sprintf("/api/v1/preview/%d?uid=%d&exp=%d&sig=%s", f.ID, userID, exp, url.QueryEscape(sig))
		// 隐私空间已解锁文件的签名预览：附带短时效隐私令牌，供原生资源请求校验门禁
		if checker != nil {
			if inSub, _, _ := checker.StateFor(ctx, f.ID); inSub {
				if pt := PrivacyTokenFromContext(ctx); pt != "" {
					dto.URL += "&ptoken=" + url.QueryEscape(pt)
				}
			}
		}
		return dto, nil
	}
	dto.Mode = "api"
	return dto, nil
}

// VerifyPreviewSignature 校验签名预览链接是否有效。
func (s *FileService) VerifyPreviewSignature(userID, fileID uint64, exp int64, sig string) bool {
	if s.signer == nil {
		return false
	}
	return s.signer.VerifyPreview(userID, fileID, exp, sig)
}

// PrepareRawPreview 校验签名通过后的内联预览文件（仅允许图片 / 音视频 / PDF，防止 HTML / SVG 等同源执行）。
func (s *FileService) PrepareRawPreview(ctx context.Context, userID, id uint64) (*DownloadInfo, string, error) {
	f, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, "", errs.ErrFileNotFound
		}
		return nil, "", err
	}
	if f.Kind != model.FileKindFile {
		return nil, "", errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持在线预览")
	}
	kind := PreviewKindFor(f.Name, f.MimeType)
	if !isRawInlineKind(kind) {
		return nil, "", errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持内联预览，请下载后查看")
	}
	info, err := s.PrepareDownload(ctx, userID, id)
	if err != nil {
		return nil, "", err
	}
	return info, kind, nil
}

// GetContent 读取文本 / 代码 / Markdown 文件内容（≤2MB，UTF-8 文本）供 Vditor 渲染。
func (s *FileService) GetContent(ctx context.Context, userID, id uint64) (*ContentResult, error) {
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
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持内容预览")
	}
	kind := PreviewKindFor(f.Name, f.MimeType)
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持文本预览，请下载后查看")
	}
	if f.Size > maxTextPreviewBytes {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件超过 2MB，暂不支持在线预览，请下载后查看")
	}
	if f.ObjectKey == "" {
		return nil, errs.ErrFileNotFound
	}
	driver, _, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, err
	}
	rc, err := driver.Get(ctx, f.ObjectKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxTextPreviewBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTextPreviewBytes {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件超过 2MB，暂不支持在线预览，请下载后查看")
	}
	if !isTextualBytes(data) {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件不是有效的 UTF-8 文本，无法在线预览")
	}
	if at, touchErr := s.touchAccessed(ctx, f.ID); touchErr == nil {
		f.LastAccessedAt = &at
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(f.Name), "."))
	return &ContentResult{
		FileID:    f.ID,
		Name:      f.Name,
		Kind:      kind,
		Extension: ext,
		Language:  previewLanguage(ext),
		MimeType:  f.MimeType,
		Size:      f.Size,
		Content:   string(data),
	}, nil
}

// SaveContent 在线编辑文本 / 代码 / Markdown 文件内容（≤2MB，UTF-8 文本）：
// 新内容按内容寻址写入同一存储策略（命中已有同哈希对象则复用），更新文件元数据与配额，
// 旧对象在引用计数归零时清理物理文件。返回更新后的文件 DTO。
func (s *FileService) SaveContent(ctx context.Context, userID, id uint64, meta RequestMeta, content string) (*FileDTO, error) {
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
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持在线编辑")
	}
	kind := PreviewKindFor(f.Name, f.MimeType)
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持在线编辑，请下载后使用本地应用修改")
	}
	data := []byte(content)
	if len(data) > maxTextPreviewBytes {
		return nil, validationError("内容超过 2MB，暂不支持在线保存，请下载后编辑")
	}
	if !isTextualBytes(data) {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "内容不是有效的 UTF-8 文本，无法保存")
	}
	if f.ObjectKey == "" {
		return nil, errs.ErrFileNotFound
	}
	sum := sha256.Sum256(data)
	hashHex := hex.EncodeToString(sum[:])
	newSize := int64(len(data))
	oldSha := ""
	if f.SHA256 != nil {
		oldSha = *f.SHA256
	}
	if oldSha == hashHex && f.Size == newSize {
		dto := toFileDTO(f)
		return &dto, nil
	}
	driver, policy, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, err
	}
	delta := newSize - f.Size
	if delta > 0 {
		if err := requireQuota(ctx, s.store, userID, f.PolicyID, delta); err != nil {
			return nil, err
		}
	}

	// 内容寻址：优先复用同策略下已登记的同哈希同大小对象，其次复用同键已有对象（历史遗留孤儿对象）。
	objectKey := storage.ObjectKeyWithExt(policy.ID, hashHex, storage.ExtFromFileName(f.Name))
	reused := false
	ref, refErr := s.store.Files.FindObjectRef(ctx, policy.ID, hashHex, newSize)
	if refErr != nil && !repository.IsNotFound(refErr) {
		return nil, refErr
	}
	if refErr == nil && ref.ObjectKey != "" {
		if info, statErr := driver.Stat(ctx, ref.ObjectKey); statErr == nil && info.Size == newSize {
			objectKey = ref.ObjectKey
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			return nil, errs.Wrap(errs.CodeDriverUnavailable, 500, "存储驱动不可用", statErr)
		}
	}
	if !reused {
		if info, statErr := driver.Stat(ctx, objectKey); statErr == nil && info.Size == newSize {
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			return nil, errs.Wrap(errs.CodeDriverUnavailable, 500, "存储驱动不可用", statErr)
		}
	}
	newlyPut := false
	if !reused {
		if putErr := driver.Put(ctx, objectKey, bytes.NewReader(data), newSize); putErr != nil {
			return nil, errs.Wrap(errs.CodeInternal, 500, "保存文件对象失败", putErr)
		}
		newlyPut = true
	}

	now := time.Now()
	hashCopy := hashHex
	oldObjectKey := f.ObjectKey
	err = s.store.Transaction(ctx, func(tx *repository.Store) error {
		if delta > 0 {
			if err := consumeQuota(ctx, tx, userID, f.PolicyID, delta); err != nil {
				return err
			}
		} else if delta < 0 {
			if err := releaseQuota(ctx, tx, userID, f.PolicyID, -delta); err != nil {
				return err
			}
		}
		fields := map[string]any{
			"size":             newSize,
			"sha256":           hashCopy,
			"object_key":       objectKey,
			"updated_at":       now,
			"last_accessed_at": now,
		}
		if err := tx.Files.UpdateFields(ctx, f.ID, fields); err != nil {
			return err
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "file.edit", "file", f.ID, map[string]any{
			"name": f.Name, "size": newSize, "old_size": f.Size, "sha256": hashHex,
		})
		return nil
	})
	if err != nil {
		if newlyPut {
			if refs, countErr := s.store.Files.CountObjectRefs(ctx, policy.ID, hashHex); countErr == nil && refs == 0 {
				_ = driver.Delete(ctx, []string{objectKey})
			}
		}
		return nil, err
	}

	// 事务提交后清理旧对象：引用计数归零时删除物理文件（失败仅产生孤儿对象，不影响数据正确性）
	if oldSha != "" && oldSha != hashHex && oldObjectKey != "" && oldObjectKey != objectKey {
		if refs, countErr := s.store.Files.CountObjectRefs(ctx, policy.ID, oldSha); countErr == nil && refs == 0 {
			if delErr := driver.Delete(ctx, []string{oldObjectKey}); delErr != nil {
				s.logger.Warn("在线编辑：清理旧对象失败", "file_id", f.ID, "object_key", oldObjectKey, "error", delErr)
			}
		}
	}
	updated, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	dto := toFileDTO(updated)
	return &dto, nil
}

func isTextualBytes(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !utf8.Valid(data) {
		return false
	}
	for _, b := range data {
		if b == 0 {
			return false
		}
	}
	return true
}
