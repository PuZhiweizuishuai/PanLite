package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"panlite/internal/config"
)

func TestNewWritesJSONAndTextLogs(t *testing.T) {
	for _, format := range []string{"json", "text"} {
		t.Run(format, func(t *testing.T) {
			cfg := config.Default().Log
			cfg.Format = format
			cfg.Level = "debug"
			cfg.File = filepath.Join(t.TempDir(), "logs", "panlite.log")

			logger, cleanup, err := New(cfg)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			logger.Debug("hello-panlite", "k", "v")
			if err := cleanup(); err != nil {
				t.Fatalf("cleanup() error = %v", err)
			}

			data, err := os.ReadFile(cfg.File)
			if err != nil {
				t.Fatalf("read log file: %v", err)
			}
			content := string(data)
			if !strings.Contains(content, "hello-panlite") || !strings.Contains(content, "service=panlite") && format == "text" {
				t.Fatalf("unexpected log content: %q", content)
			}
			if format == "json" && !strings.Contains(content, `"msg":"hello-panlite"`) {
				t.Fatalf("expected json log line, got: %q", content)
			}
		})
	}
}

func TestNewRejectsUnknownLevel(t *testing.T) {
	cfg := config.Default().Log
	cfg.Level = "verbose"
	if _, _, err := New(cfg); err == nil {
		t.Fatal("expected error for unknown log level")
	}
}
