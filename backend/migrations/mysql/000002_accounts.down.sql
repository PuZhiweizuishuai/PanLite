-- 000002_accounts down：回滚账户与权限相关表
DROP TABLE IF EXISTS `audit_logs`;
DROP TABLE IF EXISTS `login_logs`;
DROP TABLE IF EXISTS `refresh_tokens`;
DROP TABLE IF EXISTS `user_quotas`;
DROP TABLE IF EXISTS `storage_policies`;
DROP TABLE IF EXISTS `casbin_rule`;
DROP TABLE IF EXISTS `user_roles`;
DROP TABLE IF EXISTS `roles`;
DROP TABLE IF EXISTS `users`;