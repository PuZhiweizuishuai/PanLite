package repository

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"panlite/internal/config"
)

func TestOpenAndMigrateSQLite(t *testing.T) {
	cfg := config.Default().Database
	cfg.SQLite.Path = filepath.Join(t.TempDir(), "data", "panlite.db")

	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB() error = %v", err)
	}
	defer sqlDB.Close()

	if err := Migrate(db, cfg); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}
	if !db.Migrator().HasTable("settings") {
		t.Fatal("settings table should exist after migration")
	}
	if !db.Migrator().HasTable("schema_migrations") {
		t.Fatal("schema_migrations table should exist after migration")
	}
	// 000002_accounts_* 新增的表
	for _, table := range []string{
		"users", "roles", "user_roles", "casbin_rule", "storage_policies",
		"user_quotas", "refresh_tokens", "login_logs", "audit_logs",
	} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("%s table should exist after migration", table)
		}
	}

	// 000003_files_* 新增的表
	for _, table := range []string{"files", "upload_sessions", "upload_parts", "tasks"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("%s table should exist after migration", table)
		}
	}

	// 000004_tags_* 新增的表
	for _, table := range []string{"tags", "file_tags"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("%s table should exist after migration", table)
		}
	}

	// 000005_shares_notes 新增的表
	for _, table := range []string{"shares", "share_targets", "share_access_logs", "notes", "note_tags"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("%s table should exist after migration", table)
		}
	}

	// 000006_privacy_storage 新增的表与列
	for _, table := range []string{"privacy_folders"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("%s table should exist after migration", table)
		}
	}
	if !db.Migrator().HasColumn("storage_policies", "owner_id") {
		t.Fatal("storage_policies.owner_id should exist after migration")
	}

	// 000007_thumbnails / 000008_thumbnail_status：files 缩略图对象键与生成状态
	if !db.Migrator().HasColumn("files", "thumbnail_key") {
		t.Fatal("files.thumbnail_key should exist after migration")
	}
	if !db.Migrator().HasColumn("files", "thumbnail_status") {
		t.Fatal("files.thumbnail_status should exist after migration")
	}

	// 000009_storage_allocation：storage_policies.priority
	if !db.Migrator().HasColumn("storage_policies", "priority") {
		t.Fatal("storage_policies.priority should exist after migration")
	}

	// 000010_invite_codes：邀请码独立表
	if !db.Migrator().HasTable("invite_codes") {
		t.Fatal("invite_codes table should exist after migration")
	}

	// 000011_email_2fa：用户邮箱二次验证开关
	if !db.Migrator().HasColumn("users", "email_2fa_enabled") {
		t.Fatal("users.email_2fa_enabled should exist after migration")
	}

	// 000012_ip_location：记录 IP 的表新增 IP 地理位置字段
	for _, col := range []struct{ table, column string }{
		{"users", "last_login_ip_location"},
		{"refresh_tokens", "ip_location"},
		{"login_logs", "ip_location"},
		{"audit_logs", "ip_location"},
		{"share_access_logs", "ip_location"},
		{"invite_codes", "used_ip_location"},
	} {
		if !db.Migrator().HasColumn(col.table, col.column) {
			t.Fatalf("%s.%s should exist after migration", col.table, col.column)
		}
	}

	// 000013_login_history_index：登录历史按用户 + 时间查询的复合索引
	if !db.Migrator().HasIndex("login_logs", "idx_login_logs_user_created_at") {
		t.Fatal("login_logs.idx_login_logs_user_created_at should exist after migration")
	}

	// 000015_chat：即时聊天会话 / 成员 / 消息表
	for _, table := range []string{"conversations", "conversation_members", "messages"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("%s table should exist after migration", table)
		}
	}
	if !db.Migrator().HasIndex("conversations", "idx_conversations_pair_key") {
		t.Fatal("conversations.idx_conversations_pair_key should exist after migration")
	}
	if !db.Migrator().HasIndex("messages", "idx_messages_client_msg") {
		t.Fatal("messages.idx_messages_client_msg should exist after migration")
	}

	// 000016_chat_history_index：聊天记录日期筛选 / 上下文查询索引
	if !db.Migrator().HasIndex("messages", "idx_messages_conv_created") {
		t.Fatal("messages.idx_messages_conv_created should exist after migration")
	}
	if !db.Migrator().HasIndex("messages", "idx_messages_created_at") {
		t.Fatal("messages.idx_messages_created_at should exist after migration")
	}

	// 000017_history_retention_index：任务记录按状态 + 更新时间清理索引
	if !db.Migrator().HasIndex("tasks", "idx_tasks_status_updated_at") {
		t.Fatal("tasks.idx_tasks_status_updated_at should exist after migration")
	}

	// 000018_transfer_tasks：跨服务器传输任务（挂载导入 / 导出后台化 + 传输列表）
	if !db.Migrator().HasTable("transfer_tasks") {
		t.Fatal("transfer_tasks table should exist after migration")
	}
	if !db.Migrator().HasIndex("transfer_tasks", "idx_transfer_tasks_user") {
		t.Fatal("transfer_tasks.idx_transfer_tasks_user should exist after migration")
	}
	if !db.Migrator().HasIndex("transfer_tasks", "idx_transfer_tasks_status") {
		t.Fatal("transfer_tasks.idx_transfer_tasks_status should exist after migration")
	}

	var version int
	var dirty bool
	if err := sqlDB.QueryRow(`SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&version, &dirty); err != nil {
		t.Fatalf("query schema_migrations error = %v", err)
	}
	if version != 19 || dirty {
		t.Fatalf("schema_migrations = (version=%d, dirty=%v), want (19, false)", version, dirty)
	}

	// 幂等：再次迁移应忽略 ErrNoChange
	if err := Migrate(db, cfg); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}

	// 验证基线表可用（含保留字列 "group"）
	if _, err := sqlDB.Exec(
		`INSERT INTO settings ("key", "value", "group", "updated_at") VALUES (?, ?, ?, CURRENT_TIMESTAMP)`,
		"site.name", `"PanLite"`, "general",
	); err != nil {
		t.Fatalf("insert settings error = %v", err)
	}
	var value string
	if err := sqlDB.QueryRow(`SELECT "value" FROM settings WHERE "key" = ?`, "site.name").Scan(&value); err != nil {
		t.Fatalf("select settings error = %v", err)
	}
	if value != `"PanLite"` {
		t.Fatalf("settings value = %q", value)
	}

	// SQLite 应启用 WAL 模式
	var journalMode string
	if err := sqlDB.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode error = %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
}

func TestSQLiteDSN(t *testing.T) {
	dsn := sqliteDSN("./data/panlite.db")
	for _, want := range []string{
		"./data/panlite.db?",
		"_pragma=busy_timeout(10000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=foreign_keys(1)",
		"_pragma=synchronous(NORMAL)",
		"_txlock=immediate",
	} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("sqliteDSN() = %q, want substring %q", dsn, want)
		}
	}
}

func TestSQLiteSingleConnection(t *testing.T) {
	cfg := config.Default().Database
	cfg.Driver = "sqlite"
	cfg.SQLite.Path = filepath.Join(t.TempDir(), "single.db")
	cfg.MaxOpenConns = 20
	cfg.MaxIdleConns = 5

	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB() error = %v", err)
	}
	defer sqlDB.Close()
	if got := sqlDB.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("SQLite MaxOpenConns = %d, want 1", got)
	}
	if err := db.Exec("CREATE TABLE IF NOT EXISTS lock_check (id INTEGER PRIMARY KEY, v TEXT)").Error; err != nil {
		t.Fatalf("create table error = %v", err)
	}

	// 写事务应以 BEGIN IMMEDIATE 开启：另一个连接持有写锁时，事务应等待而不是立刻返回 517
	other, err := sql.Open("sqlite", sqliteDSN(cfg.SQLite.Path))
	if err != nil {
		t.Fatalf("open other conn error = %v", err)
	}
	defer other.Close()
	conn, err := other.Conn(context.Background())
	if err != nil {
		t.Fatalf("other.Conn() error = %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("other BEGIN IMMEDIATE error = %v", err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(80 * time.Millisecond)
		_, _ = conn.ExecContext(context.Background(), "COMMIT")
		close(released)
	}()
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.Exec("INSERT INTO lock_check (v) VALUES (?)", "ok").Error
	}); err != nil {
		t.Fatalf("transaction should wait for lock then succeed, got %v", err)
	}
	<-released
}

func TestMySQLDSN(t *testing.T) {
	cfg := config.Default().Database.MySQL
	cfg.Password = "p@ss"
	dsn := mysqlDSN(cfg)
	want := "panlite:p@ss@tcp(127.0.0.1:3306)/panlite?charset=utf8mb4&parseTime=true&loc=Local&multiStatements=true"
	if dsn != want {
		t.Fatalf("mysqlDSN() = %q, want %q", dsn, want)
	}
}

func TestPostgresDSN(t *testing.T) {
	cfg := config.Default().Database.Postgres
	cfg.Password = "p'ass word"
	dsn := postgresDSN(cfg)
	if !strings.Contains(dsn, "host=127.0.0.1") || !strings.Contains(dsn, "port=5432") ||
		!strings.Contains(dsn, "dbname=panlite") || !strings.Contains(dsn, "sslmode=disable") {
		t.Fatalf("postgresDSN() = %q missing expected parts", dsn)
	}
	if !strings.Contains(dsn, `password='p\'ass word'`) {
		t.Fatalf("postgresDSN() = %q password not quoted/escaped", dsn)
	}
}
