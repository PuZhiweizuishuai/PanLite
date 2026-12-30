-- 000006_privacy_storage：隐私空间与多存储（docs/03 §3.4 / §3.8）

CREATE TABLE IF NOT EXISTS `privacy_folders` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `file_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `password_verifier` VARCHAR(255) NOT NULL,
    `kdf_params` JSON NOT NULL,
    `auto_lock_minutes` INT NOT NULL DEFAULT 15,
    `failed_attempts` INT NOT NULL DEFAULT 0,
    `locked_until` DATETIME NULL,
    `token_version` INT NOT NULL DEFAULT 1,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    UNIQUE KEY `idx_privacy_folders_file_id` (`file_id`),
    KEY `idx_privacy_folders_user_id` (`user_id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

ALTER TABLE `storage_policies` ADD COLUMN `owner_id` BIGINT NOT NULL DEFAULT 0;
CREATE INDEX `idx_storage_policies_owner_id` ON `storage_policies` (`owner_id`);