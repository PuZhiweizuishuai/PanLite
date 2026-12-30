-- 000007_thumbnails：图片缩略图对象键（缩略图与图片对象保存在同一目录）
ALTER TABLE `files` ADD COLUMN `thumbnail_key` VARCHAR(512) NOT NULL DEFAULT '' AFTER `object_key`;