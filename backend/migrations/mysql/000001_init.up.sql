-- 000001_init：系统设置表（docs/03 §3.14 settings）
CREATE TABLE IF NOT EXISTS `settings` (
    `key` VARCHAR(64) NOT NULL PRIMARY KEY,
    `value` JSON NOT NULL,
    `group` VARCHAR(32) NOT NULL DEFAULT '',
    `updated_at` DATETIME NOT NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;