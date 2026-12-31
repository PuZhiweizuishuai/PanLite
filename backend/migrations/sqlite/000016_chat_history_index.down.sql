-- 000016_chat_history_index（回滚）：移除聊天记录日期筛选索引
DROP INDEX IF EXISTS idx_messages_created_at;
DROP INDEX IF EXISTS idx_messages_conv_created;
