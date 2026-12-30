// Package config 负责加载并校验 PanLite 配置（docs/08 §1）。
// 优先级：环境变量（PANLITE_ 前缀） > YAML 配置文件 > 内置默认值。
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// EnvPrefix 是环境变量前缀，嵌套键用 _ 连接（如 PANLITE_DATABASE_DRIVER）。
const EnvPrefix = "PANLITE"

// DefaultConfigFile 是未显式指定 -config 时查找的默认配置文件路径。
const DefaultConfigFile = "config.yml"

// Config 是应用完整配置。
type Config struct {
	Server   ServerConfig   `mapstructure:"server"`
	Database DatabaseConfig `mapstructure:"database"`
	Log      LogConfig      `mapstructure:"log"`
	Auth     AuthConfig     `mapstructure:"auth"`
	Upload   UploadConfig   `mapstructure:"upload"`
	Storage  StorageConfig  `mapstructure:"storage"`
	Privacy  PrivacyConfig  `mapstructure:"privacy"`
	Share    ShareConfig    `mapstructure:"share"`
	Trash    TrashConfig    `mapstructure:"trash"`
	Task     TaskConfig     `mapstructure:"task"`
	Mail     MailConfig     `mapstructure:"mail"`
	Security SecurityConfig `mapstructure:"security"`
	IPDB     IPDBConfig     `mapstructure:"ipdb"`
	Chat     ChatConfig     `mapstructure:"chat"`

	// Source 记录实际加载的配置文件路径；使用内置默认值或文件不存在时为空。
	Source string `mapstructure:"-"`
}

// ServerConfig HTTP 服务配置。
type ServerConfig struct {
	Host      string          `mapstructure:"host"`
	Port      int             `mapstructure:"port"`
	Mode      string          `mapstructure:"mode"`
	BaseURL   string          `mapstructure:"base_url"`
	CORS      CORSConfig      `mapstructure:"cors"`
	RateLimit RateLimitConfig `mapstructure:"rate_limit"`
}

// CORSConfig 跨域白名单。
type CORSConfig struct {
	AllowOrigins []string `mapstructure:"allow_origins"`
}

// RateLimitConfig 限流与登录防撞库配置（docs/07 §2.1）。
type RateLimitConfig struct {
	Enabled             bool `mapstructure:"enabled"`
	LoginQPS            int  `mapstructure:"login_qps"`            // 认证接口每 IP 令牌桶速率（次/秒）
	LoginBurst          int  `mapstructure:"login_burst"`          // 登录接口每 IP 令牌桶突发容量（<=0 时取 ceil(login_qps)）
	GlobalQPS           int  `mapstructure:"global_qps"`           // 全局（所有 IP 合计）登录/注册令牌桶速率（次/秒，0 关闭）
	PasswordConcurrency int  `mapstructure:"password_concurrency"` // 密码哈希并发上限（保护 Argon2 内存/CPU）

	// 登录失败三维计数与渐进锁定（滑动窗口 + 指数退避；<=0 时使用内置默认值）
	IPAccountMaxFailures int `mapstructure:"ip_account_max_failures"` // 同一 IP + 账号失败阈值（默认 5）
	AccountMaxFailures   int `mapstructure:"account_max_failures"`    // 同一账号跨 IP 失败阈值（默认 10）
	IPMaxFailures        int `mapstructure:"ip_max_failures"`         // 同一 IP 跨账号失败阈值（默认 20）
	FailureWindowSeconds int `mapstructure:"failure_window_seconds"`  // 失败计数滑动窗口（默认 900 秒）
	LockBaseSeconds      int `mapstructure:"lock_base_seconds"`       // 首次锁定时长（默认 900 秒 = 15 分钟）
	LockMaxSeconds       int `mapstructure:"lock_max_seconds"`        // 锁定封顶时长（默认 3600 秒 = 1 小时，逐次翻倍）
}

