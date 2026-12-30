-- 000013_login_history_index（回滚）：移除登录历史复合索引
ALTER TABLE `login_logs` DROP INDEX `idx_login_logs_user_created_at`;
