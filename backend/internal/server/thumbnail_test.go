package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"panlite/internal/model"
)

func makeTestPNG(t *testing.T, w, h int, tint uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 255 / w),
				G: uint8(y * 255 / h),
				B: tint,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码测试 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

func thumbnailPathFor(srv *Server, policyID uint64, hash, ext string) string {
	obj := objectFilePath(srv, policyID, hash, ext)
	return filepath.Join(filepath.Dir(obj), hash+".thumb.jpg")
}

// processAllTasks 手动驱动任务池清空待执行任务（测试中任务池未启动 worker loop）。
func processAllTasks(t *testing.T, srv *Server) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < 100; i++ {
		processed, err := srv.svcs.Tasks.ProcessOne(ctx)
		if err != nil {
			t.Fatalf("处理后台任务失败: %v", err)
		}
		if !processed {
			return
		}
	}
	t.Fatalf("后台任务未在预期次数内清空")
}

func findFileDTO(t *testing.T, h http.Handler, token string, id uint64) testFileDTO {
	t.Helper()
	list := listTestFiles(t, h, token, "")
	for _, it := range list.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("列表中未找到文件 %d", id)
	return testFileDTO{}
}

func TestThumbnailSettingAndAsyncGeneration(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	token := alice.AccessToken
	admin := adminLogin(t, srv, h)

	// 1. 默认关闭：上传的图片不生成缩略图，也不入队任务
	pngA := makeTestPNG(t, 800, 600, 80)
	imgOff := uploadTestFile(t, h, token, 0, "off.png", pngA)
	if imgOff.HasThumbnail || imgOff.ThumbnailStatus != "" {
		t.Fatalf("默认关闭时不应有缩略图状态: %+v", imgOff)
	}
	thumbOff := thumbnailPathFor(srv, imgOff.PolicyID, imgOff.SHA256, "png")
	if _, err := os.Stat(thumbOff); !os.IsNotExist(err) {
		t.Fatalf("默认关闭时缩略图文件不应存在: %v", err)
	}

	// 系统设置默认 thumbnail_enabled=false
	rec, env := callAPI(t, h, http.MethodGet, "/api/v1/admin/settings", nil, admin.AccessToken)
	expectOK(t, rec, env)
	settings := mustData[struct {
		ThumbnailEnabled bool `json:"thumbnail_enabled"`
	}](t, env)
	if settings.ThumbnailEnabled {
		t.Fatalf("缩略图设置默认应关闭")
	}

	// 2. 开启缩略图（热生效）
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"thumbnail_enabled": true,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	enabled := mustData[struct {
		ThumbnailEnabled bool `json:"thumbnail_enabled"`
	}](t, env)
	if !enabled.ThumbnailEnabled {
		t.Fatalf("开启缩略图设置未生效")
	}

	// 非图片文件不生成缩略图
	txt := uploadTestFile(t, h, token, 0, "note.txt", []byte("plain text content"))
	if txt.HasThumbnail || txt.ThumbnailStatus != "" || txt.ThumbnailKind != "" {
		t.Fatalf("非图片文件不应有缩略图标记: %+v", txt)
	}

	// 视频文件：预留缩略图 / 封面标记（thumbnail_kind=video），当前不生成封面
	videoData := []byte("fake mp4 bytes for marker test")
	video := uploadTestFile(t, h, token, 0, "clip.mp4", videoData)
	if video.HasThumbnail || video.ThumbnailStatus != "" || video.ThumbnailKind != "video" {
		t.Fatalf("视频文件缩略图标记异常: %+v", video)
	}

	// 3. 开启后上传图片：仅登记 pending 并入队，不阻塞上传（此时尚未生成缩略图文件）
	pngB := makeTestPNG(t, 1200, 800, 140)
	imgOn := uploadTestFile(t, h, token, 0, "on.png", pngB)
	if imgOn.HasThumbnail {
		t.Fatalf("异步生成完成前 has_thumbnail 应为 false: %+v", imgOn)
	}
	if imgOn.ThumbnailStatus != model.ThumbnailStatusPending || imgOn.ThumbnailKind != "image" {
		t.Fatalf("上传响应应标记 pending/image: %+v", imgOn)
	}
	objOn := objectFilePath(srv, imgOn.PolicyID, imgOn.SHA256, "png")
	thumbOn := thumbnailPathFor(srv, imgOn.PolicyID, imgOn.SHA256, "png")
	if _, err := os.Stat(thumbOn); !os.IsNotExist(err) {
		t.Fatalf("任务执行前缩略图文件不应存在: %v", err)
	}
	var taskCount int64
	if err := srv.db.Model(&model.Task{}).Where("type = ? AND status = ?", model.TaskTypeThumbnail, model.TaskStatusPending).Count(&taskCount).Error; err != nil {
		t.Fatalf("查询缩略图任务失败: %v", err)
	}
	if taskCount != 1 {
		t.Fatalf("应入队 1 个缩略图任务，实际 %d", taskCount)
	}

	// 4. 消费后台任务：生成缩略图 → 同目录保存、JPEG 且 ≤ 50KB、文件记录更新为 ready
	processAllTasks(t, srv)
	if filepath.Dir(thumbOn) != filepath.Dir(objOn) {
		t.Fatalf("缩略图应与图片位于同一目录: %s vs %s", thumbOn, objOn)
	}
	thumbInfo, err := os.Stat(thumbOn)
	if err != nil {
		t.Fatalf("缩略图文件未生成: %v", err)
	}
	if thumbInfo.Size() <= 0 || thumbInfo.Size() > 50*1024 {
		t.Fatalf("缩略图体积超限: %d bytes", thumbInfo.Size())
	}
	thumbData, err := os.ReadFile(thumbOn)
	if err != nil {
		t.Fatalf("读取缩略图失败: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumbData))
	if err != nil {
		t.Fatalf("缩略图不是合法 JPEG: %v", err)
	}
	if cfg.Width > 320 || cfg.Height > 320 {
		t.Fatalf("缩略图尺寸过大: %dx%d", cfg.Width, cfg.Height)
	}
	after := findFileDTO(t, h, token, imgOn.ID)
	if !after.HasThumbnail || after.ThumbnailStatus != model.ThumbnailStatusReady {
		t.Fatalf("任务完成后文件缩略图标记异常: %+v", after)
	}

	// 列表 DTO 标记：图片有 / 无缩略图与视频标记
	if got := findFileDTO(t, h, token, imgOff.ID); got.HasThumbnail || got.ThumbnailStatus != "" {
		t.Fatalf("关闭期间上传的图片不应有缩略图: %+v", got)
	}
	if got := findFileDTO(t, h, token, txt.ID); got.HasThumbnail || got.ThumbnailKind != "" {
		t.Fatalf("文本文件缩略图标记异常: %+v", got)
	}
	if got := findFileDTO(t, h, token, video.ID); got.HasThumbnail || got.ThumbnailKind != "video" {
		t.Fatalf("视频文件应保留 has_thumbnail/video 标记: %+v", got)
	}

	// 5. 批量缩略图地址：仅返回有缩略图的文件
	rec, env = callAPI(t, h, http.MethodGet,
		"/api/v1/files/thumbnails?ids="+uintToStr(imgOff.ID)+","+uintToStr(imgOn.ID)+","+uintToStr(txt.ID)+","+uintToStr(video.ID), nil, token)
	expectOK(t, rec, env)
	thumbRes := mustData[struct {
		Items []struct {
			FileID uint64 `json:"file_id"`
			URL    string `json:"url"`
		} `json:"items"`
	}](t, env)
	if len(thumbRes.Items) != 1 || thumbRes.Items[0].FileID != imgOn.ID || thumbRes.Items[0].URL == "" {
		t.Fatalf("缩略图地址结果异常: %+v", thumbRes.Items)
	}

	// 6. 签名缩略图地址可访问且返回 JPEG 内容；伪造签名拒绝
	recRaw := rawRequest(t, h, http.MethodGet, thumbRes.Items[0].URL, nil, "", nil)
	mustRawOK(t, recRaw)
	if ct := recRaw.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("缩略图 Content-Type = %q", ct)
	}
	if !bytes.Equal(recRaw.Body.Bytes(), thumbData) {
		t.Fatalf("缩略图接口内容与落盘文件不一致")
	}
	recBad := rawRequest(t, h, http.MethodGet, "/api/v1/thumbnail/"+uintToStr(imgOn.ID)+"?uid=1&exp=9999999999&sig=invalid", nil, "", nil)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("非法缩略图签名应返回 401，实际 %d", recBad.Code)
	}

	// 7. 秒传同内容：异步入队并复用已有缩略图
	sum := sha256.Sum256(pngB)
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/uploads/instant", map[string]any{
		"parent_id": 0, "name": "on-copy.png", "size": len(pngB), "sha256": hex.EncodeToString(sum[:]),
	}, token)
	expectOK(t, rec, env)
	instant := mustData[testInstantResult](t, env)
	if !instant.Instant || instant.File.HasThumbnail || instant.File.ThumbnailStatus != model.ThumbnailStatusPending {
		t.Fatalf("秒传响应应标记 pending 后异步生成: %+v", instant)
	}
	processAllTasks(t, srv)
	instantDone := findFileDTO(t, h, token, instant.File.ID)
	if !instantDone.HasThumbnail || instantDone.ThumbnailStatus != model.ThumbnailStatusReady {
		t.Fatalf("秒传图片异步生成缩略图后应就绪: %+v", instantDone)
	}

	// 复制已就绪图片：直接继承缩略图标记（无需再次生成）
	rec, env = callAPI(t, h, http.MethodPost, "/api/v1/files/copy", map[string]any{
		"ids": []uint64{imgOn.ID}, "target_parent_id": 0,
	}, token)
	expectOK(t, rec, env)
	copied := mustData[testBatchResult](t, env)
	if len(copied.Items) != 1 || !copied.Items[0].HasThumbnail || copied.Items[0].ThumbnailStatus != model.ThumbnailStatusReady {
		t.Fatalf("复制文件应继承缩略图标记: %+v", copied.Items)
	}

	// 8. 损坏图片：上传成功但后台生成失败，状态置为 failed，不阻塞上传
	bad := uploadTestFile(t, h, token, 0, "broken.png", []byte("this is not a real png image"))
	if bad.ThumbnailStatus != model.ThumbnailStatusPending {
		t.Fatalf("损坏图片上传应先标记 pending: %+v", bad)
	}
	processAllTasks(t, srv)
	badAfter := findFileDTO(t, h, token, bad.ID)
	if badAfter.HasThumbnail || badAfter.ThumbnailStatus != model.ThumbnailStatusFailed {
		t.Fatalf("损坏图片缩略图状态应为 failed: %+v", badAfter)
	}

	// 9. 彻底删除带缩略图的图片：对象与缩略图一并清理
	pngC := makeTestPNG(t, 640, 480, 200)
	imgDel := uploadTestFile(t, h, token, 0, "del.png", pngC)
	processAllTasks(t, srv)
	delObj := objectFilePath(srv, imgDel.PolicyID, imgDel.SHA256, "png")
	delThumb := thumbnailPathFor(srv, imgDel.PolicyID, imgDel.SHA256, "png")
	if _, err := os.Stat(delThumb); err != nil {
		t.Fatalf("待删除图片的缩略图应已生成: %v", err)
	}
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{imgDel.ID}}, token)
	expectOK(t, rec, env)
	rec, env = callAPI(t, h, http.MethodDelete, "/api/v1/trash", map[string]any{"ids": []uint64{imgDel.ID}}, token)
	expectOK(t, rec, env)
	purged := mustData[testPurgeResult](t, env)
	if purged.ObjectsRemoved != 1 {
		t.Fatalf("彻底删除应统计 1 个对象: %+v", purged)
	}
	if _, err := os.Stat(delObj); !os.IsNotExist(err) {
		t.Fatalf("彻底删除后对象应被移除: %v", err)
	}
	if _, err := os.Stat(delThumb); !os.IsNotExist(err) {
		t.Fatalf("彻底删除后缩略图应被移除: %v", err)
	}

	// 10. 关闭后新上传图片不再生成缩略图 / 不入队
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{
		"thumbnail_enabled": false,
	}, admin.AccessToken)
	expectOK(t, rec, env)
	pngD := makeTestPNG(t, 500, 400, 20)
	imgAfterOff := uploadTestFile(t, h, token, 0, "after-off.png", pngD)
	if imgAfterOff.HasThumbnail || imgAfterOff.ThumbnailStatus != "" {
		t.Fatalf("关闭后新上传图片不应生成缩略图: %+v", imgAfterOff)
	}
	if _, err := os.Stat(thumbnailPathFor(srv, imgAfterOff.PolicyID, imgAfterOff.SHA256, "png")); !os.IsNotExist(err) {
		t.Fatalf("关闭后不应产生缩略图文件: %v", err)
	}
	var total int64
	if err := srv.db.Model(&model.Task{}).Where("type = ?", model.TaskTypeThumbnail).Count(&total).Error; err != nil {
		t.Fatalf("统计缩略图任务失败: %v", err)
	}
	var done int64
	if err := srv.db.Model(&model.Task{}).Where("type = ? AND status = ?", model.TaskTypeThumbnail, model.TaskStatusDone).Count(&done).Error; err != nil {
		t.Fatalf("统计缩略图任务失败: %v", err)
	}
	// 预期任务：imgOn / instant / bad / imgDel 共 4 条（关闭后的 imgAfterOff 不入队）
	if total != 4 || done != 4 {
		t.Fatalf("缩略图任务数量异常: total=%d done=%d", total, done)
	}
}

