-- 000008_thumbnail_status：缩略图 / 视频封面生成状态（空 / pending / ready / failed）
ALTER TABLE `files` ADD COLUMN `thumbnail_status` VARCHAR(16) NOT NULL DEFAULT '' AFTER `thumbnail_key`;