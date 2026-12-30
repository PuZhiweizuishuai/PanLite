-- 000012_ip_location（回滚）：移除 IP 地理位置字段
ALTER TABLE "invite_codes" DROP COLUMN IF EXISTS "used_ip_location";
ALTER TABLE "share_access_logs" DROP COLUMN IF EXISTS "ip_location";
ALTER TABLE "audit_logs" DROP COLUMN IF EXISTS "ip_location";
ALTER TABLE "login_logs" DROP COLUMN IF EXISTS "ip_location";
ALTER TABLE "refresh_tokens" DROP COLUMN IF EXISTS "ip_location";
ALTER TABLE "users" DROP COLUMN IF EXISTS "last_login_ip_location";