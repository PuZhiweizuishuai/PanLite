-- 000012_ip_location：记录 IP 时同时保存 IP 地理位置（ip2region 离线库解析结果）
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "last_login_ip_location" VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE "refresh_tokens" ADD COLUMN IF NOT EXISTS "ip_location" VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE "login_logs" ADD COLUMN IF NOT EXISTS "ip_location" VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE "audit_logs" ADD COLUMN IF NOT EXISTS "ip_location" VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE "share_access_logs" ADD COLUMN IF NOT EXISTS "ip_location" VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE "invite_codes" ADD COLUMN IF NOT EXISTS "used_ip_location" VARCHAR(128) NOT NULL DEFAULT '';