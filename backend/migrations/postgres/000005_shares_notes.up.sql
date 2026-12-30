-- 000005_shares_notes：分享与便签（docs/03 §3.9 / §3.10 / §3.7 note_tags）

CREATE TABLE IF NOT EXISTS "shares" (
    "id" BIGSERIAL PRIMARY KEY,
    "token" VARCHAR(32) NOT NULL,
    "user_id" BIGINT NOT NULL,
    "file_id" BIGINT NOT NULL,
    "kind" VARCHAR(16) NOT NULL DEFAULT 'public',
    "password_hash" VARCHAR(255) NULL,
    "expires_at" TIMESTAMPTZ NULL,
    "max_downloads" INT NOT NULL DEFAULT 0,
    "download_count" INT NOT NULL DEFAULT 0,
    "view_count" INT NOT NULL DEFAULT 0,
    "allow_preview" BOOLEAN NOT NULL DEFAULT TRUE,
    "allow_download" BOOLEAN NOT NULL DEFAULT TRUE,
    "status" VARCHAR(16) NOT NULL DEFAULT 'active',
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_shares_token ON "shares" ("token");
CREATE INDEX IF NOT EXISTS idx_shares_user_id ON "shares" ("user_id");
CREATE INDEX IF NOT EXISTS idx_shares_file_id ON "shares" ("file_id");

CREATE TABLE IF NOT EXISTS "share_targets" (
    "id" BIGSERIAL PRIMARY KEY,
    "share_id" BIGINT NOT NULL,
    "target_type" VARCHAR(16) NOT NULL,
    "target_id" BIGINT NOT NULL,
    "permission" VARCHAR(16) NOT NULL DEFAULT 'view',
    "created_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_share_targets_share_id ON "share_targets" ("share_id");
CREATE INDEX IF NOT EXISTS idx_share_targets_target ON "share_targets" ("target_type", "target_id");

CREATE TABLE IF NOT EXISTS "share_access_logs" (
    "id" BIGSERIAL PRIMARY KEY,
    "share_id" BIGINT NOT NULL,
    "ip" VARCHAR(64) NOT NULL DEFAULT '',
    "ua" VARCHAR(255) NOT NULL DEFAULT '',
    "action" VARCHAR(16) NOT NULL,
    "created_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_share_access_logs_share_id ON "share_access_logs" ("share_id");
CREATE INDEX IF NOT EXISTS idx_share_access_logs_created_at ON "share_access_logs" ("created_at");

CREATE TABLE IF NOT EXISTS "notes" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "title" VARCHAR(255) NOT NULL DEFAULT '',
    "content" TEXT NOT NULL,
    "content_plain" TEXT NOT NULL DEFAULT '',
    "pinned" BOOLEAN NOT NULL DEFAULT FALSE,
    "color" VARCHAR(16) NOT NULL DEFAULT '',
    "deleted_at" TIMESTAMPTZ NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_notes_user_id ON "notes" ("user_id");
CREATE INDEX IF NOT EXISTS idx_notes_user_deleted ON "notes" ("user_id", "deleted_at");
CREATE INDEX IF NOT EXISTS idx_notes_updated_at ON "notes" ("updated_at");

CREATE TABLE IF NOT EXISTS "note_tags" (
    "note_id" BIGINT NOT NULL,
    "tag_id" BIGINT NOT NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    PRIMARY KEY ("note_id", "tag_id")
);
CREATE INDEX IF NOT EXISTS idx_note_tags_tag_id ON "note_tags" ("tag_id");
CREATE INDEX IF NOT EXISTS idx_note_tags_note_id ON "note_tags" ("note_id");