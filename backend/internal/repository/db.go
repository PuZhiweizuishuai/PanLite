// Package repository 封装 GORM 数据访问、数据库连接与版本化迁移（docs/02 §5、docs/03）。
package repository

import (
	"context"
	"fmt"
	stdlog "log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"panlite/internal/config"
)

// gormLog 仅记录慢查询与真实错误，忽略 ErrRecordNotFound（查询不到记录属于正常业务分支）。
var gormLog = gormlogger.New(
	stdlog.New(os.Stdout, "\r\n", stdlog.LstdFlags),
	gormlogger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  gormlogger.Warn,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	},
)

// Open 按配置打开数据库连接池并执行连通性检查。
func Open(cfg config.DatabaseConfig) (*gorm.DB, error) {
	var dialector gorm.Dialector

	switch cfg.Driver {
	case "sqlite":
		path := cfg.SQLite.Path
		if path != ":memory:" {
			if dir := filepath.Dir(path); dir != "" && dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return nil, fmt.Errorf("创建 SQLite 数据目录 %q: %w", dir, err)
				}
			}
		}
		dialector = sqlite.Open(sqliteDSN(path))
	case "mysql":
		dialector = mysql.Open(mysqlDSN(cfg.MySQL))
	case "postgres":
		dialector = postgres.Open(postgresDSN(cfg.Postgres))
	default:
		return nil, fmt.Errorf("不支持的数据库驱动: %q", cfg.Driver)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: gormLog,
	})
	if err != nil {
		return nil, fmt.Errorf("连接数据库(%s): %w", cfg.Driver, err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("获取底层连接池: %w", err)
	}
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	if cfg.Driver == "sqlite" {
		// SQLite 为单写者模型，多连接只会制造锁竞争（BUSY / BUSY_SNAPSHOT）；
		// 限制为单连接，由 database/sql 在进程内排队交接，避免 SQLite busy 轮询等待。
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
	}
	sqlDB.SetConnMaxLifetime(time.Hour)
	sqlDB.SetConnMaxIdleTime(10 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("数据库连通性检查失败(%s): %w", cfg.Driver, err)
	}
	return db, nil
}

// sqliteDSN 为纯 Go SQLite（glebarez/go-sqlite）拼接连接串。
// 默认启用 WAL、busy_timeout 与 _txlock=immediate：事务以 BEGIN IMMEDIATE 开启，
// 一开始即获取写锁，并发写冲突时按 busy_timeout 排队等待，而不是读事务升级写事务
// 时直接返回 SQLITE_BUSY_SNAPSHOT(517)（docs/09 §2）。
func sqliteDSN(path string) string {
	params := []string{
		"_pragma=busy_timeout(10000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=foreign_keys(1)",
		"_pragma=synchronous(NORMAL)",
		"_txlock=immediate",
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + strings.Join(params, "&")
}

// mysqlDSN 拼接 go-sql-driver/mysql DSN；multiStatements 供迁移脚本与批量语句使用。
func mysqlDSN(c config.MySQLConfig) string {
	loc := c.Loc
	if loc == "" {
		loc = "Local"
	}
	charset := c.Charset
	if charset == "" {
		charset = "utf8mb4"
	}
	return fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=%t&loc=%s&multiStatements=true",
		c.User, c.Password, c.Host, c.Port, c.DBName, charset, c.ParseTime, url.QueryEscape(loc),
	)
}

// postgresDSN 拼接 pgx 可识别的 key=value 连接串。
func postgresDSN(c config.PostgresConfig) string {
	sslMode := c.SSLMode
	if sslMode == "" {
		sslMode = "disable"
	}
	parts := []string{
		"host=" + quoteDSNValue(c.Host),
		fmt.Sprintf("port=%d", c.Port),
		"user=" + quoteDSNValue(c.User),
		"password=" + quoteDSNValue(c.Password),
		"dbname=" + quoteDSNValue(c.DBName),
		"sslmode=" + quoteDSNValue(sslMode),
	}
	return strings.Join(parts, " ")
}

func quoteDSNValue(v string) string {
	if v == "" {
		return "''"
	}
	if strings.ContainsAny(v, " '\\") {
		v = strings.ReplaceAll(v, `\`, `\\`)
		v = strings.ReplaceAll(v, `'`, `\'`)
		return "'" + v + "'"
	}
	return v
}
