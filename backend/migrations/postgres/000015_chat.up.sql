-- 000015_chat：即时聊天 M8（conversations / conversation_members / messages）

CREATE TABLE IF NOT EXISTS "conversations" (
    "id" BIGSERIAL PRIMARY KEY,
    "type" VARCHAR(16) NOT NULL,
    "name" VARCHAR(128) NOT NULL DEFAULT '',
    "owner_id" BIGINT NOT NULL,
    "pair_key" VARCHAR(64) NULL,
    "last_message_id" BIGINT NOT NULL DEFAULT 0,
    "last_message_at" TIMESTAMPTZ NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversations_pair_key ON "conversations" ("pair_key");
CREATE INDEX IF NOT EXISTS idx_conversations_last_message_at ON "conversations" ("last_message_at");

CREATE TABLE IF NOT EXISTS "conversation_members" (
    "conversation_id" BIGINT NOT NULL,
    "user_id" BIGINT NOT NULL,
    "role" VARCHAR(16) NOT NULL DEFAULT 'member',
    "last_read_message_id" BIGINT NOT NULL DEFAULT 0,
    "muted" BOOLEAN NOT NULL DEFAULT FALSE,
    "joined_at" TIMESTAMPTZ NOT NULL,
    "left_at" TIMESTAMPTZ NULL,
    PRIMARY KEY ("conversation_id", "user_id")
);
CREATE INDEX IF NOT EXISTS idx_conversation_members_user ON "conversation_members" ("user_id", "left_at");

CREATE TABLE IF NOT EXISTS "messages" (
    "id" BIGSERIAL PRIMARY KEY,
    "conversation_id" BIGINT NOT NULL,
    "sender_id" BIGINT NOT NULL,
    "type" VARCHAR(16) NOT NULL,
    "content" TEXT NULL,
    "file_id" BIGINT NULL,
    "reply_to_id" BIGINT NULL,
    "call_id" BIGINT NULL,
    "client_msg_id" VARCHAR(64) NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    "edited_at" TIMESTAMPTZ NULL,
    "deleted_at" TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_conv ON "messages" ("conversation_id", "id");
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_client_msg ON "messages" ("conversation_id", "sender_id", "client_msg_id");
CREATE INDEX IF NOT EXISTS idx_messages_file ON "messages" ("file_id");
