DROP INDEX `idx_storage_policies_owner_id` ON `storage_policies`;
ALTER TABLE `storage_policies` DROP COLUMN `owner_id`;
DROP TABLE IF EXISTS `privacy_folders`;