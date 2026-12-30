-- 000003_files：存储与文件核心（docs/03 §3.6 files、§3.11 upload_sessions/upload_parts、§3.12 tasks）

CREATE TABLE IF NOT EXISTS `files` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NOT NULL,
    `policy_id` BIGINT NOT NULL DEFAULT 0,
    `parent_id` BIGINT NOT NULL DEFAULT 0,
    `name` VARCHAR(255) NOT NULL,
    `kind` VARCHAR(8) NOT NULL DEFAULT 'file',
    `size` BIGINT NOT NULL DEFAULT 0,
    `sha256` CHAR(64) NULL,
    `object_key` VARCHAR(512) NOT NULL DEFAULT '',
    `mime_type` VARCHAR(128) NOT NULL DEFAULT '',
    `extension` VARCHAR(32) NOT NULL DEFAULT '',
    `remark` TEXT NULL,
    `cover_file_id` BIGINT NULL,
    `is_starred` TINYINT(1) NOT NULL DEFAULT 0,
    `is_system` TINYINT(1) NOT NULL DEFAULT 0,
    `deleted_at` DATETIME NULL,
    `trashed_parent_id` BIGINT NULL,
    `last_accessed_at` DATETIME NULL,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    KEY `idx_files_user_parent_deleted` (`user_id`, `parent_id`, `deleted_at`),
    KEY `idx_files_user_starred` (`user_id`, `is_starred`),
    KEY `idx_files_policy_sha256` (`policy_id`, `sha256`),
    KEY `idx_files_user_last_accessed` (`user_id`, `last_accessed_at`),
    KEY `idx_files_deleted_at` (`deleted_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `upload_sessions` (
    `id` VARCHAR(36) NOT NULL PRIMARY KEY,
    `user_id` BIGINT NOT NULL,
    `policy_id` BIGINT NOT NULL,
    `parent_id` BIGINT NOT NULL DEFAULT 0,
    `file_name` VARCHAR(255) NOT NULL,
    `file_size` BIGINT NOT NULL DEFAULT 0,
    `sha256` CHAR(64) NULL,
    `chunk_size` BIGINT NOT NULL,
    `total_chunks` INT NOT NULL DEFAULT 0,
    `status` VARCHAR(16) NOT NULL DEFAULT 'init',
    `object_key` VARCHAR(512) NOT NULL DEFAULT '',
    `file_id` BIGINT NULL,
    `expires_at` DATETIME NOT NULL,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    KEY `idx_upload_sessions_user_id` (`user_id`),
    KEY `idx_upload_sessions_expires_at` (`expires_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `upload_parts` (
    `session_id` VARCHAR(36) NOT NULL,
    `part_index` INT NOT NULL,
    `size` BIGINT NOT NULL DEFAULT 0,
    `etag` VARCHAR(64) NOT NULL DEFAULT '',
    `uploaded_at` DATETIME NOT NULL,
    PRIMARY KEY (`session_id`, `part_index`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `tasks` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `type` VARCHAR(32) NOT NULL,
    `payload` JSON NULL,
    `result` JSON NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
    `priority` INT NOT NULL DEFAULT 0,
    `attempts` INT NOT NULL DEFAULT 0,
    `max_attempts` INT NOT NULL DEFAULT 3,
    `locked_by` VARCHAR(64) NOT NULL DEFAULT '',
    `locked_at` DATETIME NULL,
    `run_after` DATETIME NOT NULL,
    `error` TEXT NULL,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    KEY `idx_tasks_type` (`type`),
    KEY `idx_tasks_status` (`status`),
    KEY `idx_tasks_run_after` (`run_after`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;