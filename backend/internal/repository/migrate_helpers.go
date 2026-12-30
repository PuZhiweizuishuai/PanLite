package repository

import (
	"database/sql"
	"fmt"

	"github.com/golang-migrate/migrate/v4/database"
	mysqlmigrate "github.com/golang-migrate/migrate/v4/database/mysql"
	pgmigrate "github.com/golang-migrate/migrate/v4/database/postgres"
)

// newMySQLMigrateDriver 基于独立 *sql.DB 构造 golang-migrate 的 MySQL 驱动。
func newMySQLMigrateDriver(sqlDB *sql.DB, dbName string) (database.Driver, error) {
	drv, err := mysqlmigrate.WithInstance(sqlDB, &mysqlmigrate.Config{
		DatabaseName:    dbName,
		MigrationsTable: "schema_migrations",
	})
	if err != nil {
		return nil, fmt.Errorf("初始化 MySQL 迁移驱动: %w", err)
	}
	return drv, nil
}

// newPostgresMigrateDriver 基于独立 *sql.DB 构造 golang-migrate 的 PostgreSQL 驱动。
func newPostgresMigrateDriver(sqlDB *sql.DB, dbName string) (database.Driver, error) {
	drv, err := pgmigrate.WithInstance(sqlDB, &pgmigrate.Config{
		DatabaseName:    dbName,
		SchemaName:      "public",
		MigrationsTable: "schema_migrations",
	})
	if err != nil {
		return nil, fmt.Errorf("初始化 PostgreSQL 迁移驱动: %w", err)
	}
	return drv, nil
}
