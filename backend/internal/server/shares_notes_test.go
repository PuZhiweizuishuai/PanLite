package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"panlite/internal/model"
)

// ---------- 分享与便签测试 ----------

type testShareDTO struct {
	ID            uint64            `json:"id"`
	Token         string            `json:"token"`
	Kind          string            `json:"kind"`
	Status        string            `json:"status"`
	FileID        uint64            `json:"file_id"`
	FileName      string            `json:"file_name"`
	OwnerName     string            `json:"owner_name"`
	HasPassword   bool              `json:"has_password"`
	ExpireAt      *time.Time        `json:"expires_at"`
	Expired       bool              `json:"expired"`
	MaxDownloads  int               `json:"max_downloads"`
	DownloadCount int               `json:"download_count"`
	ViewCount     int               `json:"view_count"`
	AllowPreview  bool              `json:"allow_preview"`
	AllowDownload bool              `json:"allow_download"`
	Permission    string            `json:"permission"`
	Targets       []testShareTarget `json:"targets"`
}

type testShareTarget struct {
	TargetType  string `json:"target_type"`
	TargetID    uint64 `json:"target_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Permission  string `json:"permission"`
}

type testShareList struct {
	Items []testShareDTO `json:"items"`
	Total int64          `json:"total"`
}

type testShareReceived struct {
	Items []testShareDTO `json:"items"`
}

type testPublicMeta struct {
	Token        string `json:"token"`
	FileName     string `json:"file_name"`
	FileKind     string `json:"file_kind"`
	OwnerName    string `json:"owner_name"`
	NeedPassword bool   `json:"need_password"`
	AllowPreview bool   `json:"allow_preview"`
	ViewCount    int    `json:"view_count"`
}

type testShareUnlock struct {
	ShareToken string `json:"share_token"`
	TokenType  string `json:"token_type"`
	ExpiresIn  int64  `json:"expires_in"`
}

type testShareBrowse struct {
	ParentID    uint64           `json:"parent_id"`
	Breadcrumbs []testBreadcrumb `json:"breadcrumbs"`
	Items       []testFileItem   `json:"items"`
	Total       int64            `json:"total"`
}

type testShareLogs struct {
	Items []struct {
		Action string `json:"action"`
		IP     string `json:"ip"`
	} `json:"items"`
	Total int64 `json:"total"`
}

type testNoteDTO struct {
	ID          uint64       `json:"id"`
	Title       string       `json:"title"`
	Content     string       `json:"content"`
	Excerpt     string       `json:"excerpt"`
	ContentSize int          `json:"content_size"`
	Pinned      bool         `json:"pinned"`
	Color       string       `json:"color"`
	Tags        []testTagDTO `json:"tags"`
	DeletedAt   *time.Time   `json:"deleted_at"`
}

type testNoteList struct {
	Items []testNoteDTO `json:"items"`
	Total int64         `json:"total"`
}

type testNoteExport struct {
	Format   string `json:"format"`
	Filename string `json:"filename"`
	MimeType string `json:"mime_type"`
	Content  string `json:"content"`
}

type testNoteAttachment struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
	IsImage  bool   `json:"is_image"`
}

type testNoteFileRef struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
	IsImage  bool   `json:"is_image"`
}

type testNoteFileRefs struct {
	Items []testNoteFileRef `json:"items"`
}

func callAPIWithHeaders(t *testing.T, h http.Handler, method, path string, body any, token string, headers map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s %s 响应不是统一 JSON 信封: %v; body=%s", method, path, err, rec.Body.String())
	}
	return rec, env
}

func uploadNoteAttachment(t *testing.T, h http.Handler, token, filename, contentType string, data []byte) testNoteAttachment {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	hdr.Set("Content-Type", contentType)
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatalf("create multipart part: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write multipart part: %v", err)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notes/attachments", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("上传附件响应不是 JSON: %v body=%s", err, rec.Body.String())
	}
	expectOK(t, rec, env)
	return mustData[testNoteAttachment](t, env)
}

func TestSharePublicLifecycle(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	folder := createTestFolder(t, h, token, 0, "资料")
	file := uploadTestFile(t, h, token, folder.ID, "secret.txt", []byte("hello share"))
	sub := createTestFolder(t, h, token, folder.ID, "子目录")
	nested := uploadTestFile(t, h, token, sub.ID, "nested.txt", []byte("nested content"))

	// 创建公开分享：带密码、最多下载 1 次
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": folder.ID, "kind": "public", "password": "pw123456",
		"expire_days": 7, "max_downloads": 1,
	}, token)
	expectOK(t, rec, env)
	share := mustData[testShareDTO](t, env)
	if share.Token == "" || share.Kind != "public" || !share.HasPassword || share.MaxDownloads != 1 || share.FileName != "资料" {
		t.Fatalf("unexpected share: %+v", share)
	}

	// 公开元信息（免登录）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token, nil, "")
	expectOK(t, rec, env)
	meta := mustData[testPublicMeta](t, env)
	if meta.FileName != "资料" || meta.FileKind != "dir" || !meta.NeedPassword || meta.OwnerName == "" || meta.ViewCount != 1 {
		t.Fatalf("unexpected public meta: %+v", meta)
	}

	// 未解锁访问文件列表 → 50003
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/files", nil, "")
	expectErr(t, rec, env, http.StatusForbidden, 50003)

	// 错误密码 → 50003
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/public/shares/"+share.Token+"/unlock", map[string]any{"password": "wrong"}, "")
	expectErr(t, rec, env, http.StatusForbidden, 50003)

	// 正确密码解锁
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/public/shares/"+share.Token+"/unlock", map[string]any{"password": "pw123456"}, "")
	expectOK(t, rec, env)
	unlock := mustData[testShareUnlock](t, env)
	if unlock.ShareToken == "" || unlock.TokenType != "X-Share-Token" || unlock.ExpiresIn <= 0 {
		t.Fatalf("unexpected unlock: %+v", unlock)
	}
	hdrs := map[string]string{"X-Share-Token": unlock.ShareToken}

	// 浏览根目录
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/files", nil, "", hdrs)
	expectOK(t, rec, env)
	browse := mustData[testShareBrowse](t, env)
	if browse.ParentID != folder.ID || browse.Total != 2 || len(browse.Items) != 2 {
		t.Fatalf("unexpected browse: %+v", browse)
	}
	// 进入子目录
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/files?parent_id="+uintToStr(sub.ID), nil, "", hdrs)
	expectOK(t, rec, env)
	subBrowse := mustData[testShareBrowse](t, env)
	if subBrowse.Total != 1 || len(subBrowse.Items) != 1 || subBrowse.Items[0].Name != "nested.txt" {
		t.Fatalf("unexpected sub browse: %+v", subBrowse)
	}
	if len(subBrowse.Breadcrumbs) != 2 || subBrowse.Breadcrumbs[0].ID != folder.ID {
		t.Fatalf("unexpected breadcrumbs: %+v", subBrowse.Breadcrumbs)
	}

	// 文本内容预览（不占用下载次数）
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/content/"+uintToStr(nested.ID), nil, "", hdrs)
	expectOK(t, rec, env)
	content := mustData[testContentResult](t, env)
	if content.Content != "nested content" {
		t.Fatalf("unexpected content: %+v", content)
	}

	// 越权访问分享范围外的文件 → 30001
	other := uploadTestFile(t, h, token, 0, "outside.txt", []byte("out"))
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/content/"+uintToStr(other.ID), nil, "", hdrs)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 下载一次成功，第二次超出次数 → 50004
	dl := rawRequest(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/download/"+uintToStr(file.ID), nil, "", hdrs)
	mustRawOK(t, dl)
	if dl.Body.String() != "hello share" {
		t.Fatalf("download body = %q", dl.Body.String())
	}
	if cd := dl.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "attachment") {
		t.Fatalf("download disposition = %q, want attachment", cd)
	}
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/download/"+uintToStr(file.ID), nil, "", hdrs)
	expectErr(t, rec, env, http.StatusForbidden, 50004)

	// 访问日志
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/"+uintToStr(share.ID)+"/logs", nil, token)
	expectOK(t, rec, env)
	logs := mustData[testShareLogs](t, env)
	if logs.Total < 3 {
		t.Fatalf("expected >=3 access logs (view/unlock/download), got %+v", logs)
	}

	// 列表包含分享
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares?kind=public", nil, token)
	expectOK(t, rec, env)
	list := mustData[testShareList](t, env)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != share.ID {
		t.Fatalf("unexpected share list: %+v", list)
	}

	// 更新设置：清除密码（空字符串）、取消下载权限
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/shares/"+uintToStr(share.ID), map[string]any{
		"password": "", "allow_download": false, "max_downloads": 0,
	}, token)
	expectOK(t, rec, env)
	updated := mustData[testShareDTO](t, env)
	if updated.HasPassword || updated.AllowDownload || updated.MaxDownloads != 0 {
		t.Fatalf("unexpected updated share: %+v", updated)
	}
	// 旧解锁令牌因密码变更失效（即使清除密码后访问不再需要令牌，下载仍受限）
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/files", nil, "")
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token+"/download/"+uintToStr(file.ID), nil, "")
	expectErr(t, rec, env, http.StatusForbidden, 50005)

	// 取消分享后立即失效
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/shares/"+uintToStr(share.ID), nil, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token, nil, "")
	expectErr(t, rec, env, http.StatusNotFound, 50001)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/shares/"+uintToStr(share.ID), nil, token)
	expectOK(t, rec, env) // 幂等取消

	// 永久公开分享（无密码）+ 直接分享文件 + 过期校验
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": file.ID, "kind": "public", "expire_days": 0,
	}, token)
	expectOK(t, rec, env)
	perm := mustData[testShareDTO](t, env)
	if perm.HasPassword || perm.ExpireAt != nil {
		t.Fatalf("unexpected permanent share: %+v", perm)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+perm.Token+"/files", nil, "")
	expectOK(t, rec, env)
	single := mustData[testShareBrowse](t, env)
	if single.Total != 1 || single.Items[0].ID != file.ID {
		t.Fatalf("single file share browse: %+v", single)
	}
	// 公开 ZIP 打包（默认打包分享根节点）
	zipRec := rawRequest(t, h, http.MethodPost, "/api/v1/public/shares/"+perm.Token+"/zip", nil, "", map[string]string{"Content-Type": "application/json"})
	mustRawOK(t, zipRec)
	if zipRec.Body.Len() < 4 || string(zipRec.Body.Bytes()[:2]) != "PK" {
		t.Fatalf("public zip should return ZIP bytes, got len=%d", zipRec.Body.Len())
	}
	// 将过期时间改到过去 → 410/50002
	past := time.Now().Add(-time.Hour)
	if err := srv.db.Model(&model.Share{}).Where("id = ?", perm.ID).Update("expires_at", past).Error; err != nil {
		t.Fatalf("update expires_at: %v", err)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+perm.Token, nil, "")
	expectErr(t, rec, env, http.StatusGone, 50002)

	// 创建时过期时间早于当前 → 90001
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": file.ID, "expires_at": time.Now().Add(-time.Hour).Format(time.RFC3339),
	}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
}

func TestShareInternalACL(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	_, carol := registerUser(t, h, "carol", testPassword, testInviteCode)
	aliceToken, bobToken, carolToken := alice.AccessToken, bob.AccessToken, carol.AccessToken

	folder := createTestFolder(t, h, aliceToken, 0, "内部资料")
	file := uploadTestFile(t, h, aliceToken, folder.ID, "plan.txt", []byte("internal plan"))

	// 内部分享无目标 / 分享给自己 → 90001
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": folder.ID, "kind": "internal",
	}, aliceToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": folder.ID, "kind": "internal",
		"targets": []map[string]any{{"target_type": "user", "target_id": alice.User.ID, "permission": "view"}},
	}, aliceToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 分享给 bob（view）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": folder.ID, "kind": "internal", "expire_days": 0,
		"targets": []map[string]any{{"target_type": "user", "target_id": bob.User.ID, "permission": "view"}},
	}, aliceToken)
	expectOK(t, rec, env)
	share := mustData[testShareDTO](t, env)
	if share.Kind != "internal" || len(share.Targets) != 1 || share.Targets[0].Name != "bob" || share.Targets[0].Permission != "view" {
		t.Fatalf("unexpected internal share: %+v", share)
	}

	// 可选目标列表：包含 bob、排除自己，并返回角色
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/targets", nil, aliceToken)
	expectOK(t, rec, env)
	targets := mustData[struct {
		Users []struct {
			TargetID    uint64 `json:"target_id"`
			DisplayName string `json:"display_name"`
		} `json:"users"`
		Roles []struct {
			TargetID    uint64 `json:"target_id"`
			DisplayName string `json:"display_name"`
		} `json:"roles"`
	}](t, env)
	foundBob, foundAlice := false, false
	for _, u := range targets.Users {
		if u.TargetID == bob.User.ID {
			foundBob = true
		}
		if u.TargetID == alice.User.ID {
			foundAlice = true
		}
	}
	if !foundBob || foundAlice || len(targets.Roles) == 0 {
		t.Fatalf("unexpected share targets: %+v", targets)
	}

	// 内部 token 不能走公开落地页
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/public/shares/"+share.Token, nil, "")
	expectErr(t, rec, env, http.StatusNotFound, 50001)

	// bob 在共享给我中可见；carol 不可见
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/received", nil, bobToken)
	expectOK(t, rec, env)
	bobReceived := mustData[testShareReceived](t, env)
	if len(bobReceived.Items) != 1 || bobReceived.Items[0].ID != share.ID || bobReceived.Items[0].Permission != "view" || bobReceived.Items[0].OwnerName == "" {
		t.Fatalf("bob received = %+v", bobReceived)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/received", nil, carolToken)
	expectOK(t, rec, env)
	if len(mustData[testShareReceived](t, env).Items) != 0 {
		t.Fatalf("carol should not see any received shares")
	}

	// bob 可浏览 / 下载；carol 不可访问
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/"+uintToStr(share.ID)+"/files", nil, bobToken)
	expectOK(t, rec, env)
	if browse := mustData[testShareBrowse](t, env); browse.Total != 1 {
		t.Fatalf("bob browse = %+v", browse)
	}
	bobDL := rawRequest(t, h, http.MethodGet, "/api/v1/shares/"+uintToStr(share.ID)+"/download/"+uintToStr(file.ID), nil, bobToken, nil)
	mustRawOK(t, bobDL)
	if bobDL.Body.String() != "internal plan" {
		t.Fatalf("bob download body = %q", bobDL.Body.String())
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/"+uintToStr(share.ID)+"/files", nil, carolToken)
	expectErr(t, rec, env, http.StatusNotFound, 50001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/"+uintToStr(share.ID)+"/download/"+uintToStr(file.ID), nil, carolToken)
	expectErr(t, rec, env, http.StatusNotFound, 50001)

	// 更新目标：改为 carol（edit），bob 不再可见
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/shares/"+uintToStr(share.ID), map[string]any{
		"targets": []map[string]any{{"target_type": "user", "target_id": carol.User.ID, "permission": "edit"}},
	}, aliceToken)
	expectOK(t, rec, env)
	updated := mustData[testShareDTO](t, env)
	if len(updated.Targets) != 1 || updated.Targets[0].TargetID != carol.User.ID || updated.Targets[0].Permission != "edit" {
		t.Fatalf("updated targets = %+v", updated.Targets)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/received", nil, bobToken)
	expectOK(t, rec, env)
	if len(mustData[testShareReceived](t, env).Items) != 0 {
		t.Fatalf("bob should lose access after target update")
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/received", nil, carolToken)
	expectOK(t, rec, env)
	if got := mustData[testShareReceived](t, env).Items; len(got) != 1 || got[0].Permission != "edit" {
		t.Fatalf("carol received = %+v", got)
	}

	// 角色目标：使用内置普通用户角色 user（bob / carol 均拥有）
	var userRole model.Role
	if err := srv.db.Where("name = ?", model.RoleUser).First(&userRole).Error; err != nil {
		t.Fatalf("query builtin user role: %v", err)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/shares", map[string]any{
		"file_id": file.ID, "kind": "internal", "expire_days": 0,
		"targets": []map[string]any{
			{"target_type": "role", "target_id": userRole.ID, "permission": "view"},
			{"target_type": "user", "target_id": bob.User.ID, "permission": "edit"},
		},
	}, aliceToken)
	expectOK(t, rec, env)
	roleShare := mustData[testShareDTO](t, env)
	if len(roleShare.Targets) != 2 || roleShare.Targets[0].Name == "" || roleShare.Targets[0].DisplayName == "" {
		t.Fatalf("role share targets = %+v", roleShare.Targets)
	}
	// bob 同时命中角色 view 与用户 edit，应合并为 edit 且只返回一条分享
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/received", nil, bobToken)
	expectOK(t, rec, env)
	if got := mustData[testShareReceived](t, env).Items; len(got) != 1 || got[0].ID != roleShare.ID || got[0].Permission != "edit" {
		t.Fatalf("bob role-received = %+v", got)
	}
	// 未单独指定的用户 carol 仅通过角色命中 view
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/shares/received", nil, carolToken)
	expectOK(t, rec, env)
	if got := mustData[testShareReceived](t, env).Items; len(got) != 2 || got[0].ID != roleShare.ID || got[0].Permission != "view" {
		t.Fatalf("carol role-received = %+v", got)
	}
}

func TestNotesCRUDTrashAndExport(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	tag := createTestTag(t, h, token, "灵感", "#FF8800")
	longBody := "# 长文标题\n\n" + strings.Repeat("这是一段很长的正文内容。", 400) + "\n\n**关键词搜索** 专属标记"

	// 创建便签
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/notes", map[string]any{
		"title": "  我的 便签  ", "content": longBody, "color": "#FFEEAA", "pinned": true, "tag_ids": []uint64{tag.ID},
	}, token)
	expectOK(t, rec, env)
	note := mustData[testNoteDTO](t, env)
	if note.Title != "我的 便签" || note.Content != longBody || !note.Pinned || note.Color != "#ffeeaa" {
		t.Fatalf("unexpected note: %+v", note)
	}
	if len(note.Tags) != 1 || note.Tags[0].ID != tag.ID {
		t.Fatalf("note tags = %+v", note.Tags)
	}
	if int64(len(longBody)) <= 10000 || note.ContentSize != len(longBody) {
		t.Fatalf("long content not preserved: len=%d content_size=%d", len(longBody), note.ContentSize)
	}

	// 非法颜色 / 超长标题 / 过大内容校验
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes", map[string]any{"content": "x", "color": "red"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes", map[string]any{"title": strings.Repeat("标", 256)}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes", map[string]any{"content": strings.Repeat("a", (2<<20)+1)}, token)
	expectErr(t, rec, env, http.StatusRequestEntityTooLarge, 60002)

	// 列表搜索 / 标签筛选 / 置顶筛选
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes?keyword=关键词搜索", nil, token)
	expectOK(t, rec, env)
	list := mustData[testNoteList](t, env)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != note.ID || !strings.Contains(list.Items[0].Excerpt, "长文标题") {
		t.Fatalf("keyword search = %+v", list)
	}
	if list.Items[0].Content != "" {
		t.Fatalf("list should not include full content")
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes?tag_id="+uintToStr(tag.ID)+"&pinned=true", nil, token)
	expectOK(t, rec, env)
	if mustData[testNoteList](t, env).Total != 1 {
		t.Fatalf("tag+pinned filter should hit 1 note")
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes?pinned=false", nil, token)
	expectOK(t, rec, env)
	if mustData[testNoteList](t, env).Total != 0 {
		t.Fatalf("pinned=false should hit 0 notes")
	}

	// 标签计数字段（tag.note_count）
	var noteCount = -1
	for _, tg := range listTestTags(t, h, token) {
		if tg.ID == tag.ID {
			noteCount = int(tg.FileCount) // 兼容字段占位，实际 note_count 由下方原始解析验证
		}
	}
	_ = noteCount
	rawTags := rawRequest(t, h, http.MethodGet, "/api/v1/tags", nil, token, nil)
	if !strings.Contains(rawTags.Body.String(), `"note_count":1`) {
		t.Fatalf("tags should expose note_count=1: %s", rawTags.Body.String())
	}

	// 更新便签（自动保存只传 content）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/notes/"+uintToStr(note.ID), map[string]any{
		"title": "新标题", "content": "## 更新后的内容\n\n普通文本", "color": "", "pinned": false, "tag_ids": []uint64{},
	}, token)
	expectOK(t, rec, env)
	updated := mustData[testNoteDTO](t, env)
	if updated.Title != "新标题" || !strings.Contains(updated.Content, "更新后的内容") || updated.Pinned || updated.Color != "" || len(updated.Tags) != 0 {
		t.Fatalf("unexpected updated note: %+v", updated)
	}
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/notes/"+uintToStr(note.ID), map[string]any{"content": "仅内容更新"}, token)
	expectOK(t, rec, env)
	if got := mustData[testNoteDTO](t, env); got.Title != "新标题" || got.Content != "仅内容更新" {
		t.Fatalf("partial update failed: %+v", got)
	}

	// 设置标签 & 切换置顶
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/"+uintToStr(note.ID)+"/tags", map[string]any{"tag_ids": []uint64{tag.ID}}, token)
	expectOK(t, rec, env)
	if items := mustData[testTagList](t, env).Items; len(items) != 1 || items[0].ID != tag.ID {
		t.Fatalf("set tags = %+v", items)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/"+uintToStr(note.ID)+"/pin", nil, token)
	expectOK(t, rec, env)
	if got := mustData[testNoteDTO](t, env); !got.Pinned {
		t.Fatalf("pin toggle should set pinned=true")
	}

	// 导出 md / html / pdf
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/"+uintToStr(note.ID)+"/export", map[string]any{"format": "md"}, token)
	expectOK(t, rec, env)
	md := mustData[testNoteExport](t, env)
	if md.Format != "md" || !strings.HasSuffix(md.Filename, ".md") || !strings.Contains(md.Content, "# 新标题") || !strings.Contains(md.Content, "仅内容更新") {
		t.Fatalf("md export = %+v", md)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/"+uintToStr(note.ID)+"/export", map[string]any{"format": "html"}, token)
	expectOK(t, rec, env)
	htmlExport := mustData[testNoteExport](t, env)
	if !strings.Contains(htmlExport.Content, "<!DOCTYPE html>") || !strings.Contains(htmlExport.Content, "新标题") {
		t.Fatalf("html export invalid: %s", htmlExport.Content)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/"+uintToStr(note.ID)+"/export", map[string]any{"format": "pdf"}, token)
	expectOK(t, rec, env)
	if pdf := mustData[testNoteExport](t, env); !strings.Contains(pdf.Content, "@media print") {
		t.Fatalf("pdf export should include print styles")
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/"+uintToStr(note.ID)+"/export", map[string]any{"format": "docx"}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 软删除 → 回收站 → 恢复 → 彻底删除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/notes/"+uintToStr(note.ID), nil, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes", nil, token)
	expectOK(t, rec, env)
	if mustData[testNoteList](t, env).Total != 0 {
		t.Fatalf("note should be excluded from list after soft delete")
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/trash", nil, token)
	expectOK(t, rec, env)
	trash := mustData[testNoteList](t, env)
	if trash.Total != 1 || trash.Items[0].ID != note.ID || trash.Items[0].DeletedAt == nil {
		t.Fatalf("trash list = %+v", trash)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/trash/restore", map[string]any{"ids": []uint64{note.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/"+uintToStr(note.ID), nil, token)
	expectOK(t, rec, env)
	if got := mustData[testNoteDTO](t, env); len(got.Tags) != 1 {
		t.Fatalf("restore should keep tags: %+v", got.Tags)
	}
	// 再删除并彻底删除
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/notes/"+uintToStr(note.ID), nil, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/notes/trash", map[string]any{"ids": []uint64{note.ID}}, token)
	expectOK(t, rec, env)
	if got := mustData[map[string]int64](t, env); got["purged"] != 1 {
		t.Fatalf("purge result = %+v", got)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/"+uintToStr(note.ID), nil, token)
	expectErr(t, rec, env, http.StatusNotFound, 60001)

	// 删除标签后 note_tags 清理（重建便签绑定再删标签）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes", map[string]any{"title": "标签清理", "content": "x", "tag_ids": []uint64{tag.ID}}, token)
	expectOK(t, rec, env)
	n2 := mustData[testNoteDTO](t, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/tags/"+uintToStr(tag.ID), nil, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/"+uintToStr(n2.ID), nil, token)
	expectOK(t, rec, env)
	if got := mustData[testNoteDTO](t, env); len(got.Tags) != 0 {
		t.Fatalf("deleting tag should clean note_tags: %+v", got.Tags)
	}
}

func TestNoteAttachmentsAndSignedAccess(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	// 上传图片附件
	pngData := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")
	img := uploadNoteAttachment(t, h, token, "截图.png", "image/png", pngData)
	if img.ID == 0 || img.Name != "截图.png" || img.Size != int64(len(pngData)) || !img.IsImage || img.MimeType != "image/png" {
		t.Fatalf("unexpected image attachment: %+v", img)
	}
	if !strings.HasPrefix(img.Markdown, "![截图.png](/api/v1/notes/attachments/") || !strings.Contains(img.URL, "uid=") || !strings.Contains(img.URL, "sig=") {
		t.Fatalf("unexpected attachment url/markdown: %+v", img)
	}

	// 稳定签名 URL 无需 Bearer 即可内联访问
	rec := rawRequest(t, h, http.MethodGet, img.URL, nil, "", nil)
	mustRawOK(t, rec)
	if rec.Body.String() != string(pngData) {
		t.Fatalf("attachment body mismatch")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("attachment content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "inline") {
		t.Fatalf("image attachment should be inline, got %q", cd)
	}

	// 签名篡改 / uid 篡改 → 401
	tampered := strings.Replace(img.URL, "sig=", "sig=x", 1)
	rec = rawRequest(t, h, http.MethodGet, tampered, nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered sig status = %d, want 401", rec.Code)
	}
	badUID := strings.Replace(img.URL, "uid="+uintToStr(alice.User.ID), "uid="+uintToStr(alice.User.ID+1), 1)
	rec = rawRequest(t, h, http.MethodGet, badUID, nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered uid status = %d, want 401", rec.Code)
	}

	// 普通附件（文本）强制下载
	txt := uploadNoteAttachment(t, h, token, "说明.txt", "text/plain", []byte("attachment text"))
	if txt.IsImage || !strings.HasPrefix(txt.Markdown, "[说明.txt](") {
		t.Fatalf("unexpected txt attachment: %+v", txt)
	}
	rec = rawRequest(t, h, http.MethodGet, txt.URL, nil, "", nil)
	mustRawOK(t, rec)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "attachment") {
		t.Fatalf("txt attachment disposition = %q, want attachment", cd)
	}

	// 危险类型（html）不得内联，强制附件下载并带 CSP sandbox
	htmlAtt := uploadNoteAttachment(t, h, token, "xss.html", "text/html", []byte("<script>alert(1)</script>"))
	rec = rawRequest(t, h, http.MethodGet, htmlAtt.URL, nil, "", nil)
	mustRawOK(t, rec)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "attachment") {
		t.Fatalf("html attachment disposition = %q, want attachment", cd)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("html attachment CSP = %q, want sandbox", csp)
	}

	// 附件保存在根目录系统文件夹「便签附件」中
	root := getFileItems(t, h, token, "/api/v1/files?parent_id=0")
	foundDir := false
	for _, item := range root.Items {
		if item.Name == "便签附件" && item.Kind == "dir" {
			foundDir = true
		}
	}
	if !foundDir {
		t.Fatalf("system attachment folder not found in root: %+v", root.Items)
	}
}

func TestNoteFileRefsAndSignedAccess(t *testing.T) {
	_, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken

	pngData := []byte("\x89PNG\r\n\x1a\nfake-drive-image")
	img := uploadTestFile(t, h, token, 0, "产品图.png", pngData)
	txtData := []byte("drive plain text")
	txt := uploadTestFile(t, h, token, 0, "周报[草稿].txt", txtData)
	htmlData := []byte("<script>alert(1)</script>")
	htmlFile := uploadTestFile(t, h, token, 0, "page.html", htmlData)
	folder := createTestFolder(t, h, token, 0, "资料夹")

	// 批量生成引用：保持传入顺序；图片内联、其他文件为下载链接；链接文本转义方括号
	rec, env := callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{img.ID, txt.ID}}, token)
	expectOK(t, rec, env)
	refs := mustData[testNoteFileRefs](t, env)
	if len(refs.Items) != 2 {
		t.Fatalf("unexpected refs: %+v", refs.Items)
	}
	imgRef, txtRef := refs.Items[0], refs.Items[1]
	if imgRef.ID != img.ID || imgRef.Name != "产品图.png" || imgRef.Size != int64(len(pngData)) || !imgRef.IsImage || imgRef.Kind != "image" {
		t.Fatalf("unexpected image ref: %+v", imgRef)
	}
	if !strings.HasPrefix(imgRef.URL, "/api/v1/notes/files/"+uintToStr(img.ID)+"?uid="+uintToStr(alice.User.ID)+"&sig=") {
		t.Fatalf("unexpected image ref url: %q", imgRef.URL)
	}
	if imgRef.Markdown != "![产品图.png]("+imgRef.URL+")" {
		t.Fatalf("unexpected image markdown: %q", imgRef.Markdown)
	}
	if txtRef.ID != txt.ID || txtRef.IsImage || txtRef.Kind != "text" {
		t.Fatalf("unexpected txt ref: %+v", txtRef)
	}
	if txtRef.Markdown != `[周报\[草稿\].txt](`+txtRef.URL+`)` {
		t.Fatalf("unexpected txt markdown: %q", txtRef.Markdown)
	}

	// 稳定签名 URL 无需 Bearer：图片内联返回
	rec = rawRequest(t, h, http.MethodGet, imgRef.URL, nil, "", nil)
	mustRawOK(t, rec)
	if rec.Body.String() != string(pngData) {
		t.Fatalf("drive image body mismatch")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("drive image content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "inline") {
		t.Fatalf("drive image should be inline, got %q", cd)
	}

	// 普通文本强制下载，正文一致
	rec = rawRequest(t, h, http.MethodGet, txtRef.URL, nil, "", nil)
	mustRawOK(t, rec)
	if rec.Body.String() != string(txtData) {
		t.Fatalf("drive txt body mismatch")
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "attachment") {
		t.Fatalf("drive txt disposition = %q, want attachment", cd)
	}

	// 危险类型（html）不得内联，强制附件下载并带 CSP sandbox
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{htmlFile.ID}}, token)
	expectOK(t, rec, env)
	htmlRefs := mustData[testNoteFileRefs](t, env)
	rec = rawRequest(t, h, http.MethodGet, htmlRefs.Items[0].URL, nil, "", nil)
	mustRawOK(t, rec)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(strings.ToLower(cd), "attachment") {
		t.Fatalf("html ref disposition = %q, want attachment", cd)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("html ref CSP = %q, want sandbox", csp)
	}

	// 签名篡改 / uid 篡改 → 401
	rec = rawRequest(t, h, http.MethodGet, strings.Replace(imgRef.URL, "sig=", "sig=x", 1), nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered sig status = %d, want 401", rec.Code)
	}
	rec = rawRequest(t, h, http.MethodGet, strings.Replace(imgRef.URL, "uid="+uintToStr(alice.User.ID), "uid="+uintToStr(alice.User.ID+1), 1), nil, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered uid status = %d, want 401", rec.Code)
	}

	// 校验失败场景：空列表 / 文件夹 / 不存在的文件 / 其他用户的文件
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{}}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{folder.ID}}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{img.ID, 999999}}, token)
	expectErr(t, rec, env, http.StatusNotFound, 30001)
	_, bob := registerUser(t, h, "bob", testPassword, testInviteCode)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{img.ID}}, bob.AccessToken)
	expectErr(t, rec, env, http.StatusNotFound, 30001)

	// 附件栏元数据查询：跳过失效引用，不报错；空参数返回空列表
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/file-refs?ids="+uintToStr(img.ID)+","+uintToStr(txt.ID)+",999999", nil, token)
	expectOK(t, rec, env)
	listed := mustData[testNoteFileRefs](t, env)
	if len(listed.Items) != 2 || listed.Items[0].ID != img.ID || listed.Items[1].ID != txt.ID {
		t.Fatalf("unexpected listed refs: %+v", listed.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/file-refs", nil, token)
	expectOK(t, rec, env)
	if empty := mustData[testNoteFileRefs](t, env); len(empty.Items) != 0 {
		t.Fatalf("expected empty refs, got %+v", empty.Items)
	}
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/file-refs?ids=abc", nil, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 隐私空间内的文件：无论是否解锁均不允许引入，元数据查询静默跳过
	secretFolder := createTestFolder(t, h, token, 0, "私密资料")
	secret := uploadTestFile(t, h, token, secretFolder.ID, "机密.txt", []byte("top secret"))
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/folders", map[string]any{"file_id": secretFolder.ID, "password": "1234"}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{secret.ID}}, token)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPI(t, h, http.MethodGet, "/api/v1/notes/file-refs?ids="+uintToStr(img.ID)+","+uintToStr(secret.ID), nil, token)
	expectOK(t, rec, env)
	if one := mustData[testNoteFileRefs](t, env); len(one.Items) != 1 || one.Items[0].ID != img.ID {
		t.Fatalf("privacy ref should be skipped: %+v", one.Items)
	}
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/privacy/unlock", map[string]any{"file_id": secretFolder.ID, "password": "1234"}, token)
	expectOK(t, rec, env)
	unlock := mustData[testPrivacyUnlock](t, env)
	hdrs := map[string]string{"X-Privacy-Token": unlock.UnlockToken}
	rec, env = callAPIWithHeaders(t, h, http.MethodPost, "/api/v1/notes/file-refs", map[string]any{"file_ids": []uint64{secret.ID}}, token, hdrs)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)
	rec, env = callAPIWithHeaders(t, h, http.MethodGet, "/api/v1/notes/file-refs?ids="+uintToStr(secret.ID), nil, token, hdrs)
	expectOK(t, rec, env)
	if hidden := mustData[testNoteFileRefs](t, env); len(hidden.Items) != 0 {
		t.Fatalf("unlocked privacy ref should still be skipped: %+v", hidden.Items)
	}

	// 已引用的文件被移入隐私空间后，稳定签名 URL 立即受隐私门禁拦截（不再可访问）
	rec, env = callAPIWithHeaders(t, h, http.MethodPost, "/api/v1/files/move", map[string]any{"ids": []uint64{img.ID}, "target_parent_id": secretFolder.ID}, token, hdrs)
	expectOK(t, rec, env)
	rec = rawRequest(t, h, http.MethodGet, imgRef.URL, nil, "", nil)
	if rec.Code == http.StatusOK {
		t.Fatalf("moved-into-privacy file should no longer be served via note signed url")
	}
	if !strings.Contains(rec.Body.String(), "70001") {
		t.Fatalf("expected privacy gate error, got status=%d body=%s", rec.Code, rec.Body.String())
	}
}
