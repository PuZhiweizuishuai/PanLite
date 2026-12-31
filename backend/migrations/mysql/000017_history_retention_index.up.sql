-- 000017_history_retention_index：任务记录按状态 + 更新时间清理过期终态任务索引
ALTER TABLE `tasks` ADD KEY `idx_tasks_status_updated_at` (`status`, `updated_at`);
