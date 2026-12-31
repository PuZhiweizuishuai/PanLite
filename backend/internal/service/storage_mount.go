package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/storage"
)

// 挂载空间（个人 S3 / OpenList 存储的直览与独立上传）：
// 与「全部文件」的 VFS / 内容寻址对象库相互独立，直接读取 / 写入远端挂载路径下的文件，
// 不写入 files 表、不计入配额 / 回收站 / 分享；浏览、在线预览、下载以外仅提供单独的上传能力，
// 上传保持原始文件名与当前目录路径，不自动重命名、不覆盖同名文件、不提供其它远端管理操作。

const mountPolicySourceMaxLen = 240

// MountEntryDTO 是挂载空间目录中的一个子项。
type MountEntryDTO struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	Kind        string     `json:"kind"` // dir | file
	Size        int64      `json:"size"`
	ModifiedAt  *time.Time `json:"modified_at,omitempty"`
	Extension   string     `json:"extension,omitempty"`
	MimeType    string     `json:"mime_type,omitempty"`
	PreviewKind string     `json:"preview_kind"` // image | video | audio | pdf | text | markdown | none
}

// MountBreadcrumbDTO 是挂载空间面包屑节点。
type MountBreadcrumbDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// MountPolicyDTO 是挂载空间所属个人存储的脱敏摘要信息。
type MountPolicyDTO struct {
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	RootPath   string `json:"root_path"`
	Source     string `json:"source"`
	Uploadable bool   `json:"uploadable"`
}

// MountUploadResult 是 POST /storages/:id/files 的上传结果。
type MountUploadResult struct {
	PolicyID uint64 `json:"policy_id"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
}

// MountContentSaveResult 是 PUT /storages/:id/content 在线编辑保存结果。
type MountContentSaveResult struct {
	PolicyID uint64 `json:"policy_id"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
}

// MountListResult 是 GET /storages/:id/files 的返回。
type MountListResult struct {
	Policy      MountPolicyDTO       `json:"policy"`
	Path        string               `json:"path"`
	Breadcrumbs []MountBreadcrumbDTO `json:"breadcrumbs"`
	Entries     []MountEntryDTO      `json:"entries"`
	Total       int                  `json:"total"`
	Page        int                  `json:"page"`
	PageSize    int                  `json:"page_size"`
}

