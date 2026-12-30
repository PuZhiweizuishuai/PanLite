package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/golang-migrate/migrate/v4/database"
)

// sqliteMigrateDriver 是 golang-migrate database.Driver 的 SQLite 适配器。
//
// 之所以不直接使用 migrate/v4/database/sqlite：该驱动内部引入 modernc.org/sqlite，
// 而 GORM 的纯 Go SQLite 方言 github.com/glebarez/sqlite 基于 glebarez/go-sqlite，
// 两者都以 "sqlite" 名称注册 database/sql 驱动，同时引入会触发重复注册 panic。
// 本适配器复用 GORM 已打开的 *sql.DB，实现相同的 schema_migrations 语义。
type sqliteMigrateDriver struct {
	db *sql.DB
}

var _ database.Driver = (*sqliteMigrateDriver)(nil)

func newSQLiteMigrateDriver(db *sql.DB) database.Driver {
	return &sqliteMigrateDriver{db: db}
}

// Open 不支持按 URL 新建连接：SQLite 始终复用已有连接池（WithInstance 语义）。
func (d *sqliteMigrateDriver) Open(string) (database.Driver, error) {
	return nil, errors.New("sqlite 迁移驱动不支持 Open，请复用已有连接")
}

// Close 不关闭底层连接池，连接生命周期由 GORM / 应用管理。
func (d *sqliteMigrateDriver) Close() error { return nil }

// Lock SQLite 为单实例串行写入，无需额外数据库锁。
func (d *sqliteMigrateDriver) Lock() error { return nil }

// Unlock 与 Lock 对应，空实现。
func (d *sqliteMigrateDriver) Unlock() error { return nil }

// Run 执行一份迁移脚本。
func (d *sqliteMigrateDriver) Run(migration io.Reader) error {
	content, err := io.ReadAll(migration)
	if err != nil {
		return fmt.Errorf("读取迁移脚本: %w", err)
	}
	if _, err := d.db.Exec(string(content)); err != nil {
		return fmt.Errorf("执行迁移脚本: %w", err)
	}
	return nil
}

// SetVersion 创建并更新 schema_migrations 表中的当前版本与 dirty 标记。
func (d *sqliteMigrateDriver) SetVersion(version int, dirty bool) error {
	const createTable = `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER NOT NULL PRIMARY KEY,
		dirty BOOLEAN NOT NULL
	)`
	if _, err := d.db.Exec(createTable); err != nil {
		return fmt.Errorf("创建 schema_migrations 表: %w", err)
	}
	if _, err := d.db.Exec(`DELETE FROM schema_migrations`); err != nil {
		return fmt.Errorf("清理 schema_migrations 表: %w", err)
	}
	if version < 0 {
		return nil
	}
	if _, err := d.db.Exec(`INSERT INTO schema_migrations (version, dirty) VALUES (?, ?)`, version, dirty); err != nil {
		return fmt.Errorf("写入迁移版本: %w", err)
	}
	return nil
}

// Version 返回当前迁移版本；尚未建表或无记录时返回 version=-1（无已应用迁移）。
func (d *sqliteMigrateDriver) Version() (version int, dirty bool, err error) {
	var exists int
	if err := d.db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`,
	).Scan(&exists); err != nil {
		return -1, false, fmt.Errorf("检查 schema_migrations 表: %w", err)
	}
	if exists == 0 {
		return -1, false, nil
	}

	var dirtyFlag int
	err = d.db.QueryRow(`SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&version, &dirtyFlag)
	if errors.Is(err, sql.ErrNoRows) {
		return -1, false, nil
	}
	if err != nil {
		return -1, false, fmt.Errorf("读取迁移版本: %w", err)
	}
	return version, dirtyFlag != 0, nil
}

// Drop 删除版本表（仅用于测试 / 重置）。
func (d *sqliteMigrateDriver) Drop() error {
	if _, err := d.db.Exec(`DROP TABLE IF EXISTS schema_migrations`); err != nil {
		return fmt.Errorf("删除 schema_migrations 表: %w", err)
	}
	return nil
}