// DatabaseConfig 数据库连接配置（sqlite | mysql | postgres）。
type DatabaseConfig struct {
	Driver       string         `mapstructure:"driver"`
	SQLite       SQLiteConfig   `mapstructure:"sqlite"`
	MySQL        MySQLConfig    `mapstructure:"mysql"`
	Postgres     PostgresConfig `mapstructure:"postgres"`
	MaxOpenConns int            `mapstructure:"max_open_conns"`
	MaxIdleConns int            `mapstructure:"max_idle_conns"`
}

// SQLiteConfig SQLite 配置。
type SQLiteConfig struct {
	Path string `mapstructure:"path"`
}

// MySQLConfig MySQL 配置。
type MySQLConfig struct {
	Host      string `mapstructure:"host"`
	Port      int    `mapstructure:"port"`
	User      string `mapstructure:"user"`
	Password  string `mapstructure:"password"`
	DBName    string `mapstructure:"dbname"`
	Charset   string `mapstructure:"charset"`
	ParseTime bool   `mapstructure:"parse_time"`
	Loc       string `mapstructure:"loc"`
}

// PostgresConfig PostgreSQL 配置。
type PostgresConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	DBName   string `mapstructure:"dbname"`
	SSLMode  string `mapstructure:"sslmode"`
}

// LogConfig 日志配置（slog）。
type LogConfig struct {
	Level      string `mapstructure:"level"`
	Format     string `mapstructure:"format"`
	File       string `mapstructure:"file"`
	MaxSizeMB  int    `mapstructure:"max_size_mb"`
	MaxBackups int    `mapstructure:"max_backups"`
}

// AuthConfig 认证配置。
type AuthConfig struct {
	JWTSecret         string        `mapstructure:"jwt_secret"`
	AccessTTL         time.Duration `mapstructure:"access_ttl"`
	RefreshTTL        time.Duration `mapstructure:"refresh_ttl"`
	Argon2            Argon2Config  `mapstructure:"argon2"`
	RegisterMode      string        `mapstructure:"register_mode"`
	InviteCodes       []string      `mapstructure:"invite_codes"`
	PasswordMinLength int           `mapstructure:"password_min_length"`
}

// Argon2Config Argon2id 参数（登录密码与隐私密码）。
type Argon2Config struct {
	Time     uint32 `mapstructure:"time"`
	MemoryMB uint32 `mapstructure:"memory_mb"`
	Threads  uint8  `mapstructure:"threads"`
}

// UploadConfig 上传配置。
type UploadConfig struct {
	ChunkSizeMB    int           `mapstructure:"chunk_size_mb"`
	MaxFileSizeGB  int           `mapstructure:"max_file_size_gb"`
	MaxConcurrent  int           `mapstructure:"max_concurrent"`
	TempDir        string        `mapstructure:"temp_dir"`
	SessionTTL     time.Duration `mapstructure:"session_ttl"`
	InstantEnabled bool          `mapstructure:"instant_enabled"`
}

// StorageConfig 存储配置。
type StorageConfig struct {
	DefaultDriver string `mapstructure:"default_driver"`
	LocalRoot     string `mapstructure:"local_root"`
	// AvatarDir 用户头像文件目录（客户端裁剪后上传的图片，服务端不做图像处理）。
	AvatarDir string `mapstructure:"avatar_dir"`
	// MinFreeBytes 本地存储池写满判定预留空间（字节）：剩余空间小于该值时视为已满并切换到下一存储池。
	MinFreeBytes int64 `mapstructure:"min_free_bytes"`
}

// PrivacyConfig 隐私空间门禁配置（不涉及文件加密）。
type PrivacyConfig struct {
	UnlockTTL         time.Duration `mapstructure:"unlock_ttl"`
	UnlockMaxTTL      time.Duration `mapstructure:"unlock_max_ttl"`
	MaxFailedAttempts int           `mapstructure:"max_failed_attempts"`
}

// ShareConfig 分享配置。
type ShareConfig struct {
	DefaultExpireDays int `mapstructure:"default_expire_days"`
	TokenLength       int `mapstructure:"token_length"`
	MaxDownloads      int `mapstructure:"max_downloads_default"`
}

