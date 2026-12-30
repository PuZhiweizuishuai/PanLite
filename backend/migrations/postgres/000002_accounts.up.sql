-- 000002_accounts：账户与权限（docs/03 §3.1~3.5、§3.9 refresh_tokens、§3.13~3.14）

CREATE TABLE IF NOT EXISTS "users" (
    "id" BIGSERIAL PRIMARY KEY,
    "username" VARCHAR(64) NOT NULL,
    "email" VARCHAR(255) NULL,
    "password_hash" VARCHAR(255) NOT NULL,
    "nickname" VARCHAR(64) NOT NULL DEFAULT '',
    "avatar" VARCHAR(512) NOT NULL DEFAULT '',
    "bio" VARCHAR(500) NOT NULL DEFAULT '',
    "status" VARCHAR(16) NOT NULL DEFAULT 'active',
    "default_policy_id" BIGINT NOT NULL DEFAULT 0,
    "language" VARCHAR(16) NOT NULL DEFAULT 'zh-CN',
    "theme" VARCHAR(16) NOT NULL DEFAULT 'system',
    "default_view" VARCHAR(16) NOT NULL DEFAULT 'list',
    "email_verified_at" TIMESTAMPTZ NULL,
    "must_change_password" BOOLEAN NOT NULL DEFAULT FALSE,
    "totp_secret" VARCHAR(255) NULL,
    "totp_enabled" BOOLEAN NOT NULL DEFAULT FALSE,
    "last_login_at" TIMESTAMPTZ NULL,
    "last_login_ip" VARCHAR(64) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL,
    "deleted_at" TIMESTAMPTZ NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username ON "users" ("username");
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email ON "users" ("email");
CREATE INDEX IF NOT EXISTS idx_users_deleted_at ON "users" ("deleted_at");

CREATE TABLE IF NOT EXISTS "roles" (
    "id" BIGSERIAL PRIMARY KEY,
    "name" VARCHAR(32) NOT NULL,
    "display_name" VARCHAR(64) NOT NULL,
    "description" VARCHAR(255) NOT NULL DEFAULT '',
    "is_builtin" BOOLEAN NOT NULL DEFAULT FALSE,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_roles_name ON "roles" ("name");

CREATE TABLE IF NOT EXISTS "user_roles" (
    "user_id" BIGINT NOT NULL,
    "role_id" BIGINT NOT NULL,
    PRIMARY KEY ("user_id", "role_id")
);
CREATE INDEX IF NOT EXISTS idx_user_roles_role_id ON "user_roles" ("role_id");

CREATE TABLE IF NOT EXISTS "casbin_rule" (
    "id" BIGSERIAL PRIMARY KEY,
    "ptype" VARCHAR(100),
    "v0" VARCHAR(100),
    "v1" VARCHAR(100),
    "v2" VARCHAR(100),
    "v3" VARCHAR(100),
    "v4" VARCHAR(100),
    "v5" VARCHAR(100)
);

CREATE TABLE IF NOT EXISTS "storage_policies" (
    "id" BIGSERIAL PRIMARY KEY,
    "name" VARCHAR(64) NOT NULL,
    "driver" VARCHAR(16) NOT NULL,
    "config" JSONB NOT NULL,
    "root_path" VARCHAR(512) NOT NULL DEFAULT '',
    "transfer_mode" VARCHAR(16) NOT NULL DEFAULT 'proxy',
    "max_file_size" BIGINT NOT NULL DEFAULT 0,
    "chunk_size" BIGINT NOT NULL DEFAULT 0,
    "status" VARCHAR(16) NOT NULL DEFAULT 'active',
    "is_default" BOOLEAN NOT NULL DEFAULT FALSE,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS "user_quotas" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "policy_id" BIGINT NOT NULL,
    "quota_bytes" BIGINT NOT NULL DEFAULT 0,
    "used_bytes" BIGINT NOT NULL DEFAULT 0,
    "created_at" TIMESTAMPTZ NOT NULL,
    "updated_at" TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_quotas_user_policy ON "user_quotas" ("user_id", "policy_id");
CREATE INDEX IF NOT EXISTS idx_user_quotas_policy_id ON "user_quotas" ("policy_id");

CREATE TABLE IF NOT EXISTS "refresh_tokens" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL,
    "token_hash" CHAR(64) NOT NULL,
    "family_id" VARCHAR(36) NOT NULL,
    "expires_at" TIMESTAMPTZ NOT NULL,
    "revoked_at" TIMESTAMPTZ NULL,
    "user_agent" VARCHAR(255) NOT NULL DEFAULT '',
    "ip" VARCHAR(64) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL,
    "last_used_at" TIMESTAMPTZ NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_refresh_tokens_token_hash ON "refresh_tokens" ("token_hash");
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_user_id ON "refresh_tokens" ("user_id");
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_family_id ON "refresh_tokens" ("family_id");
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_expires_at ON "refresh_tokens" ("expires_at");

CREATE TABLE IF NOT EXISTS "login_logs" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NULL,
    "username" VARCHAR(64) NOT NULL DEFAULT '',
    "ip" VARCHAR(64) NOT NULL DEFAULT '',
    "ua" VARCHAR(255) NOT NULL DEFAULT '',
    "success" BOOLEAN NOT NULL DEFAULT FALSE,
    "reason" VARCHAR(128) NOT NULL DEFAULT '',
    "created_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_login_logs_user_id ON "login_logs" ("user_id");
CREATE INDEX IF NOT EXISTS idx_login_logs_created_at ON "login_logs" ("created_at");

CREATE TABLE IF NOT EXISTS "audit_logs" (
    "id" BIGSERIAL PRIMARY KEY,
    "user_id" BIGINT NOT NULL DEFAULT 0,
    "action" VARCHAR(64) NOT NULL,
    "resource_type" VARCHAR(32) NOT NULL DEFAULT '',
    "resource_id" BIGINT NOT NULL DEFAULT 0,
    "ip" VARCHAR(64) NOT NULL DEFAULT '',
    "ua" VARCHAR(255) NOT NULL DEFAULT '',
    "detail" JSONB NULL,
    "created_at" TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_user_id ON "audit_logs" ("user_id");
CREATE INDEX IF NOT EXISTS idx_audit_logs_action ON "audit_logs" ("action");
CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON "audit_logs" ("created_at");