-- 000008_thumbnail_status：缩略图 / 视频封面生成状态（空 / pending / ready / failed）
ALTER TABLE "files" ADD COLUMN IF NOT EXISTS "thumbnail_status" VARCHAR(16) NOT NULL DEFAULT '';