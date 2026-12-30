package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/webdav"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/storage"
)

const webdavRootName = "/"

// WebDAVFileSystem 把 golang.org/x/net/webdav.FileSystem 映射到 PanLite 用户的 VFS：
// 逻辑目录树读写 files 表，文件内容仍走内容寻址对象库（与网页端上传 / 下载 / 去重 / 配额 / 审计完全一致）。
//
// 约定：
//   - 根路径 "/" 为虚拟根目录（files.parent_id = 0），不落库；
//   - 隐私空间对 WebDAV 整体不可见（Basic 认证无法携带隐私解锁令牌），不可列出 / 访问 / 写入；
//   - 删除进入回收站（与网页端一致），清理由回收站彻底删除 / 定时清理完成；
//   - PUT 覆盖已有文件时原地更新元数据（保留文件 ID、标签、收藏、分享等关联）。
//
// 一个实例绑定单个用户与单次请求上下文，不应跨请求复用。
type WebDAVFileSystem struct {
	svc    *FileService
	userID uint64
	rootAt time.Time

	privacyReady bool
	privacyCheck *PrivacyChecker
}

// NewWebDAVFileSystem 为指定用户创建 WebDAV 文件系统视图。
func (s *FileService) NewWebDAVFileSystem(userID uint64) *WebDAVFileSystem {
	return &WebDAVFileSystem{svc: s, userID: userID, rootAt: time.Now()}
}

// privacy 返回本次请求复用的隐私检查器（惰性初始化）。
func (fs *WebDAVFileSystem) privacy(ctx context.Context) (*PrivacyChecker, error) {
	if fs.privacyReady {
		return fs.privacyCheck, nil
	}
	checker, err := fs.svc.privacyChecker(ctx, fs.userID)
	if err != nil {
		return nil, err
	}
	fs.privacyCheck = checker
	fs.privacyReady = true
	return checker, nil
}

// ---------- 路径解析 ----------

// webDAVPathParts 拆分并校验 WebDAV 路径（纯虚拟路径，不涉及本机文件系统）。
// 非法路径段（控制字符、首尾空白、非法名称）按不存在处理。
func webDAVPathParts(name string) ([]string, error) {
	if strings.ContainsRune(name, '\x00') {
		return nil, os.ErrNotExist
	}
	cleaned := path.Clean("/" + name)
	if cleaned == "/" {
		return nil, nil
	}
	parts := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	for _, part := range parts {
		norm, err := cleanEntryName(part)
		if err != nil || norm != part {
			return nil, os.ErrNotExist
		}
	}
	return parts, nil
}

// resolve 按路径解析节点；根目录返回 (nil, nil)。
func (fs *WebDAVFileSystem) resolve(ctx context.Context, name, op string) (*model.File, error) {
	parts, err := webDAVPathParts(name)
	if err != nil {
		return nil, &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
	}
	if len(parts) == 0 {
		return nil, nil
	}
	parentID := uint64(0)
	var cur *model.File
	for i, part := range parts {
		child, err := fs.svc.store.Files.FindChildByName(ctx, fs.userID, parentID, part)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
			}
			return nil, err
		}
		if i < len(parts)-1 && child.Kind != model.FileKindDir {
			return nil, &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
		}
		cur = child
		parentID = child.ID
	}
	if err := fs.ensureAccessible(ctx, cur, op, name); err != nil {
		return nil, err
	}
	return cur, nil
}

// resolveParentForWrite 解析待创建 / 移动目标的父目录（根目录返回 nil）与末段名称。
func (fs *WebDAVFileSystem) resolveParentForWrite(ctx context.Context, name, op string) (*model.File, string, error) {
	parts, err := webDAVPathParts(name)
	if err != nil || len(parts) == 0 {
		return nil, "", &os.PathError{Op: op, Path: name, Err: os.ErrInvalid}
	}
	var parent *model.File
	parentID := uint64(0)
	for _, seg := range parts[:len(parts)-1] {
		child, err := fs.svc.store.Files.FindChildByName(ctx, fs.userID, parentID, seg)
		if err != nil {
			if repository.IsNotFound(err) {
				return nil, "", &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
			}
			return nil, "", err
		}
		if child.Kind != model.FileKindDir {
			return nil, "", &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
		}
		parent = child
		parentID = child.ID
	}
	if parent != nil {
		if err := fs.ensureAccessible(ctx, parent, op, name); err != nil {
			return nil, "", err
		}
	}
	return parent, parts[len(parts)-1], nil
}

// ensureAccessible 校验节点是否可经由 WebDAV 访问：隐私空间整体不可见（按不存在处理，避免泄露存在性）。
func (fs *WebDAVFileSystem) ensureAccessible(ctx context.Context, node *model.File, op, name string) error {
	if node == nil {
		return nil
	}
	checker, err := fs.privacy(ctx)
	if err != nil {
		return err
	}
	if checker != nil && checker.InSubtree(ctx, node.ID) {
		return &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
	}
	return nil
}

// ensureWritableSubtree 校验节点可删除 / 移动：自身可见，且内部不含锁定的隐私子空间。
func (fs *WebDAVFileSystem) ensureWritableSubtree(ctx context.Context, node *model.File, op, name string) error {
	if err := fs.ensureAccessible(ctx, node, op, name); err != nil {
		return err
	}
	checker, err := fs.privacy(ctx)
	if err != nil {
		return err
	}
	if checker != nil {
		if err := checker.EnsureSubtreeUnlocked(ctx, node.ID); err != nil {
			return &os.PathError{Op: op, Path: name, Err: fmt.Errorf("%w: 目录包含未解锁的隐私空间", os.ErrPermission)}
		}
	}
	return nil
}

// mapWebDAVError 将业务错误映射为 os 语义错误，供 x/net/webdav 生成合适的 HTTP 状态码。
func mapWebDAVError(op, name string, err error) error {
	if err == nil {
		return nil
	}
	var appErr *errs.Error
	if errors.As(err, &appErr) {
		switch appErr.Code {
		case errs.CodeFileNotFound:
			return &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
		case errs.CodeNameConflict:
			return &os.PathError{Op: op, Path: name, Err: fmt.Errorf("%w: %s", os.ErrExist, appErr.Message)}
		case errs.CodeNoPermission, errs.CodePrivacyLocked, errs.CodePrivacyTokenExpired:
			return &os.PathError{Op: op, Path: name, Err: fmt.Errorf("%w: %s", os.ErrPermission, appErr.Message)}
		default:
			return &os.PathError{Op: op, Path: name, Err: fmt.Errorf("%s (code=%d)", appErr.Message, appErr.Code)}
		}
	}
	return err
}

func idOfFile(f *model.File) uint64 {
	if f == nil {
		return 0
	}
	return f.ID
}

// ---------- FileInfo ----------

type webdavFileInfo struct {
	name     string
	size     int64
	mode     os.FileMode
	modTime  time.Time
	mimeType string
	sha256   string
}

func (fi *webdavFileInfo) Name() string       { return fi.name }
func (fi *webdavFileInfo) Size() int64        { return fi.size }
func (fi *webdavFileInfo) Mode() os.FileMode  { return fi.mode }
func (fi *webdavFileInfo) ModTime() time.Time { return fi.modTime }
func (fi *webdavFileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi *webdavFileInfo) Sys() any           { return nil }

// ContentType 实现 webdav.ContentTyper：优先返回元数据中记录的 MIME。
func (fi *webdavFileInfo) ContentType(ctx context.Context) (string, error) {
	if fi.mimeType == "" {
		return "", webdav.ErrNotImplemented
	}
	return fi.mimeType, nil
}

// ETag 实现 webdav.ETager：优先使用内容 SHA-256 作为强校验器。
func (fi *webdavFileInfo) ETag(ctx context.Context) (string, error) {
	if fi.isDir() || fi.sha256 == "" {
		return "", webdav.ErrNotImplemented
	}
	return `"` + fi.sha256 + `"`, nil
}

func (fi *webdavFileInfo) isDir() bool { return fi.mode.IsDir() }

func (fs *WebDAVFileSystem) infoFor(node *model.File) *webdavFileInfo {
	if node == nil {
		return &webdavFileInfo{name: webdavRootName, mode: os.ModeDir | 0o755, modTime: fs.rootAt}
	}
	info := &webdavFileInfo{name: node.Name, modTime: node.UpdatedAt, mimeType: node.MimeType}
	if info.modTime.IsZero() {
		info.modTime = node.CreatedAt
	}
	if node.Kind == model.FileKindDir {
		info.mode = os.ModeDir | 0o755
	} else {
		info.mode = 0o644
		info.size = node.Size
		if node.SHA256 != nil {
			info.sha256 = *node.SHA256
		}
	}
	return info
}

// ---------- FileSystem 接口 ----------

// Stat 返回路径对应节点信息。
func (fs *WebDAVFileSystem) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	node, err := fs.resolve(ctx, name, "stat")
	if err != nil {
		return nil, err
	}
	return fs.infoFor(node), nil
}

// Mkdir 创建文件夹（MKCOL）。
func (fs *WebDAVFileSystem) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	parent, leaf, err := fs.resolveParentForWrite(ctx, name, "mkcol")
	if err != nil {
		return err
	}
	parentID := idOfFile(parent)
	if _, findErr := fs.svc.store.Files.FindChildByName(ctx, fs.userID, parentID, leaf); findErr == nil {
		return &os.PathError{Op: "mkcol", Path: name, Err: os.ErrExist}
	} else if !repository.IsNotFound(findErr) {
		return findErr
	}
	_, err = fs.svc.CreateFolder(ctx, fs.userID, RequestMetaFromContext(ctx), CreateFolderInput{
		ParentID: parentID,
		Name:     leaf,
	})
	return mapWebDAVError("mkcol", name, err)
}

// RemoveAll 删除文件 / 文件夹（进入回收站，与网页端删除语义一致）。
func (fs *WebDAVFileSystem) RemoveAll(ctx context.Context, name string) error {
	node, err := fs.resolve(ctx, name, "delete")
	if err != nil {
		return err
	}
	if node == nil {
		return &os.PathError{Op: "delete", Path: name, Err: os.ErrPermission}
	}
	if err := fs.ensureWritableSubtree(ctx, node, "delete", name); err != nil {
		return err
	}
	_, err = fs.svc.Delete(ctx, fs.userID, RequestMetaFromContext(ctx), []uint64{node.ID})
	return mapWebDAVError("delete", name, err)
}

// Rename 移动 / 重命名（MOVE / 覆盖前清理均走此方法）。
func (fs *WebDAVFileSystem) Rename(ctx context.Context, oldName, newName string) error {
	src, err := fs.resolve(ctx, oldName, "move")
	if err != nil {
		return err
	}
	if src == nil {
		return &os.PathError{Op: "move", Path: oldName, Err: os.ErrPermission}
	}
	if err := fs.ensureWritableSubtree(ctx, src, "move", oldName); err != nil {
		return err
	}
	dstParent, dstLeaf, err := fs.resolveParentForWrite(ctx, newName, "move")
	if err != nil {
		return err
	}
	dstParentID := idOfFile(dstParent)
	if existing, findErr := fs.svc.store.Files.FindChildByName(ctx, fs.userID, dstParentID, dstLeaf); findErr == nil {
		if existing.ID != src.ID {
			return &os.PathError{Op: "move", Path: newName, Err: os.ErrExist}
		}
	} else if !repository.IsNotFound(findErr) {
		return findErr
	}
	meta := RequestMetaFromContext(ctx)
	if src.ParentID == dstParentID {
		if src.Name == dstLeaf {
			return nil
		}
		_, err = fs.svc.Update(ctx, fs.userID, src.ID, meta, UpdateFileInput{Name: &dstLeaf})
		return mapWebDAVError("move", newName, err)
	}
	res, err := fs.svc.Move(ctx, fs.userID, meta, BatchTargetInput{IDs: []uint64{src.ID}, TargetParentID: dstParentID})
	if err != nil {
		return mapWebDAVError("move", newName, err)
	}
	if len(res.Items) == 1 && res.Items[0].Name != dstLeaf {
		// 极少数并发场景下 Move 可能自动追加序号；WebDAV 要求精确落到目标路径，尝试纠正
		_, err = fs.svc.Update(ctx, fs.userID, src.ID, meta, UpdateFileInput{Name: &dstLeaf})
		if err != nil {
			return mapWebDAVError("move", newName, err)
		}
	}
	return nil
}

// OpenFile 打开文件 / 目录：
//   - 读：按需读取内容寻址对象（不可 Seek 的存储流先落到本地临时文件，保证 HEAD / Range 正常）；
//   - 写（覆盖 / 新建）：先写入本地临时文件，Close 时计算 SHA-256、内容寻址落库并更新 / 创建元数据；
//   - 目录：仅支持只读 / 列目录（O_RDWR 用于 PROPPATCH 探测，写入会被拒绝）。
func (fs *WebDAVFileSystem) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	wantWrite := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
	node, err := fs.resolve(ctx, name, "open")
	if err != nil {
		if !os.IsNotExist(err) || !wantWrite || flag&os.O_CREATE == 0 {
			return nil, err
		}
		return fs.openForCreate(ctx, name)
	}
	if node == nil {
		// 根目录
		if flag&(os.O_WRONLY|os.O_TRUNC|os.O_APPEND) != 0 {
			return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
		}
		return fs.openDir(ctx, nil, name)
	}
	if node.Kind == model.FileKindDir {
		if flag&(os.O_WRONLY|os.O_TRUNC|os.O_APPEND) != 0 || flag&os.O_CREATE != 0 {
			return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
		}
		return fs.openDir(ctx, node, name)
	}
	// 普通文件
	if flag&os.O_APPEND != 0 {
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrPermission}
	}
	if flag&os.O_TRUNC != 0 {
		return fs.openForOverwrite(ctx, node)
	}
	// 只读，以及 PROPPATCH 的 O_RDWR（不写内容）：均返回读取句柄，避免误截断
	return fs.openRead(ctx, node, name)
}

func (fs *WebDAVFileSystem) openForCreate(ctx context.Context, name string) (webdav.File, error) {
	parent, leaf, err := fs.resolveParentForWrite(ctx, name, "open")
	if err != nil {
		return nil, err
	}
	tmp, err := fs.newStagingFile()
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return &webdavWriteFile{
		fs:       fs,
		ctx:      ctx,
		name:     name,
		parentID: idOfFile(parent),
		leaf:     leaf,
		tmp:      tmp,
		tmpPath:  tmp.Name(),
		hasher:   sha256.New(),
		info:     &webdavFileInfo{name: leaf, mode: 0o644, modTime: time.Now(), mimeType: detectMimeType(leaf, nil)},
	}, nil
}

func (fs *WebDAVFileSystem) openForOverwrite(ctx context.Context, node *model.File) (webdav.File, error) {
	if err := fs.ensureAccessible(ctx, node, "open", node.Name); err != nil {
		return nil, err
	}
	tmp, err := fs.newStagingFile()
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: node.Name, Err: err}
	}
	return &webdavWriteFile{
		fs:       fs,
		ctx:      ctx,
		name:     node.Name,
		existing: node,
		parentID: node.ParentID,
		leaf:     node.Name,
		tmp:      tmp,
		tmpPath:  tmp.Name(),
		hasher:   sha256.New(),
		info:     &webdavFileInfo{name: node.Name, mode: 0o644, modTime: time.Now(), mimeType: node.MimeType},
	}, nil
}

func (fs *WebDAVFileSystem) openRead(ctx context.Context, node *model.File, name string) (webdav.File, error) {
	driver, _, err := fs.svc.driverForPolicy(ctx, fs.svc.store, node.PolicyID)
	if err != nil {
		return nil, mapWebDAVError("open", name, err)
	}
	rc, err := driver.Get(ctx, node.ObjectKey)
	if err != nil {
		if isStorageNotFound(err) {
			return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
		}
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	rf := &webdavReadFile{
		fs:      fs,
		node:    node,
		name:    node.Name,
		rc:      rc,
		size:    node.Size,
		modTime: node.UpdatedAt,
	}
	if node.SHA256 != nil {
		rf.sha256 = *node.SHA256
	}
	if _, ok := rc.(io.Seeker); !ok {
		// 部分驱动（OpenList 等）返回不可 Seek 的 HTTP 响应流：先落到本地临时文件，
		// 使 http.ServeContent 的 HEAD 探测 / Range 分段请求正常工作。
		tmp, spoolErr := fs.spoolReadable(rc)
		_ = rc.Close()
		if spoolErr != nil {
			return nil, &os.PathError{Op: "open", Path: name, Err: spoolErr}
		}
		rf.rc = tmp
		rf.tmpPath = tmp.Name()
	}
	return rf, nil
}

func (fs *WebDAVFileSystem) spoolReadable(rc io.ReadCloser) (*os.File, error) {
	tmp, err := fs.newStagingFile()
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(tmp, rc); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	return tmp, nil
}

func (fs *WebDAVFileSystem) openDir(ctx context.Context, node *model.File, name string) (webdav.File, error) {
	entries, err := fs.listChildInfos(ctx, node)
	if err != nil {
		return nil, mapWebDAVError("open", name, err)
	}
	return &webdavDirFile{info: fs.infoFor(node), entries: entries}, nil
}

// listChildInfos 列出目录子节点并过滤隐私空间（含根自身）。
func (fs *WebDAVFileSystem) listChildInfos(ctx context.Context, dir *model.File) ([]os.FileInfo, error) {
	dirID := idOfFile(dir)
	children, err := fs.svc.store.Files.ListChildrenAll(ctx, fs.userID, dirID)
	if err != nil {
		return nil, err
	}
	checker, err := fs.privacy(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]os.FileInfo, 0, len(children))
	for i := range children {
		child := &children[i]
		if checker != nil && checker.InSubtree(ctx, child.ID) {
			continue
		}
		out = append(out, fs.infoFor(child))
	}
	return out, nil
}

func (fs *WebDAVFileSystem) newStagingFile() (*os.File, error) {
	dir := filepath.Join(fs.svc.tempRoot(), "webdav")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return os.CreateTemp(dir, "put-*.tmp")
}

// ---------- webdav.File 实现 ----------

// webdavReadFile 是只读文件句柄（同时支持 Seek / Range）。
type webdavReadFile struct {
	fs      *WebDAVFileSystem
	node    *model.File
	name    string
	rc      io.ReadCloser
	size    int64
	modTime time.Time
	sha256  string
	tmpPath string
	closed  bool
	info    *webdavFileInfo
}

func (f *webdavReadFile) Read(p []byte) (int, error) {
	if f.closed {
		return 0, os.ErrClosed
	}
	return f.rc.Read(p)
}

func (f *webdavReadFile) Seek(offset int64, whence int) (int64, error) {
	if f.closed {
		return 0, os.ErrClosed
	}
	seeker, ok := f.rc.(io.Seeker)
	if !ok {
		return 0, errors.New("webdav: 读取流不支持定位")
	}
	return seeker.Seek(offset, whence)
}

func (f *webdavReadFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }

func (f *webdavReadFile) Stat() (os.FileInfo, error) {
	if f.info == nil {
		f.info = &webdavFileInfo{
			name:     f.name,
			size:     f.size,
			mode:     0o644,
			modTime:  f.modTime,
			mimeType: f.node.MimeType,
			sha256:   f.sha256,
		}
	}
	return f.info, nil
}

func (f *webdavReadFile) Write([]byte) (int, error) { return 0, os.ErrPermission }

func (f *webdavReadFile) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	err := f.rc.Close()
	if f.tmpPath != "" {
		_ = os.Remove(f.tmpPath)
	}
	return err
}

// webdavDirFile 是只读目录句柄（OpenFile 时一次性加载子项）。
type webdavDirFile struct {
	info    *webdavFileInfo
	entries []os.FileInfo
	pos     int
	closed  bool
}

func (f *webdavDirFile) Read([]byte) (int, error) { return 0, os.ErrInvalid }

func (f *webdavDirFile) Seek(int64, int) (int64, error) { return 0, nil }

func (f *webdavDirFile) Readdir(n int) ([]os.FileInfo, error) {
	if f.closed {
		return nil, os.ErrClosed
	}
	if n <= 0 {
		if f.pos >= len(f.entries) {
			return nil, nil
		}
		out := f.entries[f.pos:]
		f.pos = len(f.entries)
		return out, nil
	}
	if f.pos >= len(f.entries) {
		return nil, io.EOF
	}
	end := f.pos + n
	if end > len(f.entries) {
		end = len(f.entries)
	}
	out := f.entries[f.pos:end]
	f.pos = end
	return out, nil
}

func (f *webdavDirFile) Stat() (os.FileInfo, error) { return f.info, nil }

func (f *webdavDirFile) Write([]byte) (int, error) { return 0, os.ErrPermission }

func (f *webdavDirFile) Close() error {
	f.closed = true
	return nil
}

// webdavWriteFile 是写入句柄：写入本地临时文件，Close 时提交到对象存储与元数据。
type webdavWriteFile struct {
	fs       *WebDAVFileSystem
	ctx      context.Context
	name     string
	existing *model.File
	parentID uint64
	leaf     string
	tmp      *os.File
	tmpPath  string
	hasher   hash.Hash
	written  int64
	info     *webdavFileInfo
	closed   bool
}

func (f *webdavWriteFile) Read([]byte) (int, error) { return 0, os.ErrInvalid }

func (f *webdavWriteFile) Seek(int64, int) (int64, error) { return 0, os.ErrInvalid }

func (f *webdavWriteFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }

func (f *webdavWriteFile) Write(p []byte) (int, error) {
	if f.closed {
		return 0, os.ErrClosed
	}
	n, err := f.tmp.Write(p)
	if n > 0 {
		_, _ = f.hasher.Write(p[:n])
		f.written += int64(n)
	}
	return n, err
}

// Stat 在 Close 前返回已写入大小与按当前内容计算的 ETag（handlePut 会在 Close 前调用）。
func (f *webdavWriteFile) Stat() (os.FileInfo, error) {
	f.info.size = f.written
	f.info.modTime = time.Now()
	f.info.sha256 = hex.EncodeToString(f.hasher.Sum(nil))
	return f.info, nil
}

func (f *webdavWriteFile) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	syncErr := f.tmp.Sync()
	closeErr := f.tmp.Close()
	if syncErr != nil {
		_ = os.Remove(f.tmpPath)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(f.tmpPath)
		return closeErr
	}
	err := f.fs.commitWrite(f.ctx, f.existing, f.parentID, f.leaf, f.tmpPath, f.written)
	_ = os.Remove(f.tmpPath)
	return err
}

// commitWrite 将临时文件提交为 VFS 文件：计算 SHA-256、内容寻址落存储（命中复用）、事务更新 / 创建元数据并扣配额。
func (fs *WebDAVFileSystem) commitWrite(ctx context.Context, existing *model.File, parentID uint64, leaf, tmpPath string, size int64) error {
	svc := fs.svc
	meta := RequestMetaFromContext(ctx)
	userID := fs.userID

	hashHex, err := hashFileHex(tmpPath)
	if err != nil {
		return err
	}
	sample := readFileSample(tmpPath, 512)
	nodeName := leaf
	if existing != nil {
		nodeName = existing.Name
	}
	mimeType := detectMimeType(nodeName, sample)
	if existing != nil && mimeType == "application/octet-stream" && existing.MimeType != "" && fileExtension(nodeName) == existing.Extension {
		mimeType = existing.MimeType
	}

	var policy *model.StoragePolicy
	if existing != nil {
		policy, err = svc.store.Policies.FindByID(ctx, existing.PolicyID)
		if err != nil {
			if repository.IsNotFound(err) {
				return errs.ErrPolicyNotFound
			}
			return err
		}
	} else {
		parent, perr := svc.resolveParent(ctx, svc.store, userID, parentID)
		if perr != nil {
			return mapWebDAVError("put", nodeName, perr)
		}
		user, uerr := svc.store.Users.FindByID(ctx, userID)
		if uerr != nil {
			if repository.IsNotFound(uerr) {
				return errs.ErrUserNotFound
			}
			return uerr
		}
		policy, err = svc.resolveUploadPolicy(ctx, user, 0, parent, size)
		if err != nil {
			return mapWebDAVError("put", nodeName, err)
		}
	}
	if size > effectiveMaxFileSize(svc.uploadCfg(), policy) {
		return mapWebDAVError("put", nodeName, errs.ErrFileTooLarge)
	}
	if existing != nil {
		if delta := size - existing.Size; delta > 0 {
			if ok, roomErr := svc.policyHasRoom(ctx, policy, delta); roomErr == nil && !ok {
				return mapWebDAVError("put", nodeName, errs.ErrStorageFull)
			}
		}
	}
	driver, err := svc.drivers.ForPolicy(ctx, policy)
	if err != nil {
		return mapWebDAVError("put", nodeName, err)
	}

	// 内容寻址：同策略同内容只存一份（优先复用已有引用对象键，其次复用同键已有对象）
	objectKey := storage.ObjectKeyWithExt(policy.ID, hashHex, storage.ExtFromFileName(nodeName))
	reused := false
	ref, refErr := svc.store.Files.FindObjectRef(ctx, policy.ID, hashHex, size)
	if refErr != nil && !repository.IsNotFound(refErr) {
		return refErr
	}
	if refErr == nil && ref.ObjectKey != "" {
		if info, statErr := driver.Stat(ctx, ref.ObjectKey); statErr == nil && info.Size == size {
			objectKey = ref.ObjectKey
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			return errs.Wrap(errs.CodeDriverUnavailable, 503, "存储驱动不可用", statErr)
		}
	}
	if !reused {
		if info, statErr := driver.Stat(ctx, objectKey); statErr == nil && info.Size == size {
			reused = true
		} else if statErr != nil && !isStorageNotFound(statErr) {
			return errs.Wrap(errs.CodeDriverUnavailable, 503, "存储驱动不可用", statErr)
		}
	}
	newlyPut := false
	if !reused {
		mf, openErr := os.Open(tmpPath)
		if openErr != nil {
			return openErr
		}
		putErr := driver.Put(ctx, objectKey, mf, size)
		_ = mf.Close()
		if putErr != nil {
			return errs.Wrap(errs.CodeDriverUnavailable, 503, "保存文件对象失败", putErr)
		}
		newlyPut = true
	}

	// 内容未变时保留原缩略图；内容变化则清空旧缩略图引用并按需重新入队生成
	keepThumb := existing != nil && existing.ThumbnailKey != "" && existing.SHA256 != nil && *existing.SHA256 == hashHex
	thumbnailKey := ""
	thumbnailStatus := ""
	if keepThumb {
		thumbnailKey = existing.ThumbnailKey
		thumbnailStatus = existing.ThumbnailStatus
	} else if svc.ShouldScheduleThumbnail(ctx, nodeName, mimeType) {
		thumbnailStatus = model.ThumbnailStatusPending
	}

	var finalID uint64
	err = svc.store.Transaction(ctx, func(tx *repository.Store) error {
		now := time.Now()
		hashCopy := hashHex
		if existing != nil {
			cur, cerr := tx.Files.FindByIDForUser(ctx, userID, existing.ID)
			if cerr != nil {
				if repository.IsNotFound(cerr) {
					return errs.ErrFileNotFound
				}
				return cerr
			}
			delta := size - cur.Size
			if delta > 0 {
				if err := consumeQuota(ctx, tx, userID, cur.PolicyID, delta); err != nil {
					return err
				}
			} else if delta < 0 {
				if err := releaseQuota(ctx, tx, userID, cur.PolicyID, -delta); err != nil {
					return err
				}
			}
			fields := map[string]any{
				"size":             size,
				"sha256":           hashCopy,
				"object_key":       objectKey,
				"mime_type":        mimeType,
				"extension":        fileExtension(cur.Name),
				"thumbnail_key":    thumbnailKey,
				"thumbnail_status": thumbnailStatus,
				"updated_at":       now,
				"last_accessed_at": now,
			}
			if err := tx.Files.UpdateFields(ctx, cur.ID, fields); err != nil {
				return err
			}
			finalID = cur.ID
		} else {
			if _, findErr := tx.Files.FindChildByName(ctx, userID, parentID, leaf); findErr == nil {
				return errs.ErrNameConflict
			} else if !repository.IsNotFound(findErr) {
				return findErr
			}
			if err := consumeQuota(ctx, tx, userID, policy.ID, size); err != nil {
				return err
			}
			f := &model.File{
				UserID:          userID,
				PolicyID:        policy.ID,
				ParentID:        parentID,
				Name:            leaf,
				Kind:            model.FileKindFile,
				Size:            size,
				SHA256:          &hashCopy,
				ObjectKey:       objectKey,
				ThumbnailKey:    thumbnailKey,
				ThumbnailStatus: thumbnailStatus,
				MimeType:        mimeType,
				Extension:       fileExtension(leaf),
				CreatedAt:       now,
				UpdatedAt:       now,
				LastAccessedAt:  &now,
			}
			if err := tx.Files.Create(ctx, f); err != nil {
				return err
			}
			finalID = f.ID
		}
		writeAudit(ctx, tx, svc.logger, meta, userID, "file.webdav_put", "file", finalID, map[string]any{
			"name": nodeName, "size": size, "sha256": hashHex, "overwrite": existing != nil, "dedup": reused,
		})
		return nil
	})
	if err != nil {
		// 元数据事务失败：若本次新落盘的对象已无引用则清除，避免孤儿对象
		if newlyPut {
			if refs, countErr := svc.store.Files.CountObjectRefs(ctx, policy.ID, hashHex); countErr == nil && refs == 0 {
				_ = driver.Delete(ctx, []string{objectKey})
			}
		}
		return mapWebDAVError("put", nodeName, err)
	}
	// 覆盖写：旧物理对象不再被任何元数据引用时删除（含旧缩略图）
	if existing != nil && existing.ObjectKey != "" && existing.ObjectKey != objectKey && existing.SHA256 != nil {
		if refs, countErr := svc.store.Files.CountObjectRefs(ctx, existing.PolicyID, *existing.SHA256); countErr == nil && refs == 0 {
			_ = driver.Delete(ctx, []string{existing.ObjectKey})
			if existing.ThumbnailKey != "" {
				_ = driver.Delete(ctx, []string{existing.ThumbnailKey})
			}
		}
	}
	if thumbnailStatus == model.ThumbnailStatusPending && finalID > 0 {
		svc.ScheduleThumbnail(ctx, finalID)
	}
	return nil
}

func hashFileHex(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readFileSample(p string, max int) []byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, max)
	n, _ := f.Read(buf)
	if n <= 0 {
		return nil
	}
	return buf[:n]
}
