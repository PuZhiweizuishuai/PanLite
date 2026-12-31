-- 000017_history_retention_index（回滚）：移除任务记录清理索引
ALTER TABLE `tasks` DROP INDEX `idx_tasks_status_updated_at`;
