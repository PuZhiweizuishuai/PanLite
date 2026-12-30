-- 000009_storage_allocation：系统级存储池分配（优先级 + 用户默认回退系统分配 + 全局池配额合并为系统配额 policy_id=0）
ALTER TABLE "storage_policies" ADD COLUMN IF NOT EXISTS "priority" INT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS "idx_storage_policies_priority" ON "storage_policies" ("priority");

UPDATE "users" SET "default_policy_id" = 0
WHERE "default_policy_id" IN (SELECT "id" FROM "storage_policies" WHERE "owner_id" = 0);

INSERT INTO "user_quotas" ("user_id", "policy_id", "quota_bytes", "used_bytes", "created_at", "updated_at")
SELECT DISTINCT ON ("user_id") "user_id", 0, "quota_bytes", "used_bytes", "created_at", "updated_at"
FROM "user_quotas"
WHERE "policy_id" IN (SELECT "id" FROM "storage_policies" WHERE "owner_id" = 0)
ORDER BY "user_id", "id" ASC
ON CONFLICT ("user_id", "policy_id") DO NOTHING;
DELETE FROM "user_quotas" WHERE "policy_id" IN (SELECT "id" FROM "storage_policies" WHERE "owner_id" = 0);