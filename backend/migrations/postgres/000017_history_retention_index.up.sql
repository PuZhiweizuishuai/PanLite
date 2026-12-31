-- 000017_history_retention_index：任务记录按状态 + 更新时间清理过期终态任务索引
CREATE INDEX IF NOT EXISTS idx_tasks_status_updated_at ON "tasks" ("status", "updated_at");
