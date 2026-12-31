-- 000019_offline_download：离线下载（复用传输列表，扩展任务来源、外部任务 ID 与下载进度）

ALTER TABLE "transfer_tasks"
    ADD COLUMN "source_type" VARCHAR(16) NOT NULL DEFAULT '',
    ADD COLUMN "source" VARCHAR(2048) NOT NULL DEFAULT '',
    ADD COLUMN "torrent_data" TEXT NULL,
    ADD COLUMN "external_id" VARCHAR(128) NOT NULL DEFAULT '',
    ADD COLUMN "downloader" VARCHAR(16) NOT NULL DEFAULT '',
    ADD COLUMN "progress" DOUBLE PRECISION NOT NULL DEFAULT 0;
