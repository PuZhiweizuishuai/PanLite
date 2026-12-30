DROP INDEX IF EXISTS idx_storage_policies_owner_id;
ALTER TABLE storage_policies DROP COLUMN owner_id;
DROP INDEX IF EXISTS idx_privacy_folders_user_id;
DROP INDEX IF EXISTS idx_privacy_folders_file_id;
DROP TABLE IF EXISTS privacy_folders;