-- 000019_offline_download：离线下载（复用传输列表，扩展任务来源、外部任务 ID 与下载进度）

ALTER TABLE transfer_tasks ADD COLUMN source_type VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE transfer_tasks ADD COLUMN source VARCHAR(2048) NOT NULL DEFAULT '';
ALTER TABLE transfer_tasks ADD COLUMN torrent_data LONGTEXT NULL;
ALTER TABLE transfer_tasks ADD COLUMN external_id VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE transfer_tasks ADD COLUMN downloader VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE transfer_tasks ADD COLUMN progress DOUBLE NOT NULL DEFAULT 0;
