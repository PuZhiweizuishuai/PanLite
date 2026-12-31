-- 000016_chat_history_index：聊天记录按日期筛选 / 上下文查询索引
ALTER TABLE `messages`
    ADD KEY `idx_messages_conv_created` (`conversation_id`, `created_at`),
    ADD KEY `idx_messages_created_at` (`created_at`);
