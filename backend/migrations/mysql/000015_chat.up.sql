-- 000015_chat：即时聊天 M8（conversations / conversation_members / messages）

CREATE TABLE IF NOT EXISTS `conversations` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `type` VARCHAR(16) NOT NULL,
    `name` VARCHAR(128) NOT NULL DEFAULT '',
    `owner_id` BIGINT NOT NULL,
    `pair_key` VARCHAR(64) NULL,
    `last_message_id` BIGINT NOT NULL DEFAULT 0,
    `last_message_at` DATETIME NULL,
    `created_at` DATETIME NOT NULL,
    `updated_at` DATETIME NOT NULL,
    UNIQUE KEY `idx_conversations_pair_key` (`pair_key`),
    KEY `idx_conversations_last_message_at` (`last_message_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `conversation_members` (
    `conversation_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `role` VARCHAR(16) NOT NULL DEFAULT 'member',
    `last_read_message_id` BIGINT NOT NULL DEFAULT 0,
    `muted` BOOLEAN NOT NULL DEFAULT FALSE,
    `joined_at` DATETIME NOT NULL,
    `left_at` DATETIME NULL,
    PRIMARY KEY (`conversation_id`, `user_id`),
    KEY `idx_conversation_members_user` (`user_id`, `left_at`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;

CREATE TABLE IF NOT EXISTS `messages` (
    `id` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    `conversation_id` BIGINT NOT NULL,
    `sender_id` BIGINT NOT NULL,
    `type` VARCHAR(16) NOT NULL,
    `content` LONGTEXT NULL,
    `file_id` BIGINT NULL,
    `reply_to_id` BIGINT NULL,
    `call_id` BIGINT NULL,
    `client_msg_id` VARCHAR(64) NULL,
    `created_at` DATETIME NOT NULL,
    `edited_at` DATETIME NULL,
    `deleted_at` DATETIME NULL,
    KEY `idx_messages_conv` (`conversation_id`, `id`),
    UNIQUE KEY `idx_messages_client_msg` (`conversation_id`, `sender_id`, `client_msg_id`),
    KEY `idx_messages_file` (`file_id`)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;
