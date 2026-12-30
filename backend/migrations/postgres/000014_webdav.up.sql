-- 000014_webdav：用户 WebDAV 开关与设备凭据（每台设备独立应用密码，可单独吊销）
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "webdav_enabled" BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS "webdav_credentials" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "name" VARCHAR(64) NOT NULL,
    "password_hash" VARCHAR(255) NOT NULL,
    "last_used_at" TIMESTAMPTZ NULL,
    "last_ip" VARCHAR(64) NOT NULL DEFAULT '',
    "last_ip_location" VARCHAR(128) NOT NULL DEFAULT '',
    "last_user_agent" VARCHAR(255) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL,
    "revoked_at" TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_webdav_credentials_user ON "webdav_credentials" ("user_id");
CREATE INDEX IF NOT EXISTS idx_webdav_credentials_revoked ON "webdav_credentials" ("revoked_at");