package version

// 版本信息由构建时通过 -ldflags "-X panlite/internal/version.xxx=..." 注入（见根目录 Makefile）。
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)
