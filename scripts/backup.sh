#!/usr/bin/env bash
# PanLite 备份脚本（docs/08 §7 备份方案，M6）
# 内容：SQLite 数据库快照（VACUUM INTO，在线安全）+ 本地存储根目录 + 上传临时目录可选
# 用法：./backup.sh [备份输出目录]（默认 ./backups）
# 建议配合 cron 每日凌晨执行：0 3 * * * /opt/panlite/scripts/backup.sh /var/backups/panlite
set -euo pipefail

BACKUP_DIR="${1:-./backups}"
DATA_DIR="${PANLITE_DATA_DIR:-./data}"
DB_PATH="${PANLITE_DB_PATH:-$DATA_DIR/panlite.db}"
STORAGE_ROOT="${PANLITE_STORAGE_ROOT:-$DATA_DIR/storage}"
RETENTION_DAYS="${PANLITE_BACKUP_RETENTION:-14}"

STAMP="$(date +%Y%m%d-%H%M%S)"
TARGET="$BACKUP_DIR/$STAMP"
mkdir -p "$TARGET"

echo "[backup] 输出目录: $TARGET"

# 1. 数据库快照（在线执行，不锁库）
if [ -f "$DB_PATH" ]; then
  sqlite3 "$DB_PATH" "VACUUM INTO '$TARGET/panlite.db'"
  echo "[backup] 数据库快照完成: $TARGET/panlite.db"
else
  echo "[backup] 警告: 未找到数据库 $DB_PATH，跳过"
fi

# 2. 本地存储对象（S3 / OpenList 由服务端自行备份，此处仅本地驱动目录）
if [ -d "$STORAGE_ROOT" ]; then
  tar -czf "$TARGET/storage.tar.gz" -C "$(dirname "$STORAGE_ROOT")" "$(basename "$STORAGE_ROOT")"
  echo "[backup] 本地存储归档完成: $TARGET/storage.tar.gz"
else
  echo "[backup] 提示: 未找到本地存储目录 $STORAGE_ROOT，跳过"
fi

# 3. 清理过期备份
find "$BACKUP_DIR" -maxdepth 1 -type d -name '2*' -mtime "+$RETENTION_DAYS" -exec rm -rf {} \;
echo "[backup] 已清理 ${RETENTION_DAYS} 天前的旧备份；完成时间: $(date '+%F %T')"
