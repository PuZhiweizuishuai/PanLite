-- 000011_email_2fa（回滚）：移除邮箱二次验证开关
ALTER TABLE `users` DROP COLUMN `email_2fa_enabled`;