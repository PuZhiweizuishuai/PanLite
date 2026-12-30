-- 000004_tags：组织与预览（docs/03 §3.7 tags / file_tags）

CREATE TABLE IF NOT EXISTS `tags` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `user_id` BIGINT NOT NULL,
    `name` VARCHAR(64) NOT NULL,
    `color` VARCHAR(16) NOT NULL DEFAULT '',
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    UNIQUE KEY `idx_tags_user_name` (`user_id`, `name`),
    KEY `idx_tags_user_id` (`user_id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `file_tags` (
    `file_id` BIGINT NOT NULL,
    `tag_id` BIGINT NOT NULL,
    `created_at` DATETIME NOT NULL,
    PRIMARY KEY (`file_id`, `tag_id`),
    KEY `idx_file_tags_tag_id` (`tag_id`),
    KEY `idx_file_tags_file_id` (`file_id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;
