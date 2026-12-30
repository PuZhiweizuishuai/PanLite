-- 000010_invite_codes：邀请码独立表（UUID 生成、一码一用，记录使用人与使用时间）
CREATE TABLE IF NOT EXISTS `invite_codes` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `code` VARCHAR(64) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'unused',
    `created_by` BIGINT NOT NULL DEFAULT 0,
    `used_by` BIGINT NULL,
    `used_at` DATETIME NULL,
    `used_ip` VARCHAR(64) NOT NULL DEFAULT '',
    `note` VARCHAR(255) NOT NULL DEFAULT '',
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    UNIQUE KEY `idx_invite_codes_code` (`code`),
    KEY `idx_invite_codes_status` (`status`),
    KEY `idx_invite_codes_used_by` (`used_by`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;