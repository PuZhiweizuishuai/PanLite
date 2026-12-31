-- 000018_transfer_tasks：跨服务器传输任务（挂载空间导入 / 导出后台化 + 传输列表）

CREATE TABLE IF NOT EXISTS "transfer_tasks" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "type" VARCHAR(16) NOT NULL,
    "policy_id" BIGINT NOT NULL,
    "policy_name" VARCHAR(64) NOT NULL DEFAULT '',
    "name" VARCHAR(255) NOT NULL DEFAULT '',
    "remote_path" VARCHAR(1024) NOT NULL DEFAULT '',
    "parent_id" BIGINT NOT NULL DEFAULT 0,
    "file_id" BIGINT NOT NULL DEFAULT 0,
    "is_dir" BOOLEAN NOT NULL DEFAULT FALSE,
    "conflict" VARCHAR(16) NOT NULL DEFAULT 'rename',
    "size" BIGINT NOT NULL DEFAULT 0,
    "transferred_bytes" BIGINT NOT NULL DEFAULT 0,
    "current_file" VARCHAR(512) NOT NULL DEFAULT '',
    "imported_count" INTEGER NOT NULL DEFAULT 0,
    "skipped_count" INTEGER NOT NULL DEFAULT 0,
    "failed_count" INTEGER NOT NULL DEFAULT 0,
    "status" VARCHAR(16) NOT NULL DEFAULT 'pending',
    "error" TEXT NOT NULL DEFAULT '',
    "result" TEXT NULL,
    "meta_ip" VARCHAR(64) NOT NULL DEFAULT '',
    "meta_ua" VARCHAR(255) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL,
    "started_at" TIMESTAMPTZ NULL,
    "finished_at" TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_transfer_tasks_user ON "transfer_tasks" ("user_id", "id");
CREATE INDEX IF NOT EXISTS idx_transfer_tasks_status ON "transfer_tasks" ("status", "id");