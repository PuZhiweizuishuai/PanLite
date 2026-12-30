-- 000001_init：系统设置表（docs/03 §3.14 settings）
CREATE TABLE IF NOT EXISTS "settings" (
    "key" VARCHAR(64) NOT NULL PRIMARY KEY,
    "value" JSONB NOT NULL,
    "group" VARCHAR(32) NOT NULL DEFAULT '',
    "updated_at" TIMESTAMPTZ NOT NULL
);