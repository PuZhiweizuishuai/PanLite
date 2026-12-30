package repository

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"

	"panlite/internal/config"
	"panlite/migrations"
)

// Migrate 自动执行版本化迁移（golang-migrate，SQL 内嵌于 migrations.FS）。
// 已是最新版本时视为成功（忽略 migrate.ErrNoChange）。
func Migrate(db *gorm.DB, cfg config.DatabaseConfig) error {
	src, err := iofs.New(migrations.FS, cfg.Driver)
	if err != nil {
		return fmt.Errorf("初始化迁移源(%s): %w", cfg.Driver, err)
	}

	var (
		drv     database.Driver
		cleanup func() error
	)

	switch cfg.Driver {
	case "sqlite":
		// 复用 GORM 的连接池；glebarez/go-sqlite 与 golang-migrate 内置 sqlite 驱动
		// 都以 "sqlite" 注册 database/sql 驱动，同时引入会重复注册，因此使用自定义适配器。
		sqlDB, err := db.DB()
		if err != nil {
			return fmt.Errorf("获取底层连接池: %w", err)
		}
		drv = newSQLiteMigrateDriver(sqlDB)
		cleanup = func() error { return nil }
	case "mysql":
		sqlDB, err := sql.Open("mysql", mysqlDSN(cfg.MySQL))
		if err != nil {
			return fmt.Errorf("打开 MySQL 迁移连接: %w", err)
		}
		cleanup = sqlDB.Close
		d, err := newMySQLMigrateDriver(sqlDB, cfg.MySQL.DBName)
		if err != nil {
			_ = cleanup()
			return err
		}
		drv = d
	case "postgres":
		sqlDB, err := sql.Open("pgx", postgresDSN(cfg.Postgres))
		if err != nil {
			return fmt.Errorf("打开 PostgreSQL 迁移连接: %w", err)
		}
		cleanup = sqlDB.Close
		d, err := newPostgresMigrateDriver(sqlDB, cfg.Postgres.DBName)
		if err != nil {
			_ = cleanup()
			return err
		}
		drv = d
	default:
		return fmt.Errorf("不支持的数据库驱动: %q", cfg.Driver)
	}

	m, err := migrate.NewWithInstance("iofs", src, cfg.Driver, drv)
	if err != nil {
		_ = cleanup()
		return fmt.Errorf("初始化迁移器: %w", err)
	}

	migrateErr := m.Up()
	// 不调用 m.Close()：mysql/postgres 的迁移驱动会关闭传入的 *sql.DB，
	// 这里由 cleanup 统一管理独立连接；sqlite 复用 GORM 连接池，绝不关闭。
	if closeErr := cleanup(); closeErr != nil && migrateErr == nil {
		migrateErr = closeErr
	}
	if migrateErr != nil && !errors.Is(migrateErr, migrate.ErrNoChange) {
		return fmt.Errorf("执行数据库迁移: %w", migrateErr)
	}
	return nil
}
