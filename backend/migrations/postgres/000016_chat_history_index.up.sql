-- 000016_chat_history_index：聊天记录按日期筛选 / 上下文查询索引
CREATE INDEX IF NOT EXISTS idx_messages_conv_created ON "messages" ("conversation_id", "created_at");
CREATE INDEX IF NOT EXISTS idx_messages_created_at ON "messages" ("created_at");
