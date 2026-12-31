// Command panlite 是 PanLite 后端服务入口（单二进制：API + 内嵌前端 + 自动迁移）。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"panlite/internal/config"
	"panlite/internal/logging"
	"panlite/internal/repository"
	"panlite/internal/server"
	"panlite/internal/startup"
	"panlite/internal/version"
	webassets "panlite/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("panlite exited with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath  string
		showVersion bool
	)
	flag.StringVar(&configPath, "config", "", "配置文件路径（默认 ./config.yml；文件不存在时使用内置默认值）")
	flag.BoolVar(&showVersion, "version", false, "打印版本信息并退出")
	flag.Parse()

	if showVersion {
		fmt.Printf("PanLite %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildTime)
		return nil
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("加载配置: %w", err)
	}

	logger, closeLog, err := logging.New(cfg.Log)
	if err != nil {
		return fmt.Errorf("初始化日志: %w", err)
	}
	defer func() { _ = closeLog() }()
	slog.SetDefault(logger)

	addr := net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port))

	// 启动展示：PanLite 字符画 → 版本信息 → 运行模式（debug/release）与系统基本信息
	startup.Print(os.Stdout, startup.Info{
		Version:    version.Version,
		Commit:     version.Commit,
		BuildTime:  version.BuildTime,
		Mode:       cfg.Server.Mode,
		GoVersion:  runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		PID:        os.Getpid(),
		ListenAddr: "http://" + addr,
		DBDriver:   cfg.Database.Driver,
		DBTarget:   dbTarget(cfg.Database),
		ConfigSrc:  cfg.Source,
		LogLevel:   cfg.Log.Level,
		LogFormat:  cfg.Log.Format,
		LogFile:    cfg.Log.File,
		StartTime:  time.Now().Format("2006-01-02 15:04:05"),
	})

	if cfg.Source != "" {
		logger.Info("configuration loaded", "source", cfg.Source)
	} else {
		logger.Info("configuration loaded", "source", "built-in defaults")
	}

	if err := ensureDataDirs(cfg); err != nil {
		return err
	}

	db, err := repository.Open(cfg.Database)
	if err != nil {
		return fmt.Errorf("打开数据库: %w", err)
	}
	if sqlDB, dbErr := db.DB(); dbErr == nil {
		defer func() { _ = sqlDB.Close() }()
	}

	if err := repository.Migrate(db, cfg.Database); err != nil {
		return err
	}
	logger.Info("database ready", "driver", cfg.Database.Driver)

	webFS, err := fs.Sub(webassets.Dist, "dist")
	if err != nil {
		return fmt.Errorf("加载内嵌前端资源: %w", err)
	}

	srv, err := server.New(cfg, db, logger, webFS)
	if err != nil {
		return fmt.Errorf("初始化 HTTP 服务: %w", err)
	}

	// 启动进程内后台任务 worker pool（打包 / 回收站清理 / 过期分片清理）
	taskCtx, stopTasks := context.WithCancel(context.Background())
	srv.Services().Tasks.Start(taskCtx)
	defer func() {
		stopTasks()
		srv.Services().Tasks.Stop()
	}()
	// 启动跨服务器传输 worker（挂载导入 / 导出后台执行，传输列表轮询进度）
	srv.Services().Transfers.Start(taskCtx)
	defer srv.Services().Transfers.Stop()
	// 启动离线下载调度循环（提交下载器 / 轮询进度 / 完成后导入网盘）
	srv.Services().Offline.Start(taskCtx)
	defer srv.Services().Offline.Stop()
	// 退出时关闭全部聊天 WebSocket 连接
	defer srv.Services().Chat.Close()

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// 不设置 ReadTimeout / WriteTimeout：大文件上传下载与流式响应可能持续较长时间
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening",
			"addr", addr,
			"mode", cfg.Server.Mode,
			"version", version.Version,
		)
		errCh <- httpServer.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received, stopping server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("优雅关闭 HTTP 服务: %w", err)
		}
		logger.Info("server stopped")
		return nil
	}
}

// dbTarget 返回数据库目标描述（sqlite 路径或 host:port/dbname），不包含密码等敏感信息。
func dbTarget(dbc config.DatabaseConfig) string {
	switch dbc.Driver {
	case "sqlite":
		return dbc.SQLite.Path
	case "mysql":
		return fmt.Sprintf("%s:%d/%s", dbc.MySQL.Host, dbc.MySQL.Port, dbc.MySQL.DBName)
	case "postgres":
		return fmt.Sprintf("%s:%d/%s", dbc.Postgres.Host, dbc.Postgres.Port, dbc.Postgres.DBName)
	default:
		return ""
	}
}

// ensureDataDirs 创建运行所需的数据目录（SQLite 目录、上传临时目录、本地对象库根目录、头像目录）。
func ensureDataDirs(cfg *config.Config) error {
	var dirs []string
	if cfg.Database.Driver == "sqlite" && cfg.Database.SQLite.Path != ":memory:" {
		dirs = append(dirs, filepath.Dir(cfg.Database.SQLite.Path))
	}
	dirs = append(dirs, cfg.Upload.TempDir, cfg.Storage.LocalRoot, cfg.Storage.AvatarDir)

	for _, dir := range dirs {
		if dir == "" || dir == "." {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建数据目录 %q: %w", dir, err)
		}
	}
	return nil
}
