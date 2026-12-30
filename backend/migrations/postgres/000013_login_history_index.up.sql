-- 000013_login_history_index：登录历史按用户 + 时间查询的复合索引
CREATE INDEX IF NOT EXISTS idx_login_logs_user_created_at ON "login_logs" ("user_id", "created_at");