// TrashConfig 回收站配置。
type TrashConfig struct {
	RetentionDays int  `mapstructure:"retention_days"`
	CountInQuota  bool `mapstructure:"count_in_quota"`
}

// TaskConfig 进程内后台任务配置。
type TaskConfig struct {
	Workers int `mapstructure:"workers"`
}

// MailConfig 邮件配置。
type MailConfig struct {
	Enabled  bool   `mapstructure:"enabled"`
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	From     string `mapstructure:"from"`
	SSL      bool   `mapstructure:"ssl"`
}

// SecurityConfig 安全相关配置。
type SecurityConfig struct {
	MasterKey      string   `mapstructure:"master_key"`
	TrustedProxies []string `mapstructure:"trusted_proxies"`
}

// IPDBConfig IP 地理位置离线库（ip2region xdb）配置。
// 文件缺失时不阻塞启动，仅记录告警，IP 位置字段留空。
type IPDBConfig struct {
	// Path 为 xdb 文件路径，相对路径会依次在当前目录、可执行文件目录及上级目录中查找。
	Path string `mapstructure:"path"`
}

// ChatConfig 即时聊天配置（M8 文本聊天；docs/12 §7.7）。
// enabled 为默认值，管理后台保存 chat.enabled 设置后以数据库设置为准（热生效）。
type ChatConfig struct {
	// Enabled 聊天总开关默认值（默认关闭；超管可在管理后台开启）。
	Enabled bool `mapstructure:"enabled"`
	// MaxMeshParticipants 音视频 mesh 通话人数上限（M9 使用，预留）。
	MaxMeshParticipants int `mapstructure:"max_mesh_participants"`
	// MessageRetentionDays 消息保留天数（0 = 永久保留）。
	MessageRetentionDays int `mapstructure:"message_retention_days"`
	WS                   ChatWSConfig `mapstructure:"ws"`
}

// ChatWSConfig WebSocket 长连接配置。
type ChatWSConfig struct {
	// MaxConnectionsPerUser 每用户最大并发连接数（超限踢最旧连接）。
	MaxConnectionsPerUser int `mapstructure:"max_connections_per_user"`
	// SendRateQPS 每用户消息发送速率上限（条 / 秒，令牌桶）。
	SendRateQPS int `mapstructure:"send_rate_qps"`
}

