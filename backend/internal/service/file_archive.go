package service

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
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
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

// 压缩包在线预览与解压（docs/01 FR-05 P2、docs/04 §3.3）。
//   - 支持的格式：ZIP、TAR、TAR.GZ / TGZ（标准库原生解析，不引入第三方解压依赖）；
//   - 在线预览：列出压缩包内目录（含隐式目录）、查看文本 / Markdown 原文、内联读取图片 / 音视频 / PDF；
//   - 解压：在指定目录下新建与压缩包同名的文件夹，按压缩包内目录结构写入内容寻址对象库并登记元数据；
//     若压缩包顶层只有一个非空文件夹，则自动去除该层，避免出现「photos/photos」式重复嵌套。
const (
	// maxArchivePreviewNodes 在线预览时最多解析的条目（文件 + 目录）数量，超出后截断并提示。
	maxArchivePreviewNodes = 5000
	// maxArchiveExtractFiles 在线解压允许的最大文件数量，超过时提示下载后本地解压。
	maxArchiveExtractFiles = 5000
	// maxArchiveExtractBytes 在线解压后总字节上限（2GB），超限拒绝，防压缩炸弹与长耗时请求。
	maxArchiveExtractBytes = int64(2) << 30
)

// archiveFormatFor 按文件名判断是否为受支持的压缩包格式；不支持时返回空串。
func archiveFormatFor(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".tar"):
		return "tar"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	}
	return ""
}

// archiveBaseName 取压缩包去掉格式后缀后的默认解压文件夹名称。
func archiveBaseName(name string) string {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".tar.gz", ".tgz", ".tar", ".zip"} {
		if strings.HasSuffix(lower, suffix) && len(name) > len(suffix) {
			if base := strings.TrimSpace(name[:len(name)-len(suffix)]); base != "" {
				return base
			}
		}
	}
	return "解压文件"
}

// ArchiveEntryDTO 是压缩包内一个条目的展示信息。
type ArchiveEntryDTO struct {
	Name           string     `json:"name"`
	Path           string     `json:"path"`
	IsDir          bool       `json:"is_dir"`
	Size           int64      `json:"size"`
	CompressedSize int64      `json:"compressed_size"`
	ModifiedAt     *time.Time `json:"modified_at,omitempty"`
	// PreviewKind 为条目可用的在线预览类型（image/video/audio/pdf/text/markdown/none）。
	PreviewKind string `json:"preview_kind"`
}

// ArchiveListResult 是 GET /files/:id/archive 的返回：当前目录条目与整包统计。
type ArchiveListResult struct {
	FileID         uint64            `json:"file_id"`
	Name           string            `json:"name"`
	Format         string            `json:"format"`
	Path           string            `json:"path"`
	Entries        []ArchiveEntryDTO `json:"entries"`
	Total          int               `json:"total"`
	TotalEntries   int               `json:"total_entries"`
	TotalDirs      int               `json:"total_dirs"`
	TotalSize      int64             `json:"total_size"`
	CompressedSize int64             `json:"compressed_size"`
	// Skipped 为无法安全解码 / 非普通文件而被忽略的条目数。
	Skipped int `json:"skipped"`
	// Truncated 表示压缩包条目数超过预览上限，仅展示前 maxArchivePreviewNodes 个条目。
	Truncated bool `json:"truncated"`
}

