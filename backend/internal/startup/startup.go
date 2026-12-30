// Package startup 负责后端启动时打印的 ASCII 字符画、版本信息与系统基本信息。
package startup

import (
	"fmt"
	"io"
	"strings"
)

// bannerLines 是由字符拼接而成的 “PanLite” ASCII 字符画（5 行等高，等宽字体下对齐）。
var bannerLines = [5]string{
	` ____                  _      _ _         `,
	`|  _ \  __ _ _ __     | |    (_) |_ ___   `,
	`| |_) |/ _` + "`" + ` | '_ \    | |    | | __/ _ \  `,
	`|  __/| (_| | | | |   | |___ | | ||  __/  `,
	`|_|    \__,_|_| |_|   |_____||_|\__\___|  `,
}

// Banner 返回完整的 “PanLite” 字符画（不含末尾换行）。
func Banner() string {
	return strings.Join(bannerLines[:], "\n")
}

// ModeLabel 返回运行模式的展示文案。
func ModeLabel(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), "debug") {
		return "debug（调试模式）"
	}
	return "release（发布模式）"
}

// Info 是启动时展示的版本与系统基本信息。
type Info struct {
	Version    string // 版本号（如 v1.0.0 / dev）
	Commit     string // 构建提交哈希
	BuildTime  string // 构建时间
	Mode       string // 运行模式：debug | release
	GoVersion  string // Go 运行时版本
	OS         string // 操作系统（如 windows / linux）
	Arch       string // CPU 架构（如 amd64 / arm64）
	PID        int    // 进程号
	ListenAddr string // HTTP 监听地址（如 http://0.0.0.0:8080）
	DBDriver   string // 数据库驱动（sqlite | mysql | postgres）
	DBTarget   string // 数据库目标（sqlite 路径或 host:port/dbname，不含密码）
	ConfigSrc  string // 配置文件路径（为空表示使用内置默认配置）
	LogLevel   string // 日志级别
	LogFormat  string // 日志格式（json | text）
	LogFile    string // 日志文件（可选）
	StartTime  string // 启动时间（本地时间，建议格式 2006-01-02 15:04:05）
}

// Render 生成完整的启动展示文本：先字符画，再版本信息，最后运行模式与系统基本信息。
func Render(in Info) string {
	var b strings.Builder

	b.WriteString(Banner())
	b.WriteString("\n")

	// 版本信息块
	title := "PanLite"
	if in.Version != "" {
		title += " " + in.Version
	}
	b.WriteString("\n  " + title + "\n")
	b.WriteString("  Commit    : " + orUnknown(in.Commit) + "\n")
	b.WriteString("  BuildTime : " + orUnknown(in.BuildTime) + "\n")

	// 运行模式与系统基本信息
	b.WriteString("\n  运行模式   : " + ModeLabel(in.Mode) + "\n")
	if in.GoVersion != "" || in.OS != "" {
		b.WriteString("  Go 版本    : " + strings.TrimSpace(in.GoVersion+" "+in.OS+"/"+in.Arch) + "\n")
	}
	if in.PID > 0 {
		b.WriteString(fmt.Sprintf("  进程 PID   : %d\n", in.PID))
	}
	if in.ListenAddr != "" {
		b.WriteString("  监听地址   : " + in.ListenAddr + "\n")
	}
	if in.DBDriver != "" {
		db := in.DBDriver
		if in.DBTarget != "" {
			db += "（" + in.DBTarget + "）"
		}
		b.WriteString("  数据库     : " + db + "\n")
	}
	if in.ConfigSrc != "" {
		b.WriteString("  配置文件   : " + in.ConfigSrc + "\n")
	} else {
		b.WriteString("  配置文件   : 内置默认配置\n")
	}
	if in.LogLevel != "" || in.LogFormat != "" {
		logInfo := in.LogLevel
		if in.LogFormat != "" {
			if logInfo != "" {
				logInfo += " / "
			}
			logInfo += in.LogFormat
		}
		if in.LogFile != "" {
			logInfo += " → " + in.LogFile
		}
		b.WriteString("  日志       : " + logInfo + "\n")
	}
	if in.StartTime != "" {
		b.WriteString("  启动时间   : " + in.StartTime + "\n")
	}

	return b.String()
}

// Print 将启动展示文本写入 w。
func Print(w io.Writer, in Info) {
	_, _ = io.WriteString(w, Render(in))
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}