// Default 返回与 config.yml 一致的默认配置。
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Host:    "0.0.0.0",
			Port:    8080,
			Mode:    "release",
			BaseURL: "",
			CORS: CORSConfig{
				AllowOrigins: []string{"http://localhost:5173"},
			},
			RateLimit: RateLimitConfig{
				Enabled:              true,
				LoginQPS:             5,
				LoginBurst:           5,
				GlobalQPS:            30,
				PasswordConcurrency:  4,
				IPAccountMaxFailures: 5,
				AccountMaxFailures:   10,
				IPMaxFailures:        20,
				FailureWindowSeconds: 900,
				LockBaseSeconds:      900,
				LockMaxSeconds:       3600,
			},
		},
		Database: DatabaseConfig{
			Driver: "sqlite",
			SQLite: SQLiteConfig{Path: "./data/panlite.db"},
			MySQL: MySQLConfig{
				Host:      "127.0.0.1",
				Port:      3306,
				User:      "panlite",
				Password:  "",
				DBName:    "panlite",
				Charset:   "utf8mb4",
				ParseTime: true,
				Loc:       "Local",
			},
			Postgres: PostgresConfig{
				Host:     "127.0.0.1",
				Port:     5432,
				User:     "panlite",
				Password: "",
				DBName:   "panlite",
				SSLMode:  "disable",
			},
			MaxOpenConns: 20,
			MaxIdleConns: 5,
		},
		Log: LogConfig{
			Level:      "info",
			Format:     "json",
			File:       "./data/logs/panlite.log",
			MaxSizeMB:  50,
			MaxBackups: 5,
		},
		Auth: AuthConfig{
			JWTSecret:         "",
			AccessTTL:         30 * time.Minute,
			RefreshTTL:        168 * time.Hour,
			Argon2:            Argon2Config{Time: 3, MemoryMB: 64, Threads: 4},
			RegisterMode:      "invite",
			InviteCodes:       []string{},
			PasswordMinLength: 8,
		},
		Upload: UploadConfig{
			ChunkSizeMB:    4,
			MaxFileSizeGB:  10,
			MaxConcurrent:  3,
			TempDir:        "./data/tmp",
			SessionTTL:     24 * time.Hour,
			InstantEnabled: true,
		},
		Storage: StorageConfig{
			DefaultDriver: "local",
			LocalRoot:     "./data/storage",
			AvatarDir:     "./data/avatars",
			MinFreeBytes:  0,
		},
		Privacy: PrivacyConfig{
			UnlockTTL:         15 * time.Minute,
			UnlockMaxTTL:      2 * time.Hour,
			MaxFailedAttempts: 5,
		},
		Share: ShareConfig{
			DefaultExpireDays: 7,
			TokenLength:       16,
			MaxDownloads:      0,
		},
		Trash: TrashConfig{
			RetentionDays: 30,
			CountInQuota:  true,
		},
		Task: TaskConfig{Workers: 4},
		Mail: MailConfig{
			Enabled: false,
			Host:    "",
			Port:    465,
			User:    "",
			From:    "",
			SSL:     true,
		},
		Security: SecurityConfig{
			MasterKey:      "",
			TrustedProxies: []string{"127.0.0.1"},
		},
		IPDB: IPDBConfig{
			Path: "ipdata/ip2region_v4.xdb",
		},
		Chat: ChatConfig{
			Enabled:              false,
			MaxMeshParticipants:  4,
			MessageRetentionDays: 0,
			WS: ChatWSConfig{
				MaxConnectionsPerUser: 5,
				SendRateQPS:           10,
			},
		},
	}
}

// Load 加载配置。
// path 为空时查找当前目录下的 config.yml（不存在则使用内置默认值，便于单二进制/容器开箱即用）；
// path 非空时视为显式指定，文件不存在会返回错误。
func Load(path string) (*Config, error) {
	cfg := Default()
	v := viper.New()
	bindDefaults(v, cfg)

	v.SetEnvPrefix(EnvPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	explicit := strings.TrimSpace(path) != ""
	if !explicit {
		path = DefaultConfigFile
	}
	v.SetConfigFile(path)

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if errors.As(err, &notFound) || errors.Is(err, fs.ErrNotExist) {
			if explicit {
				return nil, fmt.Errorf("读取配置文件 %q: %w", path, err)
			}
		} else {
			return nil, fmt.Errorf("解析配置文件 %q: %w", path, err)
		}
	} else {
		cfg.Source = v.ConfigFileUsed()
	}

	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("解码配置: %w", err)
	}

	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Normalize 对配置做规范化（去空白、转小写等）。
func (c *Config) Normalize() {
	c.Server.Mode = strings.ToLower(strings.TrimSpace(c.Server.Mode))
	c.Database.Driver = strings.ToLower(strings.TrimSpace(c.Database.Driver))
	c.Log.Level = strings.ToLower(strings.TrimSpace(c.Log.Level))
	c.Log.Format = strings.ToLower(strings.TrimSpace(c.Log.Format))
	c.Auth.RegisterMode = strings.ToLower(strings.TrimSpace(c.Auth.RegisterMode))
	c.Storage.DefaultDriver = strings.ToLower(strings.TrimSpace(c.Storage.DefaultDriver))
	c.Database.MySQL.Loc = strings.TrimSpace(c.Database.MySQL.Loc)
	if c.Database.MySQL.Loc == "" {
		c.Database.MySQL.Loc = "Local"
	}
	if c.Database.MySQL.Charset == "" {
		c.Database.MySQL.Charset = "utf8mb4"
	}
}

