-- 000011_email_2fa：用户邮箱二次验证开关（登录时可通过绑定邮箱接收验证码完成二次验证）
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "email_2fa_enabled" BOOLEAN NOT NULL DEFAULT FALSE;