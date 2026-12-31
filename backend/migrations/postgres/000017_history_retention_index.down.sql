-- 000017_history_retention_index（回滚）：移除任务记录清理索引
DROP INDEX IF EXISTS idx_tasks_status_updated_at;