func TestThumbnailRefreshMissing(t *testing.T) {
	srv, h, alice := newFileTestEnv(t, nil)
	admin := adminLogin(t, srv, h)
	const refreshURL = "/api/v1/admin/settings/thumbnails/refresh"

	type refreshResult struct {
		Enqueued       int `json:"enqueued"`
		SkippedPending int `json:"skipped_pending"`
		Failed         int `json:"failed"`
	}

	// 1. 关闭状态下上传存量图片（含损坏图片）与普通文件；回收站中的图片不参与补生成
	good := uploadTestFile(t, h, alice.AccessToken, 0, "old-good.png", makeTestPNG(t, 900, 700, 100))
	broken := uploadTestFile(t, h, alice.AccessToken, 0, "old-broken.png", []byte("not a real png"))
	note := uploadTestFile(t, h, alice.AccessToken, 0, "old-note.txt", []byte("plain text"))
	trashed := uploadTestFile(t, h, alice.AccessToken, 0, "old-trashed.png", makeTestPNG(t, 500, 400, 60))
	rec, env := callAPI(t, h, http.MethodDelete, "/api/v1/files", map[string]any{"ids": []uint64{trashed.ID}}, alice.AccessToken)
	expectOK(t, rec, env)

	// 未开启缩略图功能时刷新应被拒绝
	rec, env = callAPI(t, h, http.MethodPost, refreshURL, map[string]any{}, admin.AccessToken)
	expectErr(t, rec, env, http.StatusBadRequest, 90001)

	// 2. 开启缩略图功能；普通用户调用刷新应 403
	rec, env = callAPI(t, h, http.MethodPut, "/api/v1/admin/settings", map[string]any{"thumbnail_enabled": true}, admin.AccessToken)
	expectOK(t, rec, env)
	rec, _ = callAPI(t, h, http.MethodPost, refreshURL, map[string]any{}, alice.AccessToken)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("普通用户不应有权限刷新存量缩略图，实际 %d", rec.Code)
	}

	// 3. 首次刷新：仅入队未删除的图片（good + broken），跳过文本与回收站图片
	rec, env = callAPI(t, h, http.MethodPost, refreshURL, map[string]any{}, admin.AccessToken)
	expectOK(t, rec, env)
	res := mustData[refreshResult](t, env)
	if res.Enqueued != 2 || res.SkippedPending != 0 || res.Failed != 0 {
		t.Fatalf("首次刷新结果异常: %+v", res)
	}
	if got := findFileDTO(t, h, alice.AccessToken, good.ID); got.ThumbnailStatus != model.ThumbnailStatusPending {
		t.Fatalf("存量图片刷新后应标记 pending: %+v", got)
	}
	if got := findFileDTO(t, h, alice.AccessToken, note.ID); got.ThumbnailStatus != "" || got.HasThumbnail {
		t.Fatalf("文本文件不应被刷新标记: %+v", got)
	}

	// 4. 重复点击刷新：已在队列中的文件跳过，不重复入队
	rec, env = callAPI(t, h, http.MethodPost, refreshURL, map[string]any{}, admin.AccessToken)
	expectOK(t, rec, env)
	res = mustData[refreshResult](t, env)
	if res.Enqueued != 0 || res.SkippedPending != 2 || res.Failed != 0 {
		t.Fatalf("重复刷新结果异常: %+v", res)
	}
	var pendingCount int64
	if err := srv.db.Model(&model.Task{}).
		Where("type = ? AND status = ?", model.TaskTypeThumbnail, model.TaskStatusPending).
		Count(&pendingCount).Error; err != nil {
		t.Fatalf("统计缩略图任务失败: %v", err)
	}
	if pendingCount != 2 {
		t.Fatalf("应恰好入队 2 个缩略图任务，实际 %d", pendingCount)
	}

	// 5. 消费任务：正常图片生成缩略图并置 ready；损坏图片置 failed 且不阻塞其它文件
	processAllTasks(t, srv)
	thumbPath := thumbnailPathFor(srv, good.PolicyID, good.SHA256, "png")
	if info, err := os.Stat(thumbPath); err != nil || info.Size() <= 0 {
		t.Fatalf("存量图片缩略图未生成: %v", err)
	}
	goodAfter := findFileDTO(t, h, alice.AccessToken, good.ID)
	if !goodAfter.HasThumbnail || goodAfter.ThumbnailStatus != model.ThumbnailStatusReady {
		t.Fatalf("存量图片补生成后状态异常: %+v", goodAfter)
	}
	brokenAfter := findFileDTO(t, h, alice.AccessToken, broken.ID)
	if brokenAfter.HasThumbnail || brokenAfter.ThumbnailStatus != model.ThumbnailStatusFailed {
		t.Fatalf("损坏图片补生成后应失败: %+v", brokenAfter)
	}

	// 6. 再次刷新：仅重试 failed 的损坏图片，已就绪图片不再重复入队
	rec, env = callAPI(t, h, http.MethodPost, refreshURL, map[string]any{}, admin.AccessToken)
	expectOK(t, rec, env)
	res = mustData[refreshResult](t, env)
	if res.Enqueued != 1 || res.SkippedPending != 0 || res.Failed != 0 {
		t.Fatalf("失败文件重试刷新结果异常: %+v", res)
	}
	processAllTasks(t, srv)
	if got := findFileDTO(t, h, alice.AccessToken, broken.ID); got.ThumbnailStatus != model.ThumbnailStatusFailed {
		t.Fatalf("损坏图片重试后仍应为 failed: %+v", got)
	}

	// 7. 管理操作写入审计日志
	var auditCount int64
	if err := srv.db.Model(&model.AuditLog{}).Where("action = ?", "setting.thumbnail_refresh").Count(&auditCount).Error; err != nil {
		t.Fatalf("查询审计日志失败: %v", err)
	}
	if auditCount == 0 {
		t.Fatalf("刷新存量缩略图应写入审计日志")
	}
}