// MountPreviewDTO 是 GET /storages/:id/preview-url 的返回（结构与文件预览保持一致）。
type MountPreviewDTO struct {
	PolicyID  uint64 `json:"policy_id"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Supported bool   `json:"supported"`
	Mode      string `json:"mode"` // signed | api | none
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	MimeType  string `json:"mime_type"`
	Size      int64  `json:"size"`
}

// MountOpenResult 是挂载空间文件读取流。
type MountOpenResult struct {
	PolicyID uint64
	Path     string
	Name     string
	MimeType string
	Kind     string
	Size     int64
	Reader   io.ReadCloser
}

// normalizeMountPath 规范化挂载空间相对路径：允许空串（根目录），拒绝 .. / 反斜杠 / 控制字符。
func normalizeMountPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if len(p) > 1024 || strings.Contains(p, "\\") {
		return "", validationError("路径非法")
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return "", validationError("路径包含非法字符")
		}
	}
	segments := strings.Split(p, "/")
	clean := make([]string, 0, len(segments))
	for _, seg := range segments {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", validationError("路径非法")
		}
		clean = append(clean, seg)
	}
	return strings.Join(clean, "/"), nil
}

// mountBrowser 校验个人存储归属与启用状态，并返回支持直览的驱动实例。
func (s *StorageService) mountBrowser(ctx context.Context, userID, policyID uint64) (*model.StoragePolicy, storage.MountBrowser, error) {
	p, err := s.findPolicy(ctx, policyID, userID)
	if err != nil {
		return nil, nil, err
	}
	if p.Status != model.PolicyStatusActive {
		return nil, nil, errs.ErrPolicyDisabled
	}
	drv, err := s.drivers.ForPolicy(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	browser, ok := drv.(storage.MountBrowser)
	if !ok {
		return nil, nil, errs.WithMessage(errs.ErrUnsupportedType, "该存储类型不支持直接浏览")
	}
	return p, browser, nil
}

// mountStorageError 将驱动层错误转换为业务错误。
func mountStorageError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrNotFound) {
		return errs.New(errs.CodeFileNotFound, http.StatusNotFound, "文件或目录不存在")
	}
	if errors.Is(err, storage.ErrInvalidKey) {
		return validationError("路径非法")
	}
	var appErr *errs.Error
	if errors.As(err, &appErr) {
		return err
	}
	return errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway, "读取挂载空间失败: "+truncate(err.Error(), 200), err)
}

// validateMountFileName 校验挂载上传的原始文件名：只拒绝非法名称，不做任何改名 / 清理。
func validateMountFileName(name string) error {
	if name == "" || name == "." || name == ".." || strings.TrimSpace(name) == "" {
		return validationError("文件名不能为空或非法")
	}
	if len([]rune(name)) > 255 {
		return validationError("文件名过长")
	}
	if strings.ContainsAny(name, `/\`) {
		return validationError("文件名不能包含路径分隔符")
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return validationError("文件名包含非法字符")
		}
	}
	return nil
}

// UploadMountFile 将文件上传到个人挂载空间的指定目录：严格保持原文件名与当前目录路径，
// 不自动重命名、不改路径、不覆盖已存在的同名文件或目录，也不写入「全部文件」VFS。
func (s *StorageService) UploadMountFile(ctx context.Context, userID, policyID uint64, rawDir, name string, r io.Reader, size int64) (*MountUploadResult, error) {
	p, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	uploader, ok := browser.(storage.MountUploader)
	if !ok {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该存储类型不支持上传")
	}
	dir, err := normalizeMountPath(rawDir)
	if err != nil {
		return nil, err
	}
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
	if p.MaxFileSize > 0 && size > p.MaxFileSize {
		return nil, errs.New(errs.CodeFileTooLarge, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("文件超出该存储允许的单文件大小上限（%d 字节）", p.MaxFileSize))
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
	if _, err := browser.StatMount(ctx, rel); err == nil {
		return nil, conflictError(errs.CodeNameConflict, "目标目录已存在同名文件或文件夹，不会自动重命名或覆盖，请调整后重试")
	} else if !errors.Is(err, storage.ErrNotFound) {
		return nil, mountStorageError(err)
	}

	if err := uploader.PutMount(ctx, rel, r, size); err != nil {
		if errors.Is(err, storage.ErrInvalidKey) {
			return nil, validationError("文件名或上传路径非法")
		}
		if errors.Is(err, storage.ErrSizeMismatch) {
			return nil, validationError("上传数据不完整，请重试")
		}
		return nil, errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway,
			"上传到挂载空间失败: "+truncate(err.Error(), 200), err)
	}
	return &MountUploadResult{PolicyID: policyID, Path: rel, Name: name, Size: size}, nil
}

// SaveMountContent 在线编辑并覆盖挂载空间内的文本 / 代码 / Markdown 文件（≤2MB，UTF-8 文本）。
// 与上传接口不同，编辑保存语义明确为覆盖目标文件；仅允许支持上传的挂载驱动（MountUploader）。
func (s *StorageService) SaveMountContent(ctx context.Context, userID, policyID uint64, rawPath, content string, meta RequestMeta) (*MountContentSaveResult, error) {
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少文件路径")
	}
	p, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	uploader, ok := browser.(storage.MountUploader)
	if !ok {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该存储类型不支持在线编辑")
	}
	info, err := browser.StatMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	if info.IsDir {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持在线编辑")
	}
	name := path.Base(rel)
	mime := mountFileMime(name)
	kind := PreviewKindFor(name, mime)
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持在线编辑，请下载后使用本地应用修改")
	}
	data := []byte(content)
	size := int64(len(data))
	if size > maxTextPreviewBytes {
		return nil, validationError("内容超过 2MB，暂不支持在线保存，请下载后编辑")
	}
	if !isTextualBytes(data) {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "内容不是有效的 UTF-8 文本，无法保存")
	}
	if p.MaxFileSize > 0 && size > p.MaxFileSize {
		return nil, errs.New(errs.CodeFileTooLarge, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("文件超出该存储允许的单文件大小上限（%d 字节）", p.MaxFileSize))
	}
	if err := uploader.PutMount(ctx, rel, bytes.NewReader(data), size); err != nil {
		if errors.Is(err, storage.ErrInvalidKey) {
			return nil, validationError("文件名或保存路径非法")
		}
		if errors.Is(err, storage.ErrSizeMismatch) {
			return nil, validationError("保存数据不完整，请重试")
		}
		return nil, errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway,
			"保存挂载空间文件失败: "+truncate(err.Error(), 200), err)
	}
	writeAudit(ctx, s.store, s.logger, meta, userID, "storage.edit_mount_file", "storage_policy", policyID, map[string]any{
		"path": rel, "size": size,
	})
	return &MountContentSaveResult{PolicyID: policyID, Path: rel, Name: name, Size: size}, nil
}

func mountFileMime(name string) string {
	ext := fileExtension(name)
	if mt, ok := mimeByExt["."+ext]; ok {
		return mt
	}
	switch ext {
	case "avif":
		return "image/avif"
	case "mkv":
		return "video/x-matroska"
	case "m4v":
		return "video/mp4"
	case "flac":
		return "audio/flac"
	case "opus":
		return "audio/ogg"
	case "vtt":
		return "text/vtt"
	case "srt":
		return "text/plain"
	}
	return "application/octet-stream"
}

func toMountEntryDTO(e storage.MountEntry) MountEntryDTO {
	kind := "file"
	if e.IsDir {
		kind = "dir"
	}
	dto := MountEntryDTO{
		Name: e.Name, Path: e.Path, Kind: kind, Size: e.Size,
		PreviewKind: PreviewKindNone,
	}
	if !e.Modified.IsZero() {
		t := e.Modified
		dto.ModifiedAt = &t
	}
	if !e.IsDir {
		ext := fileExtension(e.Name)
		mime := mountFileMime(e.Name)
		dto.Extension = ext
		dto.MimeType = mime
		dto.PreviewKind = PreviewKindFor(e.Name, mime)
	}
	return dto
}

func sortMountEntries(entries []storage.MountEntry, field, order string) {
	field = strings.ToLower(strings.TrimSpace(field))
	desc := strings.EqualFold(strings.TrimSpace(order), "desc")
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		// 文件夹始终排在文件之前，方便导航。
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		cmp := 0
		switch field {
		case "size":
			switch {
			case a.Size < b.Size:
				cmp = -1
			case a.Size > b.Size:
				cmp = 1
			}
		case "modified", "modified_at", "updated_at", "mtime":
			switch {
			case a.Modified.Before(b.Modified):
				cmp = -1
			case a.Modified.After(b.Modified):
				cmp = 1
			}
		default:
			cmp = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		}
		if cmp == 0 {
			cmp = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (s *StorageService) mountPolicyDTO(p *model.StoragePolicy, browser storage.MountBrowser) MountPolicyDTO {
	cfg := decryptPolicyConfig(s.cipher, p.Config)
	source := "-"
	switch p.Driver {
	case model.DriverOpenList:
		base := strings.TrimRight(strVal(cfg["base_url"]), "/")
		mount := strVal(cfg["mount_path"])
		if mount == "" {
			mount = p.RootPath
		}
		if mount == "" {
			mount = "/"
		}
		source = base + " · 挂载 " + mount
	case model.DriverS3:
		ep := strVal(cfg["endpoint"])
		bucket := strVal(cfg["bucket"])
		prefix := strVal(cfg["path_prefix"])
		if prefix == "" {
			prefix = p.RootPath
		}
		source = ep + " / " + bucket
		if prefix != "" {
			source += " · 前缀 " + prefix
		}
	case model.DriverWebDAV:
		base := strings.TrimRight(strVal(cfg["base_url"]), "/")
		mount := strVal(cfg["mount_path"])
		if mount == "" {
			mount = p.RootPath
		}
		if mount == "" {
			mount = "/"
		}
		source = base + " · 挂载 " + mount
	}
	if len(source) > mountPolicySourceMaxLen {
		source = truncate(source, mountPolicySourceMaxLen)
	}
	_, uploadable := browser.(storage.MountUploader)
	return MountPolicyDTO{ID: p.ID, Name: p.Name, Driver: p.Driver, RootPath: p.RootPath, Source: source, Uploadable: uploadable}
}

// ListMountFiles 列出个人挂载空间指定目录下的远端内容（支持关键词过滤、排序与分页）。
func (s *StorageService) ListMountFiles(ctx context.Context, userID, policyID uint64, rawPath, keyword, sortField, order string, page, pageSize int) (*MountListResult, error) {
	p, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	dir, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	entries, err := browser.ListDir(ctx, dir)
	if err != nil {
		return nil, mountStorageError(err)
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	filtered := make([]storage.MountEntry, 0, len(entries))
	for _, e := range entries {
		if kw != "" && !strings.Contains(strings.ToLower(e.Name), kw) {
			continue
		}
		filtered = append(filtered, e)
	}
	sortMountEntries(filtered, sortField, order)
	total := len(filtered)
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 200 {
		pageSize = 200
	}
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	items := make([]MountEntryDTO, 0, end-start)
	for _, e := range filtered[start:end] {
		items = append(items, toMountEntryDTO(e))
	}
	breadcrumbs := []MountBreadcrumbDTO{{Name: p.Name, Path: ""}}
	if dir != "" {
		cur := ""
		for _, seg := range strings.Split(dir, "/") {
			if cur == "" {
				cur = seg
			} else {
				cur += "/" + seg
			}
			breadcrumbs = append(breadcrumbs, MountBreadcrumbDTO{Name: seg, Path: cur})
		}
	}
	return &MountListResult{
		Policy:      s.mountPolicyDTO(p, browser),
		Path:        dir,
		Breadcrumbs: breadcrumbs,
		Entries:     items,
		Total:       total,
		Page:        page,
		PageSize:    pageSize,
	}, nil
}

// MountPreviewURL 返回挂载空间文件的预览方式与地址（图片 / 音视频 / PDF 签名内联，文本 / Markdown 走内容接口）。
func (s *StorageService) MountPreviewURL(ctx context.Context, userID, policyID uint64, rawPath string) (*MountPreviewDTO, error) {
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少文件路径")
	}
	_, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	info, err := browser.StatMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	if info.IsDir {
		return nil, validationError("文件夹不支持在线预览")
	}
	name := path.Base(rel)
	mime := mountFileMime(name)
	kind := PreviewKindFor(name, mime)
	if kind == PreviewKindArchive {
		// 挂载空间暂不支持压缩包在线预览 / 解压，提示下载后查看
		kind = PreviewKindNone
	}
	dto := &MountPreviewDTO{
		PolicyID: policyID, Path: rel, Name: name, Kind: kind,
		MimeType: mime, Size: info.Size, Mode: "none",
	}
	if kind == PreviewKindNone {
		return dto, nil
	}
	dto.Supported = true
	if isRawInlineKind(kind) {
		if s.signer == nil {
			return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "预览签名器未初始化", errors.New("resource signer not configured"))
		}
		exp, sig := s.signer.SignMountPreview(userID, policyID, rel, previewURLTTL)
		dto.Mode = "signed"
		dto.ExpiresAt = exp
		dto.URL = fmt.Sprintf("/api/v1/mount-preview/%d?path=%s&uid=%d&exp=%d&sig=%s",
			policyID, url.QueryEscape(rel), userID, exp, url.QueryEscape(sig))
		return dto, nil
	}
	dto.Mode = "api"
	return dto, nil
}

// VerifyMountPreviewSignature 校验挂载空间内联预览签名。
func (s *StorageService) VerifyMountPreviewSignature(userID, policyID uint64, rawPath string, exp int64, sig string) bool {
	if s.signer == nil {
		return false
	}
	rel, err := normalizeMountPath(rawPath)
	if err != nil || rel == "" {
		return false
	}
	return s.signer.VerifyMountPreview(userID, policyID, rel, exp, sig)
}

// GetMountContent 读取挂载空间中的文本 / 代码 / Markdown 内容（≤2MB，UTF-8 文本）。
func (s *StorageService) GetMountContent(ctx context.Context, userID, policyID uint64, rawPath string) (*ContentResult, error) {
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少文件路径")
	}
	_, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	info, err := browser.StatMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	if info.IsDir {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持内容预览")
	}
	name := path.Base(rel)
	mime := mountFileMime(name)
	kind := PreviewKindFor(name, mime)
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持文本预览，请下载后查看")
	}
	if info.Size > maxTextPreviewBytes {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件超过 2MB，暂不支持在线预览，请下载后查看")
	}
	rc, size, err := browser.OpenMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxTextPreviewBytes+1))
	if err != nil {
		return nil, errs.Wrap(errs.CodeStorageUnreachable, http.StatusBadGateway, "读取挂载文件失败", err)
	}
	if len(data) > maxTextPreviewBytes {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件超过 2MB，暂不支持在线预览，请下载后查看")
	}
	if !isTextualBytes(data) {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件不是有效的 UTF-8 文本，无法在线预览")
	}
	if info.Size <= 0 {
		info.Size = size
	}
	ext := fileExtension(name)
	return &ContentResult{
		Name:      name,
		Kind:      kind,
		Extension: ext,
		Language:  previewLanguage(ext),
		MimeType:  mime,
		Size:      info.Size,
		Content:   string(data),
	}, nil
}

// OpenMountFile 打开挂载空间文件流；inlineOnly=true 时仅允许图片 / 音视频 / PDF 等安全内联类型。
func (s *StorageService) OpenMountFile(ctx context.Context, userID, policyID uint64, rawPath string, inlineOnly bool) (*MountOpenResult, error) {
	rel, err := normalizeMountPath(rawPath)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, validationError("缺少文件路径")
	}
	_, browser, err := s.mountBrowser(ctx, userID, policyID)
	if err != nil {
		return nil, err
	}
	info, err := browser.StatMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	if info.IsDir {
		return nil, validationError("文件夹不支持读取")
	}
	name := path.Base(rel)
	mime := mountFileMime(name)
	kind := PreviewKindFor(name, mime)
	if inlineOnly && !isRawInlineKind(kind) {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该类型不支持内联预览，请下载后查看")
	}
	rc, size, err := browser.OpenMount(ctx, rel)
	if err != nil {
		return nil, mountStorageError(err)
	}
	if size < 0 {
		size = info.Size
	}
	return &MountOpenResult{
		PolicyID: policyID, Path: rel, Name: name, MimeType: mime, Kind: kind,
		Size: size, Reader: rc,
	}, nil
}
