package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"panlite/internal/repository"
)

// 历史数据保留策略（docs/06 §12）：
// 审计日志与任务中心记录最多保留 30 天，由 purge_history 周期任务（每日一次、启动即执行）
// 分批清理，避免长期运行导致数据表与索引持续膨胀、拖慢查询与写入。
const (
	// HistoryRetentionDays 审计日志与任务中心记录的保留天数上限。
	HistoryRetentionDays = 30
	// historyPurgeBatchSize 单批清理条数：控制单条 DELETE 规模，避免长时间持有数据库写锁。
	historyPurgeBatchSize = 1000
)

// HistoryService 负责按保留期清理历史数据（审计日志 / 任务中心记录）。
type HistoryService struct {
	store  *repository.Store
	logger *slog.Logger
}

// NewHistoryService 创建历史数据清理服务。
func NewHistoryService(store *repository.Store, logger *slog.Logger) *HistoryService {
	if logger == nil {
		logger = slog.Default()
	}
	return &HistoryService{store: store, logger: logger}
}

// PurgeHistoryResult 是一次历史数据清理的统计结果。
type PurgeHistoryResult struct {
	RetentionDays    int       `json:"retention_days"`
	Cutoff           time.Time `json:"cutoff"`
	AuditLogsDeleted int64     `json:"audit_logs_deleted"`
	TasksDeleted     int64     `json:"tasks_deleted"`
	TransfersDeleted int64     `json:"transfers_deleted"`
}

// PurgeExpired 删除超过保留期的审计日志与已结束任务记录（幂等）。
// 审计日志按 created_at 判定；任务 / 传输记录仅清理终态且按 updated_at 判定，
// 不会删除 pending / running 任务，也不会清理超过保留期但尚未结束的任务。
func (s *HistoryService) PurgeExpired(ctx context.Context, now time.Time) (*PurgeHistoryResult, error) {
	cutoff := now.AddDate(0, 0, -HistoryRetentionDays)
	auditDeleted, err := s.store.Logs.DeleteAuditLogsBefore(ctx, cutoff, historyPurgeBatchSize)
	if err != nil {
		return nil, fmt.Errorf("清理过期审计日志失败: %w", err)
	}
	taskDeleted, err := s.store.Tasks.DeleteFinishedBefore(ctx, cutoff, historyPurgeBatchSize)
	if err != nil {
		return nil, fmt.Errorf("清理过期任务记录失败: %w", err)
	}
	transferDeleted, err := s.store.Transfers.DeleteFinishedBefore(ctx, cutoff, historyPurgeBatchSize)
	if err != nil {
		return nil, fmt.Errorf("清理过期传输记录失败: %w", err)
	}
	return &PurgeHistoryResult{
		RetentionDays:    HistoryRetentionDays,
		Cutoff:           cutoff,
		AuditLogsDeleted: auditDeleted,
		TasksDeleted:     taskDeleted,
		TransfersDeleted: transferDeleted,
	}, nil
}

// HandlePurgeHistoryTask 是 purge_history 周期任务处理器。
func (s *HistoryService) HandlePurgeHistoryTask(ctx context.Context, _ json.RawMessage) (any, error) {
	res, err := s.PurgeExpired(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	if res.AuditLogsDeleted > 0 || res.TasksDeleted > 0 || res.TransfersDeleted > 0 {
		s.logger.Info("已清理超过保留期的审计日志与任务记录",
			"retention_days", res.RetentionDays,
			"cutoff", res.Cutoff.Format(time.RFC3339),
			"audit_logs_deleted", res.AuditLogsDeleted,
			"tasks_deleted", res.TasksDeleted,
			"transfers_deleted", res.TransfersDeleted,
		)
	}
	return map[string]any{
		"retention_days":     res.RetentionDays,
		"cutoff":             res.Cutoff.Format(time.RFC3339),
		"audit_logs_deleted": res.AuditLogsDeleted,
		"tasks_deleted":      res.TasksDeleted,
		"transfers_deleted":  res.TransfersDeleted,
	}, nil
}
