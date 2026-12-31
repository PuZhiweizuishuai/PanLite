package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"panlite/internal/model"
	"panlite/internal/service"
)

// TestPurgeHistoryRetention 验证 purge_history 任务按 30 天保留期清理审计日志与已结束任务，
// 不误删保留期内记录以及尚未结束（pending / running）的任务。
func TestPurgeHistoryRetention(t *testing.T) {
	srv, _, alice := newFileTestEnv(t, nil)
	ctx := context.Background()
	now := time.Now()
	old := now.AddDate(0, 0, -(service.HistoryRetentionDays + 10))
	fresh := now.AddDate(0, 0, -2)

	// 审计日志：40 天前应删除，2 天前应保留
	oldAudit := &model.AuditLog{UserID: alice.User.ID, Action: "test.retention.old", CreatedAt: old}
	freshAudit := &model.AuditLog{UserID: alice.User.ID, Action: "test.retention.fresh", CreatedAt: fresh}
	if err := srv.db.Create(oldAudit).Error; err != nil {
		t.Fatalf("写入旧审计日志失败: %v", err)
	}
	if err := srv.db.Create(freshAudit).Error; err != nil {
		t.Fatalf("写入新审计日志失败: %v", err)
	}

	createTask := func(taskType, status string, created, updated time.Time, runAfter time.Time) *model.Task {
		t.Helper()
		task := &model.Task{
			Type:        taskType,
			Status:      status,
			Priority:    0,
			Attempts:    1,
			MaxAttempts: 3,
			RunAfter:    runAfter,
			CreatedAt:   created,
			UpdatedAt:   updated,
		}
		if status == model.TaskStatusRunning {
			task.LockedAt = &created
			task.LockedBy = "test-worker"
		}
		if err := srv.db.Create(task).Error; err != nil {
			t.Fatalf("写入任务(%s/%s)失败: %v", taskType, status, err)
		}
		// GORM Create 可能按默认时间钩子改写时间字段，这里用 Exec 精确回填
		if err := srv.db.Exec("UPDATE tasks SET created_at = ?, updated_at = ? WHERE id = ?", created, updated, task.ID).Error; err != nil {
			t.Fatalf("回填任务时间失败: %v", err)
		}
		return task
	}

	oldDone := createTask("retention_done", model.TaskStatusDone, old, old, old)
	oldFailed := createTask("retention_failed", model.TaskStatusFailed, old, old, old)
	freshDone := createTask("retention_fresh_done", model.TaskStatusDone, fresh, fresh, fresh)
	// 尚未结束的任务即便创建较早也不应被清理
	oldPending := createTask("retention_pending", model.TaskStatusPending, old, old, now.Add(24*time.Hour))
	oldRunning := createTask("retention_running", model.TaskStatusRunning, old, old, old)
	freshPending := createTask("retention_fresh_pending", model.TaskStatusPending, fresh, fresh, now.Add(24*time.Hour))

	pool := srv.Services().Tasks
	if _, err := pool.Enqueue(ctx, model.TaskTypePurgeHistory, map[string]any{"scheduled": true}, 0); err != nil {
		t.Fatalf("入队 purge_history 失败: %v", err)
	}
	processed, err := pool.ProcessOne(ctx)
	if err != nil || !processed {
		t.Fatalf("执行 purge_history 失败: processed=%v err=%v", processed, err)
	}

	var count int64
	srv.db.Model(&model.AuditLog{}).Where("id = ?", oldAudit.ID).Count(&count)
	if count != 0 {
		t.Fatal("超过 30 天的审计日志应被清理")
	}
	srv.db.Model(&model.AuditLog{}).Where("id = ?", freshAudit.ID).Count(&count)
	if count != 1 {
		t.Fatal("保留期内的审计日志不应被清理")
	}

	expectGone := map[string][]uint64{
		"旧 done 任务":   {oldDone.ID},
		"旧 failed 任务": {oldFailed.ID},
	}
	for name, ids := range expectGone {
		var n int64
		srv.db.Model(&model.Task{}).Where("id IN ?", ids).Count(&n)
		if n != 0 {
			t.Fatalf("%s 应被清理，仍剩 %d 条", name, n)
		}
	}
	expectKept := map[string]uint64{
		"保留期内 done 任务":  freshDone.ID,
		"超期 pending 任务": oldPending.ID,
		"超期 running 任务": oldRunning.ID,
		"保留期内 pending":  freshPending.ID,
	}
	for name, id := range expectKept {
		var n int64
		srv.db.Model(&model.Task{}).Where("id = ?", id).Count(&n)
		if n != 1 {
			t.Fatalf("%s 不应被清理", name)
		}
	}

	var purgeTask model.Task
	if err := srv.db.Where("type = ?", model.TaskTypePurgeHistory).Order("id DESC").First(&purgeTask).Error; err != nil {
		t.Fatalf("查询 purge_history 任务失败: %v", err)
	}
	if purgeTask.Status != model.TaskStatusDone || purgeTask.Result == nil {
		t.Fatalf("purge_history 任务状态异常: %+v", purgeTask)
	}
	result := *purgeTask.Result
	if !strings.Contains(result, `"audit_logs_deleted":1`) || !strings.Contains(result, `"tasks_deleted":2`) {
		t.Fatalf("purge_history 清理统计异常: %s", result)
	}
	if !strings.Contains(result, `"retention_days":30`) {
		t.Fatalf("purge_history 缺少保留天数: %s", result)
	}
}
