-- 000003_files：存储与文件核心（docs/03 §3.6 files、§3.11 upload_sessions/upload_parts、§3.12 tasks）

CREATE TABLE IF NOT EXISTS "files" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "policy_id" BIGINT NOT NULL DEFAULT 0,
    "parent_id" BIGINT NOT NULL DEFAULT 0,
    "name" VARCHAR(255) NOT NULL,
    "kind" VARCHAR(8) NOT NULL DEFAULT 'file',
    "size" BIGINT NOT NULL DEFAULT 0,
    "sha256" CHAR(64) NULL,
    "object_key" VARCHAR(512) NOT NULL DEFAULT '',
    "mime_type" VARCHAR(128) NOT NULL DEFAULT '',
    "extension" VARCHAR(32) NOT NULL DEFAULT '',
    "remark" TEXT NULL,
    "cover_file_id" BIGINT NULL,
    "is_starred" BOOLEAN NOT NULL DEFAULT FALSE,
    "is_system" BOOLEAN NOT NULL DEFAULT FALSE,
    "deleted_at" TIMESTAMPTZ NULL,
    "trashed_parent_id" BIGINT NULL,
    "last_accessed_at" TIMESTAMPTZ NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_files_user_parent_deleted ON "files" ("user_id", "parent_id", "deleted_at");
CREATE INDEX IF NOT EXISTS idx_files_user_starred ON "files" ("user_id", "is_starred");
CREATE INDEX IF NOT EXISTS idx_files_policy_sha256 ON "files" ("policy_id", "sha256");
CREATE INDEX IF NOT EXISTS idx_files_user_last_accessed ON "files" ("user_id", "last_accessed_at");
CREATE INDEX IF NOT EXISTS idx_files_deleted_at ON "files" ("deleted_at");

CREATE TABLE IF NOT EXISTS "upload_sessions" (
    "id" VARCHAR(36) NOT NULL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "policy_id" BIGINT NOT NULL,
    "parent_id" BIGINT NOT NULL DEFAULT 0,
    "file_name" VARCHAR(255) NOT NULL,
    "file_size" BIGINT NOT NULL DEFAULT 0,
    "sha256" CHAR(64) NULL,
    "chunk_size" BIGINT NOT NULL,
    "total_chunks" INT NOT NULL DEFAULT 0,
    "status" VARCHAR(16) NOT NULL DEFAULT 'init',
    "object_key" VARCHAR(512) NOT NULL DEFAULT '',
    "file_id" BIGINT NULL,
    "expires_at" TIMESTAMPTZ NOT NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_upload_sessions_user_id ON "upload_sessions" ("user_id");
CREATE INDEX IF NOT EXISTS idx_upload_sessions_expires_at ON "upload_sessions" ("expires_at");

CREATE TABLE IF NOT EXISTS "upload_parts" (
    "session_id" VARCHAR(36) NOT NULL,
    "part_index" INT NOT NULL,
    "size" BIGINT NOT NULL DEFAULT 0,
    "etag" VARCHAR(64) NOT NULL DEFAULT '',
    "uploaded_at" TIMESTAMPTZ NOT NULL,
    PRIMARY KEY ("session_id", "part_index")
);

CREATE TABLE IF NOT EXISTS "tasks" (
    "id" BIGSERIAL PRIMARY KEY,
    "type" VARCHAR(32) NOT NULL,
    "payload" JSONB NULL,
    "result" JSONB NULL,
    "status" VARCHAR(16) NOT NULL DEFAULT 'pending',
    "priority" INT NOT NULL DEFAULT 0,
    "attempts" INT NOT NULL DEFAULT 0,
    "max_attempts" INT NOT NULL DEFAULT 3,
    "locked_by" VARCHAR(64) NOT NULL DEFAULT '',
    "locked_at" TIMESTAMPTZ NULL,
    "run_after" TIMESTAMPTZ NOT NULL,
    "error" TEXT NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_type ON "tasks" ("type");
CREATE INDEX IF NOT EXISTS idx_tasks_status ON "tasks" ("status");
CREATE INDEX IF NOT EXISTS idx_tasks_run_after ON "tasks" ("run_after");