// ArchiveContentResult 是 GET /files/:id/archive/content 的返回：压缩包内文本 / 代码 / Markdown 原文。
type ArchiveContentResult struct {
	FileID      uint64 `json:"file_id"`
	ArchivePath string `json:"archive_path"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Extension   string `json:"extension"`
	Language    string `json:"language"`
	MimeType    string `json:"mime_type"`
	Size        int64  `json:"size"`
	Content     string `json:"content"`
}

// ArchiveOpenResult 是读取压缩包内单个文件字节流的句柄，调用方负责 Close。
type ArchiveOpenResult struct {
	File     *model.File
	Entry    archiveEntry
	Kind     string
	MimeType string
	Size     int64
	Reader   io.ReadCloser
}

// ExtractArchiveInput 是 POST /files/:id/extract 输入。
type ExtractArchiveInput struct {
	// TargetParentID 目标父文件夹（0 表示根目录），解压会在该目录下新建一个文件夹。
	TargetParentID uint64
	// TargetName 新建文件夹名称，留空时使用压缩包同名（去除格式后缀）。
	TargetName string
}

// ExtractArchiveResult 是解压结果。
type ExtractArchiveResult struct {
	Folder         *FileDTO `json:"folder"`
	ExtractedFiles int      `json:"extracted_files"`
	ExtractedDirs  int      `json:"extracted_dirs"`
	Skipped        int      `json:"skipped"`
	TotalBytes     int64    `json:"total_bytes"`
	// RootStripped 为被自动去除的顶层单一文件夹名（未去除时为空）。
	RootStripped string `json:"root_stripped,omitempty"`
}

// ---------- 归档读取抽象 ----------

type archiveEntry struct {
	Path           string
	IsDir          bool
	Size           int64
	CompressedSize int64
	Modified       time.Time
}

type archiveRawEntry struct {
	Name           string
	IsDir          bool
	IsRegular      bool
	Size           int64
	CompressedSize int64
	Modified       time.Time
	Reader         io.Reader
}

var errStopArchiveWalk = errors.New("archive: stop walk")

var errArchiveEntryNotFound = errs.WithMessage(errs.ErrFileNotFound, "压缩包内文件不存在")

type archiveHandle struct {
	format  string
	walk    func(fn func(archiveRawEntry) error) error
	open    func(target string) (archiveEntry, io.ReadCloser, error)
	closeFn func() error
}

func (h *archiveHandle) Close() error {
	if h != nil && h.closeFn != nil {
		return h.closeFn()
	}
	return nil
}

// normalizeArchiveEntryName 规范化压缩包内条目路径：
// 统一为 "/" 分隔、去除 . 段与首尾空段；拒绝绝对路径、盘符与任何 ".." 段，防止 Zip Slip 路径穿越。
func normalizeArchiveEntryName(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	s := strings.ReplaceAll(raw, "\\", "/")
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "/") {
		return "", false
	}
	if len(s) >= 2 && s[1] == ':' {
		return "", false
	}
	parts := strings.Split(s, "/")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", false
		}
		name, err := cleanEntryName(part)
		if err != nil {
			return "", false
		}
		cleaned = append(cleaned, name)
	}
	if len(cleaned) == 0 {
		return "", false
	}
	return strings.Join(cleaned, "/"), true
}

// zipEntryName 解码 ZIP 条目名：Windows 常见 GBK 编码（未设置 UTF-8 标志位）自动按 GBK 转为 UTF-8。
func zipEntryName(f *zip.File) string {
	name := f.Name
	if utf8.ValidString(name) {
		return name
	}
	if decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes([]byte(name)); err == nil && utf8.Valid(decoded) {
		return string(decoded)
	}
	return name
}

func isZipDir(f *zip.File) bool {
	return f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
}

func isZipRegular(f *zip.File) bool {
	mode := f.Mode()
	return mode&os.ModeType == 0
}

func zipEntryMeta(f *zip.File, norm string) archiveEntry {
	return archiveEntry{
		Path:           norm,
		IsDir:          isZipDir(f),
		Size:           int64(f.UncompressedSize64),
		CompressedSize: int64(f.CompressedSize64),
		Modified:       f.Modified,
	}
}

type tarStreamCloser struct {
	rc io.Closer
	gz *gzip.Reader
}

func (t *tarStreamCloser) Close() error {
	var first error
	if t.gz != nil {
		if err := t.gz.Close(); err != nil {
			first = err
		}
	}
	if err := t.rc.Close(); err != nil && first == nil {
		first = err
	}
	return first
}

type ownedTarReader struct {
	io.Reader
	stream io.Closer
}

func (r *ownedTarReader) Close() error { return r.stream.Close() }

type archiveEntryReader struct {
	io.ReadCloser
	handle *archiveHandle
	once   bool
}

func (r *archiveEntryReader) Close() error {
	first := r.ReadCloser.Close()
	if !r.once {
		r.once = true
		if err := r.handle.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// openArchiveHandle 打开压缩包（ZIP 支持本地流直接随机读，非可寻址驱动先落临时文件；TAR 按需流式扫描）。
func (s *FileService) openArchiveHandle(ctx context.Context, f *model.File, driver storage.Driver) (*archiveHandle, error) {
	format := archiveFormatFor(f.Name)
	switch format {
	case "zip":
		return s.openZipArchiveHandle(ctx, f, driver)
	case "tar", "tar.gz":
		return s.openTarArchiveHandle(ctx, f, driver, format), nil
	default:
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该压缩包格式暂不支持在线预览，请下载后查看")
	}
}

func (s *FileService) openZipArchiveHandle(ctx context.Context, f *model.File, driver storage.Driver) (*archiveHandle, error) {
	rc, err := driver.Get(ctx, f.ObjectKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, errs.ErrFileNotFound
		}
		return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取压缩包失败", err)
	}
	var closers []io.Closer
	var tmpPath string
	cleanup := func() error {
		var first error
		for _, c := range closers {
			if err := c.Close(); err != nil && first == nil {
				first = err
			}
		}
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
		return first
	}

	var ra io.ReaderAt
	var size int64
	if r, ok := rc.(io.ReaderAt); ok && f.Size > 0 {
		ra = r
		size = f.Size
		closers = append(closers, rc)
	} else {
		tmp, spoolErr := s.spoolArchiveToTemp(ctx, rc)
		_ = rc.Close()
		if spoolErr != nil {
			return nil, spoolErr
		}
		tmpPath = tmp.Name()
		closers = append(closers, tmp)
		ra = tmp
		if info, statErr := tmp.Stat(); statErr == nil {
			size = info.Size()
		}
	}
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		_ = cleanup()
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "压缩包无法解析，文件可能已损坏或不是有效的 ZIP")
	}
	for _, zf := range zr.File {
		if zf.Flags&0x1 != 0 {
			_ = cleanup()
			return nil, errs.WithMessage(errs.ErrUnsupportedType, "该压缩包已加密，暂不支持在线预览与解压，请下载后查看")
		}
	}

	handle := &archiveHandle{format: "zip"}
	handle.walk = func(fn func(archiveRawEntry) error) error {
		for _, zf := range zr.File {
			if err := ctx.Err(); err != nil {
				return err
			}
			dir := isZipDir(zf)
			regular := !dir && isZipRegular(zf)
			raw := archiveRawEntry{
				Name:           zipEntryName(zf),
				IsDir:          dir,
				IsRegular:      regular,
				Size:           int64(zf.UncompressedSize64),
				CompressedSize: int64(zf.CompressedSize64),
				Modified:       zf.Modified,
			}
			if !regular {
				if err := fn(raw); err != nil {
					if errors.Is(err, errStopArchiveWalk) {
						return nil
					}
					return err
				}
				continue
			}
			entryRC, openErr := zf.Open()
			if openErr != nil {
				return errs.WithMessage(errs.ErrUnsupportedType, "读取压缩包内容失败，文件可能已损坏")
			}
			raw.Reader = entryRC
			cbErr := fn(raw)
			_ = entryRC.Close()
			if errors.Is(cbErr, errStopArchiveWalk) {
				return nil
			}
			if cbErr != nil {
				return cbErr
			}
		}
		return nil
	}
	handle.open = func(target string) (archiveEntry, io.ReadCloser, error) {
		for _, zf := range zr.File {
			dir := isZipDir(zf)
			if dir {
				continue
			}
			norm, ok := normalizeArchiveEntryName(zipEntryName(zf))
			if !ok || norm != target {
				continue
			}
			if !isZipRegular(zf) {
				return archiveEntry{}, nil, errs.WithMessage(errs.ErrUnsupportedType, "该压缩包条目不是普通文件，暂不支持读取")
			}
			entryRC, openErr := zf.Open()
			if openErr != nil {
				return archiveEntry{}, nil, errs.WithMessage(errs.ErrUnsupportedType, "读取压缩包内容失败，文件可能已损坏")
			}
			return zipEntryMeta(zf, norm), entryRC, nil
		}
		return archiveEntry{}, nil, errArchiveEntryNotFound
	}
	handle.closeFn = cleanup
	return handle, nil
}

func (s *FileService) spoolArchiveToTemp(ctx context.Context, r io.Reader) (*os.File, error) {
	dir := filepath.Join(s.tempRoot(), "archives")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建压缩包临时目录失败", err)
	}
	tmp, err := os.CreateTemp(dir, "arc-*.tmp")
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建压缩包临时文件失败", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	buf := make([]byte, 256*1024)
	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return nil, err
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			if _, writeErr := tmp.Write(buf[:n]); writeErr != nil {
				cleanup()
				return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "缓存压缩包失败", writeErr)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			return nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取压缩包失败", readErr)
		}
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "读取压缩包失败", err)
	}
	return tmp, nil
}

func (s *FileService) openTarArchiveHandle(ctx context.Context, f *model.File, driver storage.Driver, format string) *archiveHandle {
	openStream := func() (*tarStreamCloser, *tar.Reader, error) {
		rc, err := driver.Get(ctx, f.ObjectKey)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return nil, nil, errs.ErrFileNotFound
			}
			return nil, nil, errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "读取压缩包失败", err)
		}
		stream := &tarStreamCloser{rc: rc}
		var r io.Reader = rc
		if format == "tar.gz" {
			gz, gzErr := gzip.NewReader(rc)
			if gzErr != nil {
				_ = rc.Close()
				return nil, nil, errs.WithMessage(errs.ErrUnsupportedType, "压缩包无法解析，文件可能已损坏或不是有效的 GZIP")
			}
			stream.gz = gz
			r = gz
		}
		return stream, tar.NewReader(r), nil
	}

	handle := &archiveHandle{format: format}
	handle.walk = func(fn func(archiveRawEntry) error) error {
		stream, tr, err := openStream()
		if err != nil {
			return err
		}
		defer func() { _ = stream.Close() }()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			hdr, nextErr := tr.Next()
			if nextErr == io.EOF {
				return nil
			}
			if nextErr != nil {
				return errs.WithMessage(errs.ErrUnsupportedType, "压缩包无法解析，文件可能已损坏")
			}
			isDir := hdr.Typeflag == tar.TypeDir || strings.HasSuffix(hdr.Name, "/")
			regular := (hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA) && !isDir
			raw := archiveRawEntry{
				Name:      hdr.Name,
				IsDir:     isDir,
				IsRegular: regular,
				Size:      hdr.Size,
				Modified:  hdr.ModTime,
			}
			if regular {
				raw.Reader = tr
			}
			if err := fn(raw); err != nil {
				if errors.Is(err, errStopArchiveWalk) {
					return nil
				}
				return err
			}
		}
	}
	handle.open = func(target string) (archiveEntry, io.ReadCloser, error) {
		stream, tr, err := openStream()
		if err != nil {
			return archiveEntry{}, nil, err
		}
		for {
			hdr, nextErr := tr.Next()
			if nextErr == io.EOF {
				_ = stream.Close()
				return archiveEntry{}, nil, errArchiveEntryNotFound
			}
			if nextErr != nil {
				_ = stream.Close()
				return archiveEntry{}, nil, errs.WithMessage(errs.ErrUnsupportedType, "压缩包无法解析，文件可能已损坏")
			}
			norm, ok := normalizeArchiveEntryName(hdr.Name)
			if !ok || norm != target {
				continue
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				_ = stream.Close()
				return archiveEntry{}, nil, errs.WithMessage(errs.ErrUnsupportedType, "该压缩包条目不是普通文件，暂不支持读取")
			}
			return archiveEntry{Path: norm, Size: hdr.Size, Modified: hdr.ModTime}, &ownedTarReader{Reader: tr, stream: stream}, nil
		}
	}
	handle.closeFn = func() error { return nil }
	return handle
}

// ---------- 目录树 ----------

type archiveNode struct {
	name       string
	path       string
	isDir      bool
	size       int64
	compressed int64
	modified   time.Time
	children   map[string]*archiveNode
	rel        string
	processed  bool
}

type archiveTree struct {
	root       *archiveNode
	maxNodes   int
	nodes      int
	totalFiles int
	totalDirs  int
	totalSize  int64
	skipped    int
	truncated  bool
}

func newArchiveTree(maxNodes int) *archiveTree {
	return &archiveTree{
		root:     &archiveNode{path: "", isDir: true, children: map[string]*archiveNode{}},
		maxNodes: maxNodes,
	}
}

func (t *archiveTree) ensureDir(segments []string) (*archiveNode, bool) {
	cur := t.root
	for _, seg := range segments {
		nextPath := seg
		if cur.path != "" {
			nextPath = cur.path + "/" + seg
		}
		child, exists := cur.children[seg]
		if !exists {
			if t.nodes >= t.maxNodes {
				t.truncated = true
				return nil, false
			}
			child = &archiveNode{name: seg, path: nextPath, isDir: true, children: map[string]*archiveNode{}}
			cur.children[seg] = child
			t.nodes++
			t.totalDirs++
		} else if !child.isDir {
			return nil, false
		}
		cur = child
	}
	return cur, true
}

func (t *archiveTree) addEntry(e archiveEntry) bool {
	segs := strings.Split(e.Path, "/")
	if e.IsDir {
		node, ok := t.ensureDir(segs)
		if !ok {
			return false
		}
		if !e.Modified.IsZero() {
			node.modified = e.Modified
		}
		return true
	}
	parent, ok := t.ensureDir(segs[:len(segs)-1])
	if !ok {
		return false
	}
	name := segs[len(segs)-1]
	if _, exists := parent.children[name]; exists {
		// 同名重复条目 / 文件与目录冲突：保留先出现的节点，其余忽略
		return false
	}
	if t.nodes >= t.maxNodes {
		t.truncated = true
		return false
	}
	parent.children[name] = &archiveNode{
		name:       name,
		path:       e.Path,
		isDir:      false,
		size:       e.Size,
		compressed: e.CompressedSize,
		modified:   e.Modified,
	}
	t.nodes++
	t.totalFiles++
	t.totalSize += e.Size
	return true
}

func (t *archiveTree) lookup(p string) *archiveNode {
	cur := t.root
	for _, seg := range strings.Split(p, "/") {
		child, ok := cur.children[seg]
		if !ok {
			return nil
		}
		cur = child
	}
	return cur
}

func (n *archiveNode) sortedChildren() []*archiveNode {
	children := make([]*archiveNode, 0, len(n.children))
	for _, child := range n.children {
		children = append(children, child)
	}
	sort.Slice(children, func(i, j int) bool {
		if children[i].isDir != children[j].isDir {
			return children[i].isDir // 目录优先
		}
		li, lj := strings.ToLower(children[i].name), strings.ToLower(children[j].name)
		if li != lj {
			return li < lj
		}
		return children[i].name < children[j].name
	})
	return children
}

func buildArchiveTree(ctx context.Context, h *archiveHandle, maxNodes int) (*archiveTree, error) {
	tree := newArchiveTree(maxNodes)
	err := h.walk(func(raw archiveRawEntry) error {
		if tree.truncated {
			return errStopArchiveWalk
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		norm, ok := normalizeArchiveEntryName(raw.Name)
		if !ok || (!raw.IsDir && !raw.IsRegular) {
			tree.skipped++
			return nil
		}
		entry := archiveEntry{
			Path:           norm,
			IsDir:          raw.IsDir,
			Size:           raw.Size,
			CompressedSize: raw.CompressedSize,
			Modified:       raw.Modified,
		}
		if !tree.addEntry(entry) {
			if tree.truncated {
				return errStopArchiveWalk
			}
			tree.skipped++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tree, nil
}

// prepareArchive 校验隐私门禁与所有权，并打开压缩包读取句柄。
func (s *FileService) prepareArchive(ctx context.Context, userID, id uint64) (*model.File, *archiveHandle, error) {
	if checker, err := s.privacyChecker(ctx, userID); err != nil {
		return nil, nil, err
	} else if checker != nil {
		if err := checker.EnsureNode(ctx, id); err != nil {
			return nil, nil, err
		}
	}
	f, err := s.store.Files.FindByIDForUser(ctx, userID, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, nil, errs.ErrFileNotFound
		}
		return nil, nil, err
	}
	if f.Kind != model.FileKindFile {
		return nil, nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持在线预览")
	}
	if archiveFormatFor(f.Name) == "" {
		return nil, nil, errs.WithMessage(errs.ErrUnsupportedType, "该文件不是支持的压缩包格式")
	}
	if f.ObjectKey == "" {
		return nil, nil, errs.ErrFileNotFound
	}
	driver, _, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, nil, err
	}
	handle, err := s.openArchiveHandle(ctx, f, driver)
	if err != nil {
		return nil, nil, err
	}
	if at, touchErr := s.touchAccessed(ctx, f.ID); touchErr == nil {
		f.LastAccessedAt = &at
	}
	return f, handle, nil
}

// ListArchive 列出压缩包内指定目录（rawPath 为空表示根目录）的直接子项与整包统计。
func (s *FileService) ListArchive(ctx context.Context, userID, id uint64, rawPath string) (*ArchiveListResult, error) {
	f, handle, err := s.prepareArchive(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = handle.Close() }()
	tree, err := buildArchiveTree(ctx, handle, maxArchivePreviewNodes)
	if err != nil {
		return nil, err
	}
	dirPath := ""
	if strings.TrimSpace(rawPath) != "" {
		p, ok := normalizeArchiveEntryName(rawPath)
		if !ok {
			return nil, validationError("无效的压缩包内路径")
		}
		dirPath = p
	}
	node := tree.root
	if dirPath != "" {
		node = tree.lookup(dirPath)
		if node == nil {
			return nil, errs.WithMessage(errs.ErrFileNotFound, "压缩包内路径不存在")
		}
		if !node.isDir {
			return nil, validationError("路径不是文件夹")
		}
	}
	children := node.sortedChildren()
	entries := make([]ArchiveEntryDTO, 0, len(children))
	for _, child := range children {
		dto := ArchiveEntryDTO{
			Name:           child.name,
			Path:           child.path,
			IsDir:          child.isDir,
			Size:           child.size,
			CompressedSize: child.compressed,
			PreviewKind:    PreviewKindNone,
		}
		if !child.modified.IsZero() {
			m := child.modified
			dto.ModifiedAt = &m
		}
		if !child.isDir {
			kind := PreviewKindFor(child.name, "")
			if kind == PreviewKindArchive {
				// 不支持在压缩包内继续嵌套预览压缩包
				kind = PreviewKindNone
			}
			dto.PreviewKind = kind
		}
		entries = append(entries, dto)
	}
	return &ArchiveListResult{
		FileID:         f.ID,
		Name:           f.Name,
		Format:         archiveFormatFor(f.Name),
		Path:           dirPath,
		Entries:        entries,
		Total:          len(entries),
		TotalEntries:   tree.totalFiles,
		TotalDirs:      tree.totalDirs,
		TotalSize:      tree.totalSize,
		CompressedSize: f.Size,
		Skipped:        tree.skipped,
		Truncated:      tree.truncated,
	}, nil
}

// GetArchiveContent 读取压缩包内文本 / 代码 / Markdown 文件原文（≤2MB，UTF-8 文本）。
func (s *FileService) GetArchiveContent(ctx context.Context, userID, id uint64, rawPath string) (*ArchiveContentResult, error) {
	target, ok := normalizeArchiveEntryName(rawPath)
	if !ok {
		return nil, validationError("缺少或无效的压缩包内路径")
	}
	name := path.Base(target)
	kind := PreviewKindFor(name, "")
	if kind != PreviewKindText && kind != PreviewKindMarkdown {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该压缩包内文件不支持文本预览，请下载后查看")
	}
	f, handle, err := s.prepareArchive(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = handle.Close() }()

	var data []byte
	var entrySize int64
	found := false
	walkErr := handle.walk(func(raw archiveRawEntry) error {
		if raw.IsDir || !raw.IsRegular || raw.Reader == nil {
			return nil
		}
		norm, ok := normalizeArchiveEntryName(raw.Name)
		if !ok || norm != target {
			return nil
		}
		found = true
		entrySize = raw.Size
		if raw.Size > maxTextPreviewBytes {
			return errs.WithMessage(errs.ErrUnsupportedType, "文件超过 2MB，暂不支持在线预览，请下载后查看")
		}
		buf, readErr := io.ReadAll(io.LimitReader(raw.Reader, maxTextPreviewBytes+1))
		if readErr != nil {
			return errs.WithMessage(errs.ErrUnsupportedType, "读取压缩包内文件失败，文件可能已损坏")
		}
		if len(buf) > maxTextPreviewBytes {
			return errs.WithMessage(errs.ErrUnsupportedType, "文件超过 2MB，暂不支持在线预览，请下载后查看")
		}
		data = buf
		return errStopArchiveWalk
	})
	if walkErr != nil {
		return nil, walkErr
	}
	if !found {
		return nil, errArchiveEntryNotFound
	}
	if !isTextualBytes(data) {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件不是有效的 UTF-8 文本，无法在线预览")
	}
	if entrySize <= 0 {
		entrySize = int64(len(data))
	}
	ext := fileExtension(name)
	return &ArchiveContentResult{
		FileID:      f.ID,
		ArchivePath: target,
		Name:        name,
		Kind:        kind,
		Extension:   ext,
		Language:    previewLanguage(ext),
		MimeType:    detectMimeType(name, data),
		Size:        entrySize,
		Content:     string(data),
	}, nil
}

// OpenArchiveEntry 打开压缩包内单个文件的字节流；inlineOnly=true 时仅允许图片（不含 SVG）/ 音视频 / PDF。
func (s *FileService) OpenArchiveEntry(ctx context.Context, userID, id uint64, rawPath string, inlineOnly bool) (*ArchiveOpenResult, error) {
	target, ok := normalizeArchiveEntryName(rawPath)
	if !ok {
		return nil, validationError("缺少或无效的压缩包内路径")
	}
	f, handle, err := s.prepareArchive(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	entry, rc, err := handle.open(target)
	if err != nil {
		_ = handle.Close()
		return nil, err
	}
	name := path.Base(target)
	kind := PreviewKindFor(name, "")
	if inlineOnly && !isRawInlineKind(kind) {
		_ = rc.Close()
		_ = handle.Close()
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该压缩包内文件不支持内联预览，请下载后查看")
	}
	return &ArchiveOpenResult{
		File:     f,
		Entry:    entry,
		Kind:     kind,
		MimeType: detectMimeType(name, nil),
		Size:     entry.Size,
		Reader:   &archiveEntryReader{ReadCloser: rc, handle: handle},
	}, nil
}

// ExtractArchive 在线解压：在目标目录下新建文件夹并按压缩包内目录结构写入文件与元数据。
// 安全与配额：跳过非法路径 / 非普通文件条目（防 Zip Slip 与符号链接）；校验单文件与总大小上限；
// 事务内扣减配额，失败时清理本次新落盘且无引用的对象；同名目录自动追加序号，不覆盖既有文件。
func (s *FileService) ExtractArchive(ctx context.Context, userID, id uint64, meta RequestMeta, in ExtractArchiveInput) (*ExtractArchiveResult, error) {
	checker, err := s.privacyChecker(ctx, userID)
	if err != nil {
		return nil, err
	}
	if checker != nil {
		if err := checker.EnsureNode(ctx, id); err != nil {
			return nil, err
		}
		if err := checker.EnsureParent(ctx, in.TargetParentID); err != nil {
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
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "文件夹不支持解压")
	}
	if archiveFormatFor(f.Name) == "" {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "该文件不是支持的压缩包格式，请下载后使用本地工具解压")
	}
	if f.ObjectKey == "" {
		return nil, errs.ErrFileNotFound
	}
	parent, err := s.resolveParent(ctx, s.store, userID, in.TargetParentID)
	if err != nil {
		return nil, err
	}
	folderName := strings.TrimSpace(in.TargetName)
	if folderName == "" {
		folderName = archiveBaseName(f.Name)
	}
	folderName, err = cleanEntryName(folderName)
	if err != nil {
		return nil, err
	}

	archiveDriver, _, err := s.driverForPolicy(ctx, s.store, f.PolicyID)
	if err != nil {
		return nil, err
	}
	handle, err := s.openArchiveHandle(ctx, f, archiveDriver)
	if err != nil {
		return nil, err
	}
	defer func() { _ = handle.Close() }()

	tree, err := buildArchiveTree(ctx, handle, maxArchiveExtractFiles)
	if err != nil {
		return nil, err
	}
	if tree.truncated {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, fmt.Sprintf("压缩包内条目超过 %d 个，暂不支持在线解压，请下载后使用本地工具解压", maxArchiveExtractFiles))
	}
	if tree.totalSize > maxArchiveExtractBytes {
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "压缩包解压后超过 2GB，暂不支持在线解压，请下载后使用本地工具解压")
	}

	// 顶层只有一个非空文件夹时自动去除该层，避免重复嵌套
	contentRoot := tree.root
	stripRoot := ""
	if len(tree.root.children) == 1 {
		for _, only := range tree.root.children {
			if only.isDir && len(only.children) > 0 {
				contentRoot = only
				stripRoot = only.path
			}
		}
	}
	var dirs []*archiveNode
	files := map[string]*archiveNode{}
	var assignPaths func(n *archiveNode, prefix string)
	assignPaths = func(n *archiveNode, prefix string) {
		for _, ch := range n.sortedChildren() {
			rel := ch.name
			if prefix != "" {
				rel = prefix + "/" + ch.name
			}
			ch.rel = rel
			if ch.isDir {
				dirs = append(dirs, ch)
				assignPaths(ch, rel)
			} else {
				files[ch.path] = ch
			}
		}
	}
	assignPaths(contentRoot, "")

	user, err := s.store.Users.FindByID(ctx, userID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUserNotFound
		}
		return nil, err
	}
	policy, err := s.resolveUploadPolicy(ctx, user, 0, parent, tree.totalSize)
	if err != nil {
		return nil, err
	}
	targetDriver, err := s.drivers.ForPolicy(ctx, policy)
	if err != nil {
		return nil, err
	}
	maxFileSize := effectiveMaxFileSize(s.uploadCfg(), policy)
	for _, node := range files {
		if node.size > maxFileSize {
			return nil, errs.WithMessage(errs.ErrUnsupportedType, fmt.Sprintf("压缩包内文件「%s」超过单文件大小上限", node.name))
		}
	}
	if err := requireQuota(ctx, s.store, userID, policy.ID, tree.totalSize); err != nil {
		return nil, err
	}

	tmpDir := filepath.Join(s.tempRoot(), "archives")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建解压临时目录失败", err)
	}

	type extractedFile struct {
		node      *archiveNode
		rel       string
		objectKey string
		hash      string
		size      int64
		mimeType  string
		thumb     bool
	}
	type newObject struct {
		key  string
		hash string
	}
	extracted := make([]*extractedFile, 0, len(files))
	createdObjects := map[string]string{} // hash|size -> objectKey（同一压缩包内去重）
	var newlyPut []newObject
	var actualBytes int64
	processed := 0

	cleanupNewObjects := func() {
		for _, obj := range newlyPut {
			if refs, countErr := s.store.Files.CountObjectRefs(ctx, policy.ID, obj.hash); countErr == nil && refs == 0 {
				safeDeleteObject(ctx, targetDriver, obj.key)
			}
		}
	}

	walkErr := handle.walk(func(raw archiveRawEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if raw.IsDir || !raw.IsRegular || raw.Reader == nil {
			return nil
		}
		norm, ok := normalizeArchiveEntryName(raw.Name)
		if !ok {
			return nil
		}
		node := files[norm]
		if node == nil || node.processed {
			return nil
		}
		node.processed = true
		processed++

		tmp, tmpErr := os.CreateTemp(tmpDir, "entry-*.tmp")
		if tmpErr != nil {
			return errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "创建解压临时文件失败", tmpErr)
		}
		tmpPath := tmp.Name()
		cleanupTmp := func() {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
		hasher := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(raw.Reader, maxFileSize+1))
		if copyErr != nil {
			cleanupTmp()
			return errs.WithMessage(errs.ErrUnsupportedType, "解压失败：压缩包内容读取错误，文件可能已损坏")
		}
		if n > maxFileSize {
			cleanupTmp()
			return errs.WithMessage(errs.ErrUnsupportedType, fmt.Sprintf("解压失败：压缩包内文件「%s」超过单文件大小上限", node.name))
		}
		actualBytes += n
		if actualBytes > maxArchiveExtractBytes {
			cleanupTmp()
			return errs.WithMessage(errs.ErrUnsupportedType, "压缩包解压后超过 2GB，暂不支持在线解压，请下载后使用本地工具解压")
		}
		if syncErr := tmp.Sync(); syncErr != nil {
			cleanupTmp()
			return errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "写入解压临时文件失败", syncErr)
		}
		if _, seekErr := tmp.Seek(0, io.SeekStart); seekErr != nil {
			cleanupTmp()
			return errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "读取解压临时文件失败", seekErr)
		}
		sample := make([]byte, 512)
		readN, _ := tmp.Read(sample)
		if _, seekErr := tmp.Seek(0, io.SeekStart); seekErr != nil {
			cleanupTmp()
			return errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "读取解压临时文件失败", seekErr)
		}
		mimeType := detectMimeType(node.name, sample[:readN])
		hashHex := hex.EncodeToString(hasher.Sum(nil))

		dedupeKey := fmt.Sprintf("%s|%d", hashHex, n)
		objectKey, reused := createdObjects[dedupeKey]
		if !reused {
			ref, refErr := s.store.Files.FindObjectRef(ctx, policy.ID, hashHex, n)
			if refErr != nil && !repository.IsNotFound(refErr) {
				cleanupTmp()
				return refErr
			}
			if refErr == nil && ref.ObjectKey != "" {
				if info, statErr := targetDriver.Stat(ctx, ref.ObjectKey); statErr == nil && info.Size == n {
					objectKey = ref.ObjectKey
					reused = true
				} else if statErr != nil && !isStorageNotFound(statErr) {
					cleanupTmp()
					return errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用", statErr)
				}
			}
		}
		if !reused {
			objectKey = storage.ObjectKeyWithExt(policy.ID, hashHex, storage.ExtFromFileName(node.name))
			if info, statErr := targetDriver.Stat(ctx, objectKey); statErr == nil && info.Size == n {
				reused = true
			} else if statErr != nil && !isStorageNotFound(statErr) {
				cleanupTmp()
				return errs.Wrap(errs.CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用", statErr)
			}
		}
		if !reused {
			if putErr := targetDriver.Put(ctx, objectKey, tmp, n); putErr != nil {
				cleanupTmp()
				return errs.Wrap(errs.CodeInternal, http.StatusInternalServerError, "保存解压文件对象失败", putErr)
			}
			newlyPut = append(newlyPut, newObject{key: objectKey, hash: hashHex})
		}
		cleanupTmp()
		createdObjects[dedupeKey] = objectKey
		extracted = append(extracted, &extractedFile{node: node, rel: node.rel, objectKey: objectKey, hash: hashHex, size: n, mimeType: mimeType})
		if processed >= len(files) {
			return errStopArchiveWalk
		}
		return nil
	})
	if walkErr != nil {
		cleanupNewObjects()
		return nil, walkErr
	}
	if processed != len(files) {
		cleanupNewObjects()
		return nil, errs.WithMessage(errs.ErrUnsupportedType, "解压失败：压缩包内容不完整，文件可能已损坏")
	}
	// 缩略图开关需查询系统设置，必须在事务外完成，避免 SQLite 单连接下事务内外互相等待
	for _, ef := range extracted {
		ef.thumb = s.ShouldScheduleThumbnail(ctx, ef.node.name, ef.mimeType)
	}

	now := time.Now()
	var folderID uint64
	var finalName string
	var thumbIDs []uint64
	txErr := s.store.Transaction(ctx, func(tx *repository.Store) error {
		if _, err := s.resolveParent(ctx, tx, userID, in.TargetParentID); err != nil {
			return err
		}
		name, err := resolveAvailableName(ctx, tx, userID, in.TargetParentID, folderName, model.FileKindDir, nil)
		if err != nil {
			return err
		}
		finalName = name
		if err := consumeQuota(ctx, tx, userID, policy.ID, actualBytes); err != nil {
			return err
		}
		folder := &model.File{
			UserID:    userID,
			PolicyID:  policy.ID,
			ParentID:  in.TargetParentID,
			Name:      finalName,
			Kind:      model.FileKindDir,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := tx.Files.Create(ctx, folder); err != nil {
			return err
		}
		folderID = folder.ID
		dirIDs := map[string]uint64{"": folder.ID}
		for _, d := range dirs {
			parentRel := path.Dir(d.rel)
			if parentRel == "." {
				parentRel = ""
			}
			parentID, ok := dirIDs[parentRel]
			if !ok {
				return fmt.Errorf("解压目录结构异常: %s", d.rel)
			}
			row := &model.File{
				UserID:    userID,
				PolicyID:  policy.ID,
				ParentID:  parentID,
				Name:      d.name,
				Kind:      model.FileKindDir,
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := tx.Files.Create(ctx, row); err != nil {
				return err
			}
			dirIDs[d.rel] = row.ID
		}
		for _, ef := range extracted {
			parentRel := path.Dir(ef.rel)
			if parentRel == "." {
				parentRel = ""
			}
			parentID, ok := dirIDs[parentRel]
			if !ok {
				return fmt.Errorf("解压目录结构异常: %s", ef.rel)
			}
			thumbStatus := ""
			if ef.thumb {
				thumbStatus = model.ThumbnailStatusPending
			}
			hashCopy := ef.hash
			row := &model.File{
				UserID:          userID,
				PolicyID:        policy.ID,
				ParentID:        parentID,
				Name:            ef.node.name,
				Kind:            model.FileKindFile,
				Size:            ef.size,
				SHA256:          &hashCopy,
				ObjectKey:       ef.objectKey,
				ThumbnailStatus: thumbStatus,
				MimeType:        ef.mimeType,
				Extension:       fileExtension(ef.node.name),
				CreatedAt:       now,
				UpdatedAt:       now,
				LastAccessedAt:  &now,
			}
			if err := tx.Files.Create(ctx, row); err != nil {
				return err
			}
			if thumbStatus == model.ThumbnailStatusPending {
				thumbIDs = append(thumbIDs, row.ID)
			}
		}
		writeAudit(ctx, tx, s.logger, meta, userID, "file.extract", "file", folder.ID, map[string]any{
			"archive_id":   f.ID,
			"archive_name": f.Name,
			"folder_name":  finalName,
			"files":        len(extracted),
			"dirs":         len(dirs),
			"bytes":        actualBytes,
			"skipped":      tree.skipped,
		})
		return nil
	})
	if txErr != nil {
		cleanupNewObjects()
		return nil, txErr
	}
	for _, tid := range thumbIDs {
		s.ScheduleThumbnail(ctx, tid)
	}
	folderRow, err := s.store.Files.FindByIDForUser(ctx, userID, folderID)
	if err != nil {
		return nil, err
	}
	dto := toFileDTO(folderRow)
	dto.Tags = []TagDTO{}
	return &ExtractArchiveResult{
		Folder:         &dto,
		ExtractedFiles: len(extracted),
		ExtractedDirs:  len(dirs),
		Skipped:        tree.skipped,
		TotalBytes:     actualBytes,
		RootStripped:   stripRoot,
	}, nil
}

// safeDeleteObject 尽力清理无引用的新落盘对象（失败仅留下孤儿对象，不影响正确性）。
func safeDeleteObject(ctx context.Context, driver storage.Driver, key string) {
	if key == "" {
		return
	}
	_ = driver.Delete(ctx, []string{key})
}
