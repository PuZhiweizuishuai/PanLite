-- 000016_chat_history_index（回滚）：移除聊天记录日期筛选索引
ALTER TABLE `messages`
    DROP INDEX `idx_messages_created_at`,
    DROP INDEX `idx_messages_conv_created`;