// Validate 校验关键配置项的合法性。
func (c *Config) Validate() error {
	if strings.TrimSpace(c.Server.Host) == "" {
		return errors.New("配置校验失败: server.host 不能为空")
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("配置校验失败: server.port=%d 超出范围 1-65535", c.Server.Port)
	}
	switch c.Server.Mode {
	case "debug", "release":
	default:
		return fmt.Errorf("配置校验失败: server.mode=%q 仅支持 debug | release", c.Server.Mode)
	}

	if c.Database.MaxOpenConns < 0 || c.Database.MaxIdleConns < 0 {
		return errors.New("配置校验失败: database.max_open_conns / max_idle_conns 不能为负数")
	}
	switch c.Database.Driver {
	case "sqlite":
		if strings.TrimSpace(c.Database.SQLite.Path) == "" {
			return errors.New("配置校验失败: database.sqlite.path 不能为空")
		}
	case "mysql":
		if err := validateHostPort("database.mysql", c.Database.MySQL.Host, c.Database.MySQL.Port); err != nil {
			return err
		}
		if c.Database.MySQL.User == "" || c.Database.MySQL.DBName == "" {
			return errors.New("配置校验失败: database.mysql.user / dbname 不能为空")
		}
	case "postgres":
		if err := validateHostPort("database.postgres", c.Database.Postgres.Host, c.Database.Postgres.Port); err != nil {
			return err
		}
		if c.Database.Postgres.User == "" || c.Database.Postgres.DBName == "" {
			return errors.New("配置校验失败: database.postgres.user / dbname 不能为空")
		}
	default:
		return fmt.Errorf("配置校验失败: database.driver=%q 仅支持 sqlite | mysql | postgres", c.Database.Driver)
	}

	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("配置校验失败: log.level=%q 仅支持 debug | info | warn | error", c.Log.Level)
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		return fmt.Errorf("配置校验失败: log.format=%q 仅支持 json | text", c.Log.Format)
	}

	switch c.Auth.RegisterMode {
	case "open", "invite", "admin_only", "closed":
	default:
		return fmt.Errorf("配置校验失败: auth.register_mode=%q 仅支持 open | invite | admin_only | closed", c.Auth.RegisterMode)
	}
	if c.Auth.PasswordMinLength < 6 || c.Auth.PasswordMinLength > 128 {
		return fmt.Errorf("配置校验失败: auth.password_min_length=%d 超出范围 6-128", c.Auth.PasswordMinLength)
	}
	if c.Auth.AccessTTL <= 0 || c.Auth.RefreshTTL <= 0 {
		return errors.New("配置校验失败: auth.access_ttl / refresh_ttl 必须大于 0")
	}
	if c.Auth.Argon2.Time < 1 || c.Auth.Argon2.MemoryMB < 8 || c.Auth.Argon2.Threads < 1 {
		return errors.New("配置校验失败: auth.argon2 参数非法（time≥1, memory_mb≥8, threads≥1）")
	}
	if c.Task.Workers < 1 {
		return fmt.Errorf("配置校验失败: task.workers=%d 必须 ≥ 1", c.Task.Workers)
	}
	if c.Storage.MinFreeBytes < 0 {
		return errors.New("配置校验失败: storage.min_free_bytes 不能为负数")
	}
	rl := c.Server.RateLimit
	if rl.LoginQPS < 0 || rl.LoginBurst < 0 || rl.GlobalQPS < 0 || rl.PasswordConcurrency < 0 {
		return errors.New("配置校验失败: server.rate_limit 的速率 / 并发参数不能为负数")
	}
	if rl.IPAccountMaxFailures < 0 || rl.AccountMaxFailures < 0 || rl.IPMaxFailures < 0 ||
		rl.FailureWindowSeconds < 0 || rl.LockBaseSeconds < 0 || rl.LockMaxSeconds < 0 {
		return errors.New("配置校验失败: server.rate_limit 的失败锁定参数不能为负数")
	}
	if c.Chat.MessageRetentionDays < 0 || c.Chat.WS.MaxConnectionsPerUser < 0 || c.Chat.WS.SendRateQPS < 0 {
		return errors.New("配置校验失败: chat 的消息保留天数 / WS 连接数 / 发送速率不能为负数")
	}
	return nil
}

