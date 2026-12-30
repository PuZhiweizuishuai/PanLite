-- 000010_invite_codes：邀请码独立表（UUID 生成、一码一用，记录使用人与使用时间）
CREATE TABLE IF NOT EXISTS "invite_codes" (
    "id" BIGSERIAL PRIMARY KEY,
    "code" VARCHAR(64) NOT NULL,
    "status" VARCHAR(16) NOT NULL DEFAULT 'unused',
    "created_by" BIGINT NOT NULL DEFAULT 0,
    "used_by" BIGINT NULL,
    "used_at" TIMESTAMPTZ NULL,
    "used_ip" VARCHAR(64) NOT NULL DEFAULT '',
    "note" VARCHAR(255) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_invite_codes_code ON "invite_codes" ("code");
CREATE INDEX IF NOT EXISTS idx_invite_codes_status ON "invite_codes" ("status");
CREATE INDEX IF NOT EXISTS idx_invite_codes_used_by ON "invite_codes" ("used_by");