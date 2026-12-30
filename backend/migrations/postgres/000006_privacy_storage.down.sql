DROP INDEX IF EXISTS idx_storage_policies_owner_id;
ALTER TABLE "storage_policies" DROP COLUMN "owner_id";
DROP TABLE IF EXISTS "privacy_folders";