func validateHostPort(section, host string, port int) error {
	if strings.TrimSpace(host) == "" {
		return fmt.Errorf("配置校验失败: %s.host 不能为空", section)
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("配置校验失败: %s.port=%d 超出范围 1-65535", section, port)
	}
	return nil
}

// bindDefaults 将所有默认值注册到 Viper，保证缺失的 YAML 字段与环境变量覆盖都能生效。
func bindDefaults(v *viper.Viper, d *Config) {
	// server
	v.SetDefault("server.host", d.Server.Host)
	v.SetDefault("server.port", d.Server.Port)
	v.SetDefault("server.mode", d.Server.Mode)
	v.SetDefault("server.base_url", d.Server.BaseURL)
	v.SetDefault("server.cors.allow_origins", d.Server.CORS.AllowOrigins)
	v.SetDefault("server.rate_limit.enabled", d.Server.RateLimit.Enabled)
	v.SetDefault("server.rate_limit.login_qps", d.Server.RateLimit.LoginQPS)
	v.SetDefault("server.rate_limit.login_burst", d.Server.RateLimit.LoginBurst)
	v.SetDefault("server.rate_limit.global_qps", d.Server.RateLimit.GlobalQPS)
	v.SetDefault("server.rate_limit.password_concurrency", d.Server.RateLimit.PasswordConcurrency)
	v.SetDefault("server.rate_limit.ip_account_max_failures", d.Server.RateLimit.IPAccountMaxFailures)
	v.SetDefault("server.rate_limit.account_max_failures", d.Server.RateLimit.AccountMaxFailures)
	v.SetDefault("server.rate_limit.ip_max_failures", d.Server.RateLimit.IPMaxFailures)
	v.SetDefault("server.rate_limit.failure_window_seconds", d.Server.RateLimit.FailureWindowSeconds)
	v.SetDefault("server.rate_limit.lock_base_seconds", d.Server.RateLimit.LockBaseSeconds)
	v.SetDefault("server.rate_limit.lock_max_seconds", d.Server.RateLimit.LockMaxSeconds)

	// database
	v.SetDefault("database.driver", d.Database.Driver)
	v.SetDefault("database.sqlite.path", d.Database.SQLite.Path)
	v.SetDefault("database.mysql.host", d.Database.MySQL.Host)
	v.SetDefault("database.mysql.port", d.Database.MySQL.Port)
	v.SetDefault("database.mysql.user", d.Database.MySQL.User)
	v.SetDefault("database.mysql.password", d.Database.MySQL.Password)
	v.SetDefault("database.mysql.dbname", d.Database.MySQL.DBName)
	v.SetDefault("database.mysql.charset", d.Database.MySQL.Charset)
	v.SetDefault("database.mysql.parse_time", d.Database.MySQL.ParseTime)
	v.SetDefault("database.mysql.loc", d.Database.MySQL.Loc)
	v.SetDefault("database.postgres.host", d.Database.Postgres.Host)
	v.SetDefault("database.postgres.port", d.Database.Postgres.Port)
	v.SetDefault("database.postgres.user", d.Database.Postgres.User)
	v.SetDefault("database.postgres.password", d.Database.Postgres.Password)
	v.SetDefault("database.postgres.dbname", d.Database.Postgres.DBName)
	v.SetDefault("database.postgres.sslmode", d.Database.Postgres.SSLMode)
	v.SetDefault("database.max_open_conns", d.Database.MaxOpenConns)
	v.SetDefault("database.max_idle_conns", d.Database.MaxIdleConns)

	// log
	v.SetDefault("log.level", d.Log.Level)
	v.SetDefault("log.format", d.Log.Format)
	v.SetDefault("log.file", d.Log.File)
	v.SetDefault("log.max_size_mb", d.Log.MaxSizeMB)
	v.SetDefault("log.max_backups", d.Log.MaxBackups)

	// auth
	v.SetDefault("auth.jwt_secret", d.Auth.JWTSecret)
	v.SetDefault("auth.access_ttl", d.Auth.AccessTTL)
	v.SetDefault("auth.refresh_ttl", d.Auth.RefreshTTL)
	v.SetDefault("auth.argon2.time", d.Auth.Argon2.Time)
	v.SetDefault("auth.argon2.memory_mb", d.Auth.Argon2.MemoryMB)
	v.SetDefault("auth.argon2.threads", d.Auth.Argon2.Threads)
	v.SetDefault("auth.register_mode", d.Auth.RegisterMode)
	v.SetDefault("auth.invite_codes", d.Auth.InviteCodes)
	v.SetDefault("auth.password_min_length", d.Auth.PasswordMinLength)

	// upload
	v.SetDefault("upload.chunk_size_mb", d.Upload.ChunkSizeMB)
	v.SetDefault("upload.max_file_size_gb", d.Upload.MaxFileSizeGB)
	v.SetDefault("upload.max_concurrent", d.Upload.MaxConcurrent)
	v.SetDefault("upload.temp_dir", d.Upload.TempDir)
	v.SetDefault("upload.session_ttl", d.Upload.SessionTTL)
	v.SetDefault("upload.instant_enabled", d.Upload.InstantEnabled)

	// storage
	v.SetDefault("storage.default_driver", d.Storage.DefaultDriver)
	v.SetDefault("storage.local_root", d.Storage.LocalRoot)
	v.SetDefault("storage.avatar_dir", d.Storage.AvatarDir)
	v.SetDefault("storage.min_free_bytes", d.Storage.MinFreeBytes)

	// ipdb（IP 地理位置离线库）
	v.SetDefault("ipdb.path", d.IPDB.Path)

	// privacy
	v.SetDefault("privacy.unlock_ttl", d.Privacy.UnlockTTL)
	v.SetDefault("privacy.unlock_max_ttl", d.Privacy.UnlockMaxTTL)
	v.SetDefault("privacy.max_failed_attempts", d.Privacy.MaxFailedAttempts)

	// share
	v.SetDefault("share.default_expire_days", d.Share.DefaultExpireDays)
	v.SetDefault("share.token_length", d.Share.TokenLength)
	v.SetDefault("share.max_downloads_default", d.Share.MaxDownloads)

	// trash
	v.SetDefault("trash.retention_days", d.Trash.RetentionDays)
	v.SetDefault("trash.count_in_quota", d.Trash.CountInQuota)

	// task
	v.SetDefault("task.workers", d.Task.Workers)

	// mail
	v.SetDefault("mail.enabled", d.Mail.Enabled)
	v.SetDefault("mail.host", d.Mail.Host)
	v.SetDefault("mail.port", d.Mail.Port)
	v.SetDefault("mail.user", d.Mail.User)
	v.SetDefault("mail.password", d.Mail.Password)
	v.SetDefault("mail.from", d.Mail.From)
	v.SetDefault("mail.ssl", d.Mail.SSL)

	// security
	v.SetDefault("security.master_key", d.Security.MasterKey)
	v.SetDefault("security.trusted_proxies", d.Security.TrustedProxies)

	// chat
	v.SetDefault("chat.enabled", d.Chat.Enabled)
	v.SetDefault("chat.max_mesh_participants", d.Chat.MaxMeshParticipants)
	v.SetDefault("chat.message_retention_days", d.Chat.MessageRetentionDays)
	v.SetDefault("chat.ws.max_connections_per_user", d.Chat.WS.MaxConnectionsPerUser)
	v.SetDefault("chat.ws.send_rate_qps", d.Chat.WS.SendRateQPS)
}
