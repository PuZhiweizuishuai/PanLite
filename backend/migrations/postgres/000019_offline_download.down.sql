-- 回滚 000019：移除离线下载扩展列
ALTER TABLE "transfer_tasks"
    DROP COLUMN "progress",
    DROP COLUMN "downloader",
    DROP COLUMN "external_id",
    DROP COLUMN "torrent_data",
    DROP COLUMN "source",
    DROP COLUMN "source_type";
