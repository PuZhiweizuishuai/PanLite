-- 000002_accounts：账户与权限（docs/03 §3.1~3.5、§3.9 refresh_tokens、§3.13~3.14）

CREATE TABLE IF NOT EXISTS `users` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `username` VARCHAR(64) NOT NULL,
    `email` VARCHAR(255) NULL,
    `password_hash` VARCHAR(255) NOT NULL,
    `nickname` VARCHAR(64) NOT NULL DEFAULT '',
    `avatar` VARCHAR(512) NOT NULL DEFAULT '',
    `bio` VARCHAR(500) NOT NULL DEFAULT '',
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    `default_policy_id` BIGINT NOT NULL DEFAULT 0,
    `language` VARCHAR(16) NOT NULL DEFAULT 'zh-CN',
    `theme` VARCHAR(16) NOT NULL DEFAULT 'system',
    `default_view` VARCHAR(16) NOT NULL DEFAULT 'list',
    `email_verified_at` DATETIME NULL,
    `must_change_password` TINYINT(1) NOT NULL DEFAULT 0,
    `totp_secret` VARCHAR(255) NULL,
    `totp_enabled` TINYINT(1) NOT NULL DEFAULT 0,
    `last_login_at` DATETIME NULL,
    `last_login_ip` VARCHAR(64) NOT NULL DEFAULT '',
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    `deleted_at` DATETIME NULL,
    UNIQUE KEY `idx_users_username` (`username`),
    UNIQUE KEY `idx_users_email` (`email`),
    KEY `idx_users_deleted_at` (`deleted_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `roles` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `name` VARCHAR(32) NOT NULL,
    `display_name` VARCHAR(64) NOT NULL,
    `description` VARCHAR(255) NOT NULL DEFAULT '',
    `is_builtin` TINYINT(1) NOT NULL DEFAULT 0,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    UNIQUE KEY `idx_roles_name` (`name`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `user_roles` (
    `user_id` BIGINT NOT NULL,
    `role_id` BIGINT NOT NULL,
    PRIMARY KEY (`user_id`, `role_id`),
    KEY `idx_user_roles_role_id` (`role_id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `casbin_rule` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `ptype` VARCHAR(100),
    `v0` VARCHAR(100),
    `v1` VARCHAR(100),
    `v2` VARCHAR(100),
    `v3` VARCHAR(100),
    `v4` VARCHAR(100),
    `v5` VARCHAR(100)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `storage_policies` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `name` VARCHAR(64) NOT NULL,
    `driver` VARCHAR(16) NOT NULL,
    `config` JSON NOT NULL,
    `root_path` VARCHAR(512) NOT NULL DEFAULT '',
    `transfer_mode` VARCHAR(16) NOT NULL DEFAULT 'proxy',
    `max_file_size` BIGINT NOT NULL DEFAULT 0,
    `chunk_size` BIGINT NOT NULL DEFAULT 0,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    `is_default` TINYINT(1) NOT NULL DEFAULT 0,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `user_quotas` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NOT NULL,
    `policy_id` BIGINT NOT NULL,
    `quota_bytes` BIGINT NOT NULL DEFAULT 0,
    `used_bytes` BIGINT NOT NULL DEFAULT 0,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    UNIQUE KEY `idx_user_quotas_user_policy` (`user_id`, `policy_id`),
    KEY `idx_user_quotas_policy_id` (`policy_id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `refresh_tokens` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NOT NULL,
    `token_hash` CHAR(64) NOT NULL,
    `family_id` VARCHAR(36) NOT NULL,
    `expires_at` DATETIME NOT NULL,
    `revoked_at` DATETIME NULL,
    `user_agent` VARCHAR(255) NOT NULL DEFAULT '',
    `ip` VARCHAR(64) NOT NULL DEFAULT '',
    `created_at` DATETIME NOT NULL,
    `last_used_at` DATETIME NULL,
    UNIQUE KEY `idx_refresh_tokens_token_hash` (`token_hash`),
    KEY `idx_refresh_tokens_user_id` (`user_id`),
    KEY `idx_refresh_tokens_family_id` (`family_id`),
    KEY `idx_refresh_tokens_expires_at` (`expires_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `login_logs` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NULL,
    `username` VARCHAR(64) NOT NULL DEFAULT '',
    `ip` VARCHAR(64) NOT NULL DEFAULT '',
    `ua` VARCHAR(255) NOT NULL DEFAULT '',
    `success` TINYINT(1) NOT NULL DEFAULT 0,
    `reason` VARCHAR(128) NOT NULL DEFAULT '',
    `created_at` DATETIME NOT NULL,
    KEY `idx_login_logs_user_id` (`user_id`),
    KEY `idx_login_logs_created_at` (`created_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `audit_logs` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NOT NULL DEFAULT 0,
    `action` VARCHAR(64) NOT NULL,
    `resource_type` VARCHAR(32) NOT NULL DEFAULT '',
    `resource_id` BIGINT NOT NULL DEFAULT 0,
    `ip` VARCHAR(64) NOT NULL DEFAULT '',
    `ua` VARCHAR(255) NOT NULL DEFAULT '',
    `detail` JSON NULL,
    `created_at` DATETIME NOT NULL,
    KEY `idx_audit_logs_user_id` (`user_id`),
    KEY `idx_audit_logs_action` (`action`),
    KEY `idx_audit_logs_created_at` (`created_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;