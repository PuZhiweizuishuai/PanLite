-- 000014_webdav（回滚）：移除 WebDAV 设备凭据与用户开关
DROP TABLE IF EXISTS "webdav_credentials";
ALTER TABLE "users" DROP COLUMN IF EXISTS "webdav_enabled";