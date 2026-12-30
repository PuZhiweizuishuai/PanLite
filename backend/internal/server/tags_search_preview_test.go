package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// ---------- 组织与预览测试辅助 ----------

type testTagDTO struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	FileCount int64  `json:"file_count"`
}

type testTagList struct {
	Items []testTagDTO `json:"items"`
}

type testFileItem struct {
	testFileDTO
	Tags        []testTagDTO     `json:"tags"`
	Breadcrumbs []testBreadcrumb `json:"breadcrumbs"`
}

type testFileItemsResult struct {
	Items       []testFileItem   `json:"items"`
	Total       int64            `json:"total"`
	Page        int              `json:"page"`
	PageSize    int              `json:"page_size"`
	Breadcrumbs []testBreadcrumb `json:"breadcrumbs"`
	Keyword     string           `json:"keyword"`
}

type testPreviewURL struct {
	FileID    uint64 `json:"file_id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Supported bool   `json:"supported"`
	Mode      string `json:"mode"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expires_at"`
	MimeType  string `json:"mime_type"`
}

type testContentResult struct {
	FileID   uint64 `json:"file_id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Language string `json:"language"`
	Size     int64  `json:"size"`
	Content  string `json:"content"`
}

func createTestTag(t *testing.T, h http.Handler, token, name, color string) testTagDTO {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/tags", map[string]any{"name": name, "color": color}, token)
	expectOK(t, rec, env)
	return mustData[testTagDTO](t, env)
}

func listTestTags(t *testing.T, h http.Handler, token string) []testTagDTO {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/tags", nil, token)
	expectOK(t, rec, env)
	return mustData[testTagList](t, env).Items
}

func getFileItems(t *testing.T, h http.Handler, token, path string) testFileItemsResult {
	t.Helper()
	rec, env := callAPI(t, h, http.MethodGet, path, nil, token)
	expectOK(t, rec, env)
	return mustData[testFileItemsResult](t, env)
}

func TestTagsCRUDAndFileTagging(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	bobToken := bob.AccessToken

	work := createTestTag(t, h, token, "工作", "#0082C9")
	if work.ID == 0 || work.Name != "工作" || work.Color != "#0082c9" || work.FileCount != 0 {
		t.Fatalf("unexpected tag: %+v", work)
	}
	photo := createTestTag(t, h, token, "照片", "")

	// 重名（忽略大小写）冲突 30007；非法颜色 90001
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/tags", map[string]any{"name": "工作"}, token)
	expectErr(t, rec, env, http.StatusConflict, 30007)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/tags", map[string]any{"name": "bad", "color": "red"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/tags", map[string]any{"name": "  "}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	folder := createTestFolder(t, h, token, 0, "文档")
	file := uploadTestFile(t, h, token, folder.ID, "需求.md", []byte("# 需求\n内容"))

	// 绑定标签
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(file.ID)+"/tags", map[string]any{
		"tag_ids": []uint64{work.ID, photo.ID, work.ID},
	}, token)
	expectOK(t, rec, env)
	bound := mustData[testTagList](t, env)
	if len(bound.Items) != 2 {
		t.Fatalf("expected 2 tags, got %+v", bound.Items)
	}

	// 详情 / 列表携带标签
	detailRec, detailEnv := callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(file.ID), nil, token)
	expectOK(t, detailRec, detailEnv)
	detail := mustData[testFileDetail](t, detailEnv)
	if len(detail.Tags) != 2 {
		t.Fatalf("detail tags = %+v", detail.Tags)
	}
	list := listTestFiles(t, h, token, "?parent_id="+uintToStr(folder.ID))
	if len(list.Items) != 1 || len(list.Items[0].Tags) != 2 {
		t.Fatalf("list items tags missing: %+v", list.Items)
	}

	// 标签计数与标签筛选（跨目录）
	tags := listTestTags(t, h, token)
	var workCount int64 = -1
	for _, tag := range tags {
		if tag.ID == work.ID {
			workCount = tag.FileCount
		}
	}
	if workCount != 1 {
		t.Fatalf("work tag file_count = %d, want 1", workCount)
	}
	byTag := getFileItems(t, h, token, "/api/v1/files?tag_id="+uintToStr(work.ID))
	if byTag.Total != 1 || len(byTag.Items) != 1 || byTag.Items[0].ID != file.ID {
		t.Fatalf("tag filter result = %+v", byTag)
	}
	if len(byTag.Items[0].Breadcrumbs) != 1 || byTag.Items[0].Breadcrumbs[0].Name != "文档" {
		t.Fatalf("tag view breadcrumbs = %+v", byTag.Items[0].Breadcrumbs)
	}

	// 回收站中不计入标签文件数；恢复后恢复计数
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{file.ID}}, token)
	expectOK(t, rec, env)
	for _, tag := range listTestTags(t, h, token) {
		if tag.ID == work.ID && tag.FileCount != 0 {
			t.Fatalf("trashed file should not count: %+v", tag)
		}
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/trash/restore", map[string]any{"ids": []uint64{file.ID}}, token)
	expectOK(t, rec, env)
	for _, tag := range listTestTags(t, h, token) {
		if tag.ID == work.ID && tag.FileCount != 1 {
			t.Fatalf("restored file tag count = %d, want 1", tag.FileCount)
		}
	}

	// 更新标签（改名 / 改色）；与已有标签重名冲突
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/tags/"+uintToStr(photo.ID), map[string]any{"name": "图片", "color": "#16A34A"}, token)
	expectOK(t, rec, env)
	updated := mustData[testTagDTO](t, env)
	if updated.Name != "图片" || updated.Color != "#16a34a" || updated.FileCount != 1 {
		t.Fatalf("updated tag = %+v", updated)
	}
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/tags/"+uintToStr(photo.ID), map[string]any{"name": "工作"}, token)
	expectErr(t, rec, env, http.StatusConflict, 30007)

	// 跨用户隔离：bob 不能使用 / 修改 alice 的标签
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(file.ID)+"/tags", map[string]any{"tag_ids": []uint64{work.ID}}, bobToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/tags/"+uintToStr(work.ID), map[string]any{"name": "hack"}, bobToken)
	expectErr(t, rec, env, http.StatusNotFound, 30006)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/tags/"+uintToStr(work.ID), nil, bobToken)
	expectErr(t, rec, env, http.StatusNotFound, 30006)

	// 删除标签：文件本身不受影响、绑定清除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/tags/"+uintToStr(work.ID), nil, token)
	expectOK(t, rec, env)
	detailRec, detailEnv = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(file.ID), nil, token)
	expectOK(t, detailRec, detailEnv)
	if left := mustData[testFileDetail](t, detailEnv).Tags; len(left) != 1 || left[0].ID != photo.ID {
		t.Fatalf("tags after delete = %+v", left)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files?tag_id="+uintToStr(work.ID), nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 30006)

	// 无效标签绑定
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(file.ID)+"/tags", map[string]any{"tag_ids": []uint64{999999}}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30006)
}

func TestStarredRecentSearchAndCover(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	bobToken := bob.AccessToken

	docs := createTestFolder(t, h, token, 0, "工作")
	sub := createTestFolder(t, h, token, docs.ID, "项目")
	report := uploadTestFile(t, h, token, sub.ID, "季度报告.md", []byte("# Q4 报告\n收入增长"))
	notes := uploadTestFile(t, h, token, 0, "随手记.txt", []byte("hello world"))

	// 备注
	rec, env := callAPI(t, h, http.MethodPatch, "/api/v1/files/"+uintToStr(report.ID), map[string]any{
		"remark": "advertising 预算复盘", "is_starred": true,
	}, token)
	expectOK(t, rec, env)

	// 收藏列表（跨目录 + 位置面包屑 + 标签字段）
	starred := getFileItems(t, h, token, "/api/v1/files/starred")
	if starred.Total != 1 || len(starred.Items) != 1 || starred.Items[0].ID != report.ID {
		t.Fatalf("starred = %+v", starred)
	}
	if len(starred.Items[0].Breadcrumbs) != 2 || starred.Items[0].Breadcrumbs[0].Name != "工作" || starred.Items[0].Breadcrumbs[1].Name != "项目" {
		t.Fatalf("starred breadcrumbs = %+v", starred.Items[0].Breadcrumbs)
	}

	// 搜索：名称 / 备注 / 标签
	byName := getFileItems(t, h, token, "/api/v1/files/search?keyword=%E6%8A%A5%E5%91%8A") // 报告
	if byName.Total != 1 || byName.Items[0].ID != report.ID || byName.Keyword == "" {
		t.Fatalf("search by name = %+v", byName)
	}
	byRemark := getFileItems(t, h, token, "/api/v1/files/search?keyword=advertising")
	if byRemark.Total != 1 || byRemark.Items[0].ID != report.ID {
		t.Fatalf("search by remark = %+v", byRemark)
	}
	tag := createTestTag(t, h, token, "季度重点", "#dc2626")
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(notes.ID)+"/tags", map[string]any{"tag_ids": []uint64{tag.ID}}, token)
	expectOK(t, rec, env)
	byTag := getFileItems(t, h, token, "/api/v1/files/search?keyword=%E5%AD%A3%E5%BA%A6") // 季度
	if byTag.Total != 2 {
		t.Fatalf("search by tag+content keyword = %+v", byTag)
	}
	// 空关键字与非法参数
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/search?keyword=", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/search?keyword=x&kind=bad", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 跨用户隔离：bob 搜索不到 alice 的数据
	bobSearch := getFileItems(t, h, bobToken, "/api/v1/files/search?keyword=advertising")
	if bobSearch.Total != 0 {
		t.Fatalf("bob should not see alice files: %+v", bobSearch)
	}

	// 最近使用：访问 report（详情）后应排在最前
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(report.ID), nil, token)
	expectOK(t, rec, env)
	recent := getFileItems(t, h, token, "/api/v1/files/recent")
	if recent.Total < 2 || recent.Items[0].ID != report.ID {
		t.Fatalf("recent = %+v", recent)
	}

	// 文件夹封面：仅允许目录内图片；可清空
	img := uploadTestFile(t, h, token, docs.ID, "cover.png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("fake-png-data")...))
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/files/"+uintToStr(docs.ID), map[string]any{"cover_file_id": img.ID}, token)
	expectOK(t, rec, env)
	if got := mustData[testFileDTO](t, env); got.CoverFileID == nil || *got.CoverFileID != img.ID {
		t.Fatalf("cover_file_id not set: %+v", got)
	}
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/files/"+uintToStr(docs.ID), map[string]any{"cover_file_id": report.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/files/"+uintToStr(report.ID), map[string]any{"cover_file_id": img.ID}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPatch, "/api/v1/files/"+uintToStr(docs.ID), map[string]any{"cover_file_id": 0}, token)
	expectOK(t, rec, env)
	if got := mustData[testFileDTO](t, env); got.CoverFileID != nil {
		t.Fatalf("cover_file_id should be cleared: %+v", got)
	}
}

func TestPreviewURLContentAndSignedRaw(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	bobToken := bob.AccessToken

	folder := createTestFolder(t, h, token, 0, "预览")
	imgData := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("png-payload")...)
	img := uploadTestFile(t, h, token, folder.ID, "图片.png", imgData)
	md := uploadTestFile(t, h, token, folder.ID, "说明.md", []byte("# 标题\n\n**加粗**"))
	html := uploadTestFile(t, h, token, folder.ID, "evil.html", []byte("<script>alert(1)</script>"))
	svg := uploadTestFile(t, h, token, folder.ID, "vector.svg", []byte("<svg onload=alert(1)></svg>"))
	doc := uploadTestFile(t, h, token, folder.ID, "report.docx", []byte("docx-binary"))

	// 图片：返回短时效签名 URL，浏览器无 Bearer 可直接内联访问
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(img.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	preview := mustData[testPreviewURL](t, env)
	if !preview.Supported || preview.Kind != "image" || preview.Mode != "signed" || preview.URL == "" || preview.ExpiresAt == 0 {
		t.Fatalf("image preview-url = %+v", preview)
	}
	rawRec := rawRequest(t, h, http.MethodGet, preview.URL, nil, "", nil)
	mustRawOK(t, rawRec)
	if string(rawRec.Body.Bytes()) != string(imgData) {
		t.Fatalf("raw preview body mismatch")
	}
	if ct := rawRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("raw content-type = %q", ct)
	}
	if cd := rawRec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "inline;") || !strings.Contains(cd, "filename*=UTF-8''") {
		t.Fatalf("raw content-disposition = %q", cd)
	}
	if rawRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("raw missing nosniff")
	}
	// 内联预览需允许同源 iframe（PDF 预览），不得沿用全局 DENY
	if got := rawRec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("raw X-Frame-Options = %q, want SAMEORIGIN", got)
	}

	// 签名篡改 / 过期 / 用户篡改 → 401 10001
	tampered := strings.Replace(preview.URL, "sig=", "sig=x", 1)
	rawRec = rawRequest(t, h, http.MethodGet, tampered, nil, "", nil)
	if rawRec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered signature status = %d, want 401; body=%s", rawRec.Code, rawRec.Body.String())
	}
	rawRec = rawRequest(t, h, http.MethodGet, "/api/v1/preview/"+uintToStr(img.ID), nil, "", nil)
	if rawRec.Code != http.StatusUnauthorized {
		t.Fatalf("missing signature status = %d, want 401", rawRec.Code)
	}

	// 跨用户：bob 不能获取 alice 文件的 preview-url / content / 修改后的签名
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(img.ID)+"/preview-url", nil, bobToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(md.ID)+"/content", nil, bobToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// Markdown：api 模式 + /content 返回原文和语言
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(md.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	mdPreview := mustData[testPreviewURL](t, env)
	if !mdPreview.Supported || mdPreview.Kind != "markdown" || mdPreview.Mode != "api" || mdPreview.URL != "" {
		t.Fatalf("markdown preview-url = %+v", mdPreview)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(md.ID)+"/content", nil, token)
	expectOK(t, rec, env)
	content := mustData[testContentResult](t, env)
	if content.Kind != "markdown" || content.Language != "markdown" || !strings.Contains(content.Content, "**加粗**") {
		t.Fatalf("markdown content = %+v", content)
	}

	// HTML / SVG 不内联：HTML 作为文本代码由 Vditor 展示，SVG 不支持在线预览
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(html.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	htmlPreview := mustData[testPreviewURL](t, env)
	if htmlPreview.Kind != "text" || htmlPreview.Mode != "api" || htmlPreview.URL != "" {
		t.Fatalf("html preview-url = %+v", htmlPreview)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(html.ID)+"/content", nil, token)
	expectOK(t, rec, env)
	if got := mustData[testContentResult](t, env); got.Language != "html" || !strings.Contains(got.Content, "<script>") {
		t.Fatalf("html content = %+v", got)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(svg.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	if svgPreview := mustData[testPreviewURL](t, env); svgPreview.Supported || svgPreview.Kind != "none" || svgPreview.URL != "" {
		t.Fatalf("svg preview-url = %+v", svgPreview)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(svg.ID)+"/content", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)

	// 不支持类型与目录
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(doc.ID)+"/preview-url", nil, token)
	expectOK(t, rec, env)
	if docPreview := mustData[testPreviewURL](t, env); docPreview.Supported || docPreview.Kind != "none" {
		t.Fatalf("docx preview-url = %+v", docPreview)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(doc.ID)+"/content", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(folder.ID)+"/preview-url", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(folder.ID)+"/content", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(img.ID)+"/content", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)

	// 空文件与二进制文本校验
	empty := uploadTestFile(t, h, token, folder.ID, "empty.txt", []byte{})
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(empty.ID)+"/content", nil, token)
	expectOK(t, rec, env)
	if got := mustData[testContentResult](t, env); got.Content != "" || got.Size != 0 {
		t.Fatalf("empty txt content = %+v", got)
	}
	binTxt := uploadTestFile(t, h, token, folder.ID, "binary.txt", []byte{0x00, 0xff, 0xfe, 0x01})
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(binTxt.ID)+"/content", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
}

func TestTagBindingsCleanedOnPurge(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	tag := createTestTag(t, h, token, "临时", "#000000")
	file := uploadTestFile(t, h, token, 0, "tmp.txt", []byte("temporary"))
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/files/"+uintToStr(file.ID)+"/tags", map[string]any{"tag_ids": []uint64{tag.ID}}, token)
	expectOK(t, rec, env)

	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{file.ID}}, token)
	expectOK(t, rec, env)
	// 回收站中保留绑定
	var count int64
	if err := srv.db.Table("file_tags").Where("file_id = ?", file.ID).Count(&count).Error; err != nil {
		t.Fatalf("count file_tags: %v", err)
	}
	if count != 1 {
		t.Fatalf("trashed file should keep tag binding, got %d", count)
	}
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{file.ID}}, token)
	expectOK(t, rec, env)
	// 彻底删除后 file_tags 绑定应被清理（无残留）
	if err := srv.db.Table("file_tags").Where("file_id = ?", file.ID).Count(&count).Error; err != nil {
		t.Fatalf("count file_tags: %v", err)
	}
	if count != 0 {
		t.Fatalf("file_tags should be cleaned after purge, got %d", count)
	}
}

func TestUpdateTextContent(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	bobToken := bob.AccessToken

	folder := createTestFolder(t, h, token, 0, "可编辑")
	txt := uploadTestFile(t, h, token, folder.ID, "notes.txt", []byte("hello"))
	md := uploadTestFile(t, h, token, folder.ID, "readme.md", []byte("# 旧标题"))
	img := uploadTestFile(t, h, token, folder.ID, "pic.png", append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("png")...))

	// 保存文本：返回更新后的文件元数据（size / sha256 / name）
	newText := "hello\n世界\n"
	sum := sha256.Sum256([]byte(newText))
	rec, env := callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{"content": newText}, token)
	expectOK(t, rec, env)
	updated := mustData[testFileDTO](t, env)
	if updated.Name != "notes.txt" || updated.Size != int64(len(newText)) || updated.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("updated txt = %+v", updated)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(txt.ID)+"/content", nil, token)
	expectOK(t, rec, env)
	if got := mustData[testContentResult](t, env); got.Content != newText || got.Size != int64(len(newText)) || got.Kind != "text" {
		t.Fatalf("saved txt content = %+v", got)
	}
	// 列表元数据同步更新
	list := getFileItems(t, h, token, "/api/v1/files?parent_id="+uintToStr(folder.ID))
	for _, item := range list.Items {
		if item.ID == txt.ID && (item.Size != int64(len(newText)) || item.SHA256 != updated.SHA256) {
			t.Fatalf("list item not updated: %+v", item)
		}
	}

	// 相同内容保存幂等
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{"content": newText}, token)
	expectOK(t, rec, env)
	if again := mustData[testFileDTO](t, env); again.SHA256 != updated.SHA256 || again.Size != updated.Size {
		t.Fatalf("idempotent save = %+v", again)
	}

	// 清空内容保存为空文件
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{"content": ""}, token)
	expectOK(t, rec, env)
	if cleared := mustData[testFileDTO](t, env); cleared.Size != 0 {
		t.Fatalf("cleared size = %d", cleared.Size)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(txt.ID)+"/content", nil, token)
	expectOK(t, rec, env)
	if got := mustData[testContentResult](t, env); got.Content != "" {
		t.Fatalf("cleared content = %+v", got)
	}

	// Markdown 编辑
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(md.ID)+"/content", map[string]any{"content": "# 新标题\n\n正文"}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/files/"+uintToStr(md.ID)+"/content", nil, token)
	expectOK(t, rec, env)
	if got := mustData[testContentResult](t, env); got.Kind != "markdown" || got.Content != "# 新标题\n\n正文" {
		t.Fatalf("saved markdown = %+v", got)
	}

	// 类型不支持：图片 / 文件夹
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(img.ID)+"/content", map[string]any{"content": "x"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(folder.ID)+"/content", map[string]any{"content": "x"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)

	// 参数校验：缺少 content / 含 NUL / 超过 2MB
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{"content": "a\x00b"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 30005)
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{"content": strings.Repeat("a", 2*1024*1024+1)}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 跨用户隔离：bob 不能修改 alice 的文件
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/files/"+uintToStr(txt.ID)+"/content", map[string]any{"content": "hack"}, bobToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
}

func uintToStr(v uint64) string {
	return strconv.FormatUint(v, 10)
}
