-- 000013_login_history_index：登录历史按用户 + 时间查询的复合索引
ALTER TABLE `login_logs` ADD KEY `idx_login_logs_user_created_at` (`user_id`, `created_at`);
