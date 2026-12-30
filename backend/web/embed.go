// Package web 内嵌前端构建产物（web 目录由 Vite 输出到 backend/web/dist，见 docs/08 §3）。
package web

import "embed"

// Dist 内嵌 dist 目录；产物在构建前由 `web/` 目录下 `pnpm build` 生成。
//
//go:embed all:dist
var Dist embed.FS
