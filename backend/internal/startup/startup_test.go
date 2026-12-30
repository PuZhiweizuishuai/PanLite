package startup

import (
	"bytes"
	"strings"
	"testing"
)

func TestBannerLinesAligned(t *testing.T) {
	lines := strings.Split(Banner(), "\n")
	if len(lines) != 5 {
		t.Fatalf("banner line count = %d, want 5", len(lines))
	}
	width := len([]rune(lines[0]))
	for i, l := range lines {
		if got := len([]rune(l)); got != width {
			t.Errorf("banner line %d width = %d, want %d: %q", i, got, width, l)
		}
	}
}

func TestRenderOrderAndContent(t *testing.T) {
	var buf bytes.Buffer
	Print(&buf, Info{
		Version:    "v1.2.3",
		Commit:     "abc1234",
		BuildTime:  "2026-12-30T00:00:00Z",
		Mode:       "debug",
		GoVersion:  "go1.26.0",
		OS:         "windows",
		Arch:       "amd64",
		PID:        4321,
		ListenAddr: "http://0.0.0.0:8080",
		DBDriver:   "sqlite",
		DBTarget:   "./data/panlite.db",
		LogLevel:   "info",
		LogFormat:  "json",
		LogFile:    "./data/logs/panlite.log",
		StartTime:  "2026-12-30 10:00:00",
	})
	out := buf.String()

	// 顺序：字符画 → 版本信息 → 运行模式 → 系统信息
	bannerIdx := strings.Index(out, Banner())
	versionIdx := strings.Index(out, "v1.2.3")
	modeIdx := strings.Index(out, "debug（调试模式）")
	if bannerIdx < 0 || versionIdx < 0 || modeIdx < 0 {
		t.Fatalf("missing sections in output:\n%s", out)
	}
	if !(bannerIdx < versionIdx && versionIdx < modeIdx) {
		t.Fatalf("unexpected section order: banner=%d version=%d mode=%d", bannerIdx, versionIdx, modeIdx)
	}

	for _, want := range []string{
		"abc1234", "2026-12-30T00:00:00Z", "go1.26.0 windows/amd64",
		"4321", "http://0.0.0.0:8080", "./data/panlite.db",
		"内置默认配置", "info / json", "2026-12-30 10:00:00",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestModeLabelRelease(t *testing.T) {
	if got := ModeLabel("release"); got != "release（发布模式）" {
		t.Fatalf("ModeLabel(release) = %q", got)
	}
	if got := ModeLabel("DEBUG"); got != "debug（调试模式）" {
		t.Fatalf("ModeLabel(DEBUG) = %q", got)
	}
}
