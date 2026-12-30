// Package logging 基于标准库 log/slog 构建结构化日志（docs/02 §1、docs/08 §1）。
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/natefinch/lumberjack.v2"

	"panlite/internal/config"
)

// New 根据配置创建 slog.Logger。
// 同时输出到 stdout；配置了 log.file 时按大小轮转写入文件。
// 返回的 cleanup 用于在进程退出前关闭日志文件。
func New(cfg config.LogConfig) (*slog.Logger, func() error, error) {
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return nil, nil, fmt.Errorf("不支持的日志级别: %q", cfg.Level)
	}

	var writers []io.Writer
	writers = append(writers, os.Stdout)

	cleanup := func() error { return nil }
	if strings.TrimSpace(cfg.File) != "" {
		if dir := filepath.Dir(cfg.File); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, nil, fmt.Errorf("创建日志目录 %q: %w", dir, err)
			}
		}
		lj := &lumberjack.Logger{
			Filename:   cfg.File,
			MaxSize:    cfg.MaxSizeMB,
			MaxBackups: cfg.MaxBackups,
			LocalTime:  true,
			Compress:   true,
		}
		writers = append(writers, lj)
		cleanup = lj.Close
	}

	out := io.MultiWriter(writers...)
	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if strings.EqualFold(cfg.Format, "text") {
		handler = slog.NewTextHandler(out, opts)
	} else {
		handler = slog.NewJSONHandler(out, opts)
	}

	return slog.New(handler).With("service", "panlite"), cleanup, nil
}
