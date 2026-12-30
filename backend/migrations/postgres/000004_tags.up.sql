-- 000004_tags：组织与预览（docs/03 §3.7 tags / file_tags）

CREATE TABLE IF NOT EXISTS "tags" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "name" VARCHAR(64) NOT NULL,
    "color" VARCHAR(16) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tags_user_name ON "tags" ("user_id", "name");
CREATE INDEX IF NOT EXISTS idx_tags_user_id ON "tags" ("user_id");

CREATE TABLE IF NOT EXISTS "file_tags" (
    "file_id" BIGINT NOT NULL,
    "tag_id" BIGINT NOT NULL,
    "created_at" TIMESTAMPTZ NOT NULL,
    PRIMARY KEY ("file_id", "tag_id")
);
CREATE INDEX IF NOT EXISTS idx_file_tags_tag_id ON "file_tags" ("tag_id");
CREATE INDEX IF NOT EXISTS idx_file_tags_file_id ON "file_tags" ("file_id");
