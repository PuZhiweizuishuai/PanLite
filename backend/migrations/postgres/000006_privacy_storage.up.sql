-- 000006_privacy_storage：隐私空间与多存储（docs/03 §3.4 / §3.8）

CREATE TABLE IF NOT EXISTS "privacy_folders" (
    "id" BIGSERIAL PRIMARY KEY,
    "file_id" BIGINT NOT NULL,
    "user_id" BIGINT NOT NULL,
    "password_verifier" VARCHAR(255) NOT NULL,
    "kdf_params" JSONB NOT NULL,
    "auto_lock_minutes" INT NOT NULL DEFAULT 15,
    "failed_attempts" INT NOT NULL DEFAULT 0,
    "locked_until" TIMESTAMPTZ NULL,
    "token_version" INT NOT NULL DEFAULT 1,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_privacy_folders_file_id ON "privacy_folders" ("file_id");
CREATE INDEX IF NOT EXISTS idx_privacy_folders_user_id ON "privacy_folders" ("user_id");

ALTER TABLE "storage_policies" ADD COLUMN "owner_id" BIGINT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_storage_policies_owner_id ON "storage_policies" ("owner_id");