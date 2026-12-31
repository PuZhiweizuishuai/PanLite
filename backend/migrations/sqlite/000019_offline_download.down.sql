-- 回滚 000019：移除离线下载扩展列
ALTER TABLE transfer_tasks DROP COLUMN progress;
ALTER TABLE transfer_tasks DROP COLUMN downloader;
ALTER TABLE transfer_tasks DROP COLUMN external_id;
ALTER TABLE transfer_tasks DROP COLUMN torrent_data;
ALTER TABLE transfer_tasks DROP COLUMN source;
ALTER TABLE transfer_tasks DROP COLUMN source_type;
