-- 000014_webdav：用户 WebDAV 开关与设备凭据（每台设备独立应用密码，可单独吊销）
ALTER TABLE `users` ADD COLUMN `webdav_enabled` TINYINT(1) NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS `webdav_credentials` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NOT NULL,
    `name` VARCHAR(64) NOT NULL,
    `password_hash` VARCHAR(255) NOT NULL,
    `last_used_at` DATETIME NULL,
    `last_ip` VARCHAR(64) NOT NULL DEFAULT '',
    `last_ip_location` VARCHAR(128) NOT NULL DEFAULT '',
    `last_user_agent` VARCHAR(255) NOT NULL DEFAULT '',
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    `revoked_at` DATETIME NULL,
    KEY `idx_webdav_credentials_user` (`user_id`),
    KEY `idx_webdav_credentials_revoked` (`revoked_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;