package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type testArchiveEntryDTO struct {
	Name           string  `json:"name"`
	Path           string  `json:"path"`
	IsDir          bool    `json:"is_dir"`
	Size           int64   `json:"size"`
	CompressedSize int64   `json:"compressed_size"`
	ModifiedAt     *string `json:"modified_at"`
	PreviewKind    string  `json:"preview_kind"`
}

type testArchiveList struct {
	FileID         uint64                `json:"file_id"`
	Name           string                `json:"name"`
	Format         string                `json:"format"`
	Path           string                `json:"path"`
	Entries        []testArchiveEntryDTO `json:"entries"`
	Total          int                   `json:"total"`
	TotalEntries   int                   `json:"total_entries"`
	TotalDirs      int                   `json:"total_dirs"`
	TotalSize      int64                 `json:"total_size"`
	CompressedSize int64                 `json:"compressed_size"`
	Skipped        int                   `json:"skipped"`
	Truncated      bool                  `json:"truncated"`
}

type testArchiveContent struct {
	FileID      uint64 `json:"file_id"`
	ArchivePath string `json:"archive_path"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Language    string `json:"language"`
	Size        int64  `json:"size"`
	Content     string `json:"content"`
}

type testExtractResult struct {
	Folder         testFileDTO `json:"folder"`
	ExtractedFiles int         `json:"extracted_files"`
	ExtractedDirs  int         `json:"extracted_dirs"`
	Skipped        int         `json:"skipped"`
	TotalBytes     int64       `json:"total_bytes"`
	RootStripped   string      `json:"root_stripped"`
}

type testZipEntry struct {
	name string
	body []byte
	dir  bool
}

func buildTestZip(t *testing.T, entries []testZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:     e.name,
			Method:   zip.Deflate,
			Modified: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		}
		if e.dir && !strings.HasSuffix(hdr.Name, "/") {
			hdr.Name += "/"
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("创建 zip 条目 %q 失败: %v", e.name, err)
		}
		if !e.dir {
			if _, err := w.Write(e.body); err != nil {
				t.Fatalf("写入 zip 条目 %q 失败: %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭 zip 失败: %v", err)
	}
	return buf.Bytes()
}

func buildTestTarGz(t *testing.T, entries []testZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, ModTime: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
		if e.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Mode = 0o755
			if !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Mode = 0o644
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("写入 tar 头 %q 失败: %v", e.name, err)
		}
		if !e.dir {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("写入 tar 条目 %q 失败: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("关闭 tar 失败: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("关闭 gzip 失败: %v", err)
	}
	return buf.Bytes()
}

func archiveList(t *testing.T, h http.Handler, token string, fileID uint64, dirPath string) testArchiveList {
	t.Helper()
	u := "/api/v1/files/" + uintToStr(fileID) + "/archive"
	if dirPath != "" {
		u += "?path=" + url.QueryEscape(dirPath)
	}
	rec, env := callAPI(t, h, http.MethodGet, u, nil, token)
	expectOK(t, rec, env)
	return mustData[testArchiveList](t, env)
}

func findArchiveEntry(entries []testArchiveEntryDTO, name string) *testArchiveEntryDTO {
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i]
		}
	}
	return nil
}

func TestArchiveOnlinePreview(t *testing.T) {
	_, h, auth := newFileTestEnv(t, nil)
	token := auth.AccessToken
	parent := createTestFolder(t, h, token, 0, "资料")

	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-body")
	readme := "# 压缩包说明\n\n这是 **Markdown**。"
	notes := "hello archive"
	gbkName := string([]byte{0xD6, 0xD0, 0xCE, 0xC4, '.', 't', 'x', 't'}) // GBK 编码的「中文.txt」
	zipBytes := buildTestZip(t, []testZipEntry{
		{name: "docs/", dir: true},
		{name: "docs/readme.md", body: []byte(readme)},
		{name: "docs/img/photo.png", body: pngBytes},
		{name: "notes.txt", body: []byte(notes)},
		{name: "empty/", dir: true},
		{name: "../evil.txt", body: []byte("evil")},
		{name: "/abs.txt", body: []byte("abs")},
		{name: gbkName, body: []byte("gbk content")},
	})
	archive := uploadTestFile(t, h, token, parent.ID, "bundle.zip", zipBytes)

	// 预览入口：压缩包标记为 archive 类型，不返回内容 URL
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	preview := mustData[testPreviewURL](t, env)
	if !preview.Supported || preview.Kind != "archive" || preview.Mode != "archive" || preview.URL != "" {
		t.Fatalf("zip preview-url = %+v", preview)
	}

	// 根目录列表：目录优先，隐式目录 img 自动补齐，危险路径与非 UTF-8 名称处理正确
	root := archiveList(t, h, token, archive.ID, "")
	if root.Format != "zip" || root.Truncated {
		t.Fatalf("root list meta = %+v", root)
	}
	if root.TotalEntries != 4 || root.TotalDirs != 3 || root.Skipped != 2 {
		t.Fatalf("root stats = %+v", root)
	}
	wantOrder := []string{"docs", "empty", "notes.txt", "中文.txt"}
	if len(root.Entries) != len(wantOrder) {
		t.Fatalf("root entries = %+v", root.Entries)
	}
	for i, name := range wantOrder {
		if root.Entries[i].Name != name {
			t.Fatalf("root entries[%d] = %q, want %q (all=%+v)", i, root.Entries[i].Name, name, root.Entries)
		}
	}
	if docs := findArchiveEntry(root.Entries, "docs"); docs == nil || !docs.IsDir || docs.Path != "docs" {
		t.Fatalf("docs entry = %+v", docs)
	}
	if noteEntry := findArchiveEntry(root.Entries, "notes.txt"); noteEntry == nil || noteEntry.PreviewKind != "text" || noteEntry.Size != int64(len(notes)) {
		t.Fatalf("notes entry = %+v", noteEntry)
	}
	if gbk := findArchiveEntry(root.Entries, "中文.txt"); gbk == nil || gbk.PreviewKind != "text" {
		t.Fatalf("gbk entry = %+v", gbk)
	}
	if root.TotalSize != int64(len(readme)+len(pngBytes)+len(notes)+len("gbk content")) {
		t.Fatalf("total_size = %d", root.TotalSize)
	}

	// 子目录导航
	docs := archiveList(t, h, token, archive.ID, "docs")
	if docs.Path != "docs" || len(docs.Entries) != 2 {
		t.Fatalf("docs list = %+v", docs)
	}
	if readmeEntry := findArchiveEntry(docs.Entries, "readme.md"); readmeEntry == nil || readmeEntry.PreviewKind != "markdown" || readmeEntry.Path != "docs/readme.md" {
		t.Fatalf("readme entry = %+v", readmeEntry)
	}
	imgDir := findArchiveEntry(docs.Entries, "img")
	if imgDir == nil || !imgDir.IsDir {
		t.Fatalf("implicit dir img = %+v", imgDir)
	}
	imgList := archiveList(t, h, token, archive.ID, "docs/img")
	if len(imgList.Entries) != 1 || imgList.Entries[0].Name != "photo.png" || imgList.Entries[0].PreviewKind != "image" {
		t.Fatalf("img list = %+v", imgList.Entries)
	}

	// 路径参数校验与不存在路径
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive?path=../docs", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive?path=missing", nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive?path=notes.txt", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 压缩包内文本 / Markdown 原文
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/content?path="+url.QueryEscape("docs/readme.md"), nil, token)
	expectOK(t, rec, env)
	content := mustData[testArchiveContent](t, env)
	if content.Kind != "markdown" || content.Language != "markdown" || content.ArchivePath != "docs/readme.md" || !strings.Contains(content.Content, "**Markdown**") {
		t.Fatalf("archive content = %+v", content)
	}
	// GBK 条目内容也可读取
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/content?path="+url.QueryEscape("中文.txt"), nil, token)
	expectOK(t, rec, env)
	if gbkContent := mustData[testArchiveContent](t, env); gbkContent.Content != "gbk content" {
		t.Fatalf("gbk content = %+v", gbkContent)
	}
	// 非文本条目不能走文本接口
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/content?path="+url.QueryEscape("docs/img/photo.png"), nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	// 危险路径条目不会出现在归档中
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/content?path="+url.QueryEscape("../evil.txt"), nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 内联读取图片（inline=1）
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/entry?inline=1&path="+url.QueryEscape("docs/img/photo.png"), nil, token, nil)
	mustRawOK(t, rec)
	if got := rec.Body.Bytes(); !bytes.Equal(got, pngBytes) {
		t.Fatalf("inline png body mismatch: %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("inline png Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "inline") {
		t.Fatalf("inline png Content-Disposition = %q", cd)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	// 文本 / HTML 等不允许内联（防脚本执行），只能下载
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/entry?inline=1&path=notes.txt", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)

	// 附件下载单个条目
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/entry?path="+url.QueryEscape("notes.txt"), nil, token, nil)
	mustRawOK(t, rec)
	if rec.Body.String() != notes {
		t.Fatalf("download entry body = %q", rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("download Content-Disposition = %q", cd)
	}
	// 不存在的条目
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/entry?path=nope.txt", nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 非压缩包文件调用归档接口
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(parent.ID)+"/archive", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(parent.ID)+"/extract", map[string]any{"target_parent_id": 0}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
}

func TestArchiveExtract(t *testing.T) {
	_, h, auth := newFileTestEnv(t, nil)
	token := auth.AccessToken
	parent := createTestFolder(t, h, token, 0, "资料")

	readme := []byte("# 说明\n正文内容")
	pngBytes := []byte("\x89PNG\r\n\x1a\nimage-data")
	zipBytes := buildTestZip(t, []testZipEntry{
		{name: "docs/", dir: true},
		{name: "docs/readme.md", body: readme},
		{name: "docs/img/photo.png", body: pngBytes},
		{name: "notes.txt", body: []byte("notes body")},
		{name: "../evil.txt", body: []byte("evil")},
		{name: "/abs.txt", body: []byte("abs")},
	})
	archive := uploadTestFile(t, h, token, parent.ID, "bundle.zip", zipBytes)
	usedBefore := quotaUsed(t, h, token)

	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(archive.ID)+"/extract", map[string]any{
		"target_parent_id": parent.ID,
		"target_name":      "",
	}, token)
	expectOK(t, rec, env)
	result := mustData[testExtractResult](t, env)
	if result.Folder.Name != "bundle" || result.Folder.ParentID != parent.ID || result.Folder.Kind != "dir" {
		t.Fatalf("extract folder = %+v", result.Folder)
	}
	if result.ExtractedFiles != 3 || result.ExtractedDirs != 2 || result.Skipped != 2 {
		t.Fatalf("extract counts = %+v", result)
	}
	wantBytes := int64(len(readme) + len(pngBytes) + len("notes body"))
	if result.TotalBytes != wantBytes || result.RootStripped != "" {
		t.Fatalf("extract totals = %+v", result)
	}
	if got := quotaUsed(t, h, token) - usedBefore; got != wantBytes {
		t.Fatalf("quota delta = %d, want %d", got, wantBytes)
	}

	// 解压出的目录结构正确，危险路径条目未被写入
	children := listTestFiles(t, h, token, "?parent_id="+uintToStr(result.Folder.ID))
	if children.Total != 2 {
		t.Fatalf("extracted root children = %+v", children.Items)
	}
	var docsID, notesID uint64
	for _, item := range children.Items {
		switch item.Name {
		case "docs":
			docsID = item.ID
		case "notes.txt":
			notesID = item.ID
		default:
			t.Fatalf("unexpected extracted item %q", item.Name)
		}
	}
	if docsID == 0 || notesID == 0 {
		t.Fatalf("missing docs / notes in extracted folder: %+v", children.Items)
	}
	docsChildren := listTestFiles(t, h, token, "?parent_id="+uintToStr(docsID))
	if docsChildren.Total != 2 {
		t.Fatalf("docs children = %+v", docsChildren.Items)
	}
	var readmeID, imgDirID uint64
	for _, item := range docsChildren.Items {
		switch item.Name {
		case "readme.md":
			readmeID = item.ID
		case "img":
			imgDirID = item.ID
		default:
			t.Fatalf("unexpected docs child %q", item.Name)
		}
	}
	if readmeID == 0 || imgDirID == 0 {
		t.Fatalf("missing readme / img: %+v", docsChildren.Items)
	}
	imgChildren := listTestFiles(t, h, token, "?parent_id="+uintToStr(imgDirID))
	if imgChildren.Total != 1 || imgChildren.Items[0].Name != "photo.png" || imgChildren.Items[0].Size != int64(len(pngBytes)) {
		t.Fatalf("img children = %+v", imgChildren.Items)
	}
	// 解压出的文件内容可下载且与压缩包内一致
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(readmeID)+"/download", nil, token, nil)
	mustRawOK(t, rec)
	if !bytes.Equal(rec.Body.Bytes(), readme) {
		t.Fatalf("extracted readme body mismatch: %q", rec.Body.String())
	}
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(imgChildren.Items[0].ID)+"/download", nil, token, nil)
	mustRawOK(t, rec)
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("extracted png body mismatch")
	}
	// 危险条目没有变成根目录 / 上级目录文件
	rootList := listTestFiles(t, h, token, "?parent_id=0")
	for _, item := range rootList.Items {
		if item.Name == "evil.txt" || item.Name == "abs.txt" {
			t.Fatalf("zip slip entry leaked to root: %+v", item.Name)
		}
	}
}

func TestArchiveExtractStripRootAndAutoRename(t *testing.T) {
	_, h, auth := newFileTestEnv(t, nil)
	token := auth.AccessToken

	zipBytes := buildTestZip(t, []testZipEntry{
		{name: "project/README.md", body: []byte("readme")},
		{name: "project/src/main.go", body: []byte("package main")},
		{name: "project/empty/", dir: true},
	})
	archive := uploadTestFile(t, h, token, 0, "project.zip", zipBytes)

	// 第一次解压：未显式传入 project/ 目录条目，也应识别单一顶层目录并去除
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(archive.ID)+"/extract", map[string]any{
		"target_parent_id": 0,
		"target_name":      "",
	}, token)
	expectOK(t, rec, env)
	first := mustData[testExtractResult](t, env)
	if first.Folder.Name != "project" || first.RootStripped != "project" || first.ExtractedFiles != 2 || first.ExtractedDirs != 2 {
		t.Fatalf("first extract = %+v", first)
	}
	firstChildren := listTestFiles(t, h, token, "?parent_id="+uintToStr(first.Folder.ID))
	if firstChildren.Total != 3 {
		t.Fatalf("first children = %+v", firstChildren.Items)
	}
	for _, item := range firstChildren.Items {
		if item.Name == "project" {
			t.Fatalf("single top-level folder should be stripped, got nested project folder")
		}
	}

	// 第二次解压到同一位置：同名目录自动追加 (1)，不覆盖已有文件
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(archive.ID)+"/extract", map[string]any{
		"target_parent_id": 0,
		"target_name":      "",
	}, token)
	expectOK(t, rec, env)
	second := mustData[testExtractResult](t, env)
	if second.Folder.Name != "project(1)" || second.Folder.ID == first.Folder.ID {
		t.Fatalf("second extract folder = %+v", second.Folder)
	}

	// 自定义文件夹名 + 指定目标目录
	target := createTestFolder(t, h, token, 0, "目标目录")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(archive.ID)+"/extract", map[string]any{
		"target_parent_id": target.ID,
		"target_name":      "自定义名称",
	}, token)
	expectOK(t, rec, env)
	custom := mustData[testExtractResult](t, env)
	if custom.Folder.Name != "自定义名称" || custom.Folder.ParentID != target.ID {
		t.Fatalf("custom extract folder = %+v", custom.Folder)
	}

	// 非法目标文件夹名
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(archive.ID)+"/extract", map[string]any{
		"target_parent_id": 0,
		"target_name":      "a/b",
	}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
}

func TestArchiveTarGz(t *testing.T) {
	_, h, auth := newFileTestEnv(t, nil)
	token := auth.AccessToken
	tarBytes := buildTestTarGz(t, []testZipEntry{
		{name: "logs", dir: true},
		{name: "logs/app.log", body: []byte("line1\nline2")},
		{name: "top.txt", body: []byte("top")},
	})
	archive := uploadTestFile(t, h, token, 0, "pack.tar.gz", tarBytes)

	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	if preview := mustData[testPreviewURL](t, env); preview.Kind != "archive" || preview.Mode != "archive" {
		t.Fatalf("tar.gz preview-url = %+v", preview)
	}
	root := archiveList(t, h, token, archive.ID, "")
	if root.Format != "tar.gz" || len(root.Entries) != 2 || root.Entries[0].Name != "logs" || !root.Entries[0].IsDir {
		t.Fatalf("tar.gz root = %+v", root)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/content?path="+url.QueryEscape("logs/app.log"), nil, token)
	expectOK(t, rec, env)
	if content := mustData[testArchiveContent](t, env); content.Content != "line1\nline2" {
		t.Fatalf("tar.gz content = %+v", content)
	}
	rec = rawRequest(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(archive.ID)+"/archive/entry?path="+url.QueryEscape("logs/app.log"), nil, token, nil)
	mustRawOK(t, rec)
	if rec.Body.String() != "line1\nline2" {
		t.Fatalf("tar.gz entry body = %q", rec.Body.String())
	}

	// 解压 TAR.GZ
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(archive.ID)+"/extract", map[string]any{
		"target_parent_id": 0,
	}, token)
	expectOK(t, rec, env)
	res := mustData[testExtractResult](t, env)
	// 默认文件夹名去除 .tar.gz 后缀
	if res.Folder.Name != "pack" || res.ExtractedFiles != 2 || res.ExtractedDirs != 1 {
		t.Fatalf("tar.gz extract = %+v", res)
	}
	children := listTestFiles(t, h, token, "?parent_id="+uintToStr(res.Folder.ID))
	if children.Total != 2 {
		t.Fatalf("tar.gz extracted children = %+v", children.Items)
	}
}
