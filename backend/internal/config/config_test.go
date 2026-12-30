package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaultsWhenConfigFileMissing(t *testing.T) {
	t.Chdir(t.TempDir())

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Source != "" {
		t.Fatalf("Source = %q, want empty (built-in defaults)", cfg.Source)
	}
	if cfg.Server.Port != 8080 || cfg.Server.Host != "0.0.0.0" || cfg.Server.Mode != "release" {
		t.Fatalf("unexpected server defaults: %+v", cfg.Server)
	}
	if cfg.Database.Driver != "sqlite" || cfg.Database.SQLite.Path != "./data/panlite.db" {
		t.Fatalf("unexpected database defaults: %+v", cfg.Database)
	}
	if cfg.Log.Level != "info" || cfg.Log.Format != "json" {
		t.Fatalf("unexpected log defaults: %+v", cfg.Log)
	}
	if cfg.Auth.AccessTTL != 30*time.Minute || cfg.Auth.RefreshTTL != 168*time.Hour {
		t.Fatalf("unexpected auth ttl defaults: %v / %v", cfg.Auth.AccessTTL, cfg.Auth.RefreshTTL)
	}
	if len(cfg.Security.TrustedProxies) != 1 || cfg.Security.TrustedProxies[0] != "127.0.0.1" {
		t.Fatalf("unexpected trusted proxies: %v", cfg.Security.TrustedProxies)
	}
}

func TestLoadYAMLAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	content := `
server:
  port: 9091
  mode: debug
database:
  sqlite:
    path: ./tmp/test.db
log:
  level: warn
  format: text
auth:
  access_ttl: 45m
  argon2: { time: 4, memory_mb: 128, threads: 2 }
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PANLITE_SERVER_PORT", "9092")
	t.Setenv("PANLITE_DATABASE_DRIVER", "postgres")
	t.Setenv("PANLITE_AUTH_JWT_SECRET", "env-secret")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Source != path {
		t.Fatalf("Source = %q, want %q", cfg.Source, path)
	}
	if cfg.Server.Port != 9092 {
		t.Fatalf("env should override yaml: port = %d, want 9092", cfg.Server.Port)
	}
	if cfg.Server.Mode != "debug" {
		t.Fatalf("mode = %q, want debug", cfg.Server.Mode)
	}
	if cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("defaults should be kept for absent yaml keys: host = %q", cfg.Server.Host)
	}
	if cfg.Database.Driver != "postgres" {
		t.Fatalf("driver = %q, want postgres from env", cfg.Database.Driver)
	}
	if cfg.Database.SQLite.Path != "./tmp/test.db" {
		t.Fatalf("sqlite path = %q", cfg.Database.SQLite.Path)
	}
	if cfg.Log.Level != "warn" || cfg.Log.Format != "text" {
		t.Fatalf("unexpected log config: %+v", cfg.Log)
	}
	if cfg.Auth.AccessTTL != 45*time.Minute {
		t.Fatalf("access_ttl = %v, want 45m", cfg.Auth.AccessTTL)
	}
	if cfg.Auth.Argon2.Time != 4 || cfg.Auth.Argon2.MemoryMB != 128 || cfg.Auth.Argon2.Threads != 2 {
		t.Fatalf("unexpected argon2 config: %+v", cfg.Auth.Argon2)
	}
	if cfg.Auth.JWTSecret != "env-secret" {
		t.Fatalf("jwt secret from env not applied: %q", cfg.Auth.JWTSecret)
	}
}

func TestLoadExplicitMissingFileFails(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "not-exist.yml"))
	if err == nil {
		t.Fatal("expected error for explicit missing config file")
	}
}

func TestValidateRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(c *Config)
	}{
		{"empty host", func(c *Config) { c.Server.Host = " " }},
		{"bad port", func(c *Config) { c.Server.Port = 70000 }},
		{"bad mode", func(c *Config) { c.Server.Mode = "staging" }},
		{"bad driver", func(c *Config) { c.Database.Driver = "oracle" }},
		{"empty sqlite path", func(c *Config) { c.Database.SQLite.Path = "" }},
		{"mysql missing db", func(c *Config) { c.Database.Driver = "mysql"; c.Database.MySQL.DBName = "" }},
		{"bad log level", func(c *Config) { c.Log.Level = "trace" }},
		{"bad log format", func(c *Config) { c.Log.Format = "xml" }},
		{"bad register mode", func(c *Config) { c.Auth.RegisterMode = "anyone" }},
		{"zero workers", func(c *Config) { c.Task.Workers = 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(cfg)
			cfg.Normalize()
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate() expected error for %s", tc.name)
			}
		})
	}
}

func TestRepositoryConfigFileIsValid(t *testing.T) {
	// 仓库根目录的 backend/config.yml 必须能通过加载与校验
	path := filepath.Join("..", "..", "config.yml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) error = %v", path, err)
	}
	if cfg.Database.Driver != "sqlite" || cfg.Server.Port != 8080 {
		t.Fatalf("unexpected config.yml values: driver=%s port=%d", cfg.Database.Driver, cfg.Server.Port)
	}
}
