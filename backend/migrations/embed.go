// Package migrations 内嵌各数据库方言的版本化 SQL 迁移脚本（docs/03 §6）。
// 目录约定：migrations/{sqlite,mysql,postgres}/NNNNNN_name.{up,down}.sql
package migrations

import "embed"

// FS 内嵌全部迁移脚本，由 golang-migrate 的 iofs source 按驱动读取对应子目录。
//
//go:embed sqlite/*.sql mysql/*.sql postgres/*.sql
var FS embed.FS
