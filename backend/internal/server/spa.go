package server

import (
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
)

// spaHandler 托管嵌入的前端构建产物（docs/02 §2.6、docs/08 §3）：
//   - 存在的静态文件直接返回（/assets 长缓存、/vditor 缓存一天）；
//   - 非 /api 的 GET/HEAD 且无扩展名路径回退到 index.html（Vue Router history 模式）；
//   - /api 下未匹配路由与缺失的静态资源返回统一 JSON 404。
func spaHandler(webFS fs.FS, logger *slog.Logger) gin.HandlerFunc {
	fileServer := http.FileServer(http.FS(webFS))

	return func(c *gin.Context) {
		reqPath := c.Request.URL.Path

		// 未匹配的 API 路由
		if reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") {
			response.Fail(c, errors.ErrRouteNotFound)
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			response.Fail(c, errors.ErrRouteNotFound)
			return
		}
		if webFS == nil {
			response.Fail(c, errors.ErrResourceNotFound)
			return
		}

		// path.Clean 清理路径，fs.FS 拒绝 .. 越界访问
		p := strings.TrimPrefix(path.Clean("/"+reqPath), "/")
		if p == "" {
			p = "index.html"
		}

		if p != "index.html" {
			if info, err := fs.Stat(webFS, p); err == nil && !info.IsDir() {
				switch {
				case strings.HasPrefix(p, "assets/"):
					c.Header("Cache-Control", "public, max-age=31536000, immutable")
				case strings.HasPrefix(p, "vditor/"):
					c.Header("Cache-Control", "public, max-age=86400")
				default:
					c.Header("Cache-Control", "no-cache")
				}
				c.Request.URL.Path = "/" + p
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
			// 缺失的静态资源 / 带扩展名路径不回退到 index.html
			if strings.HasPrefix(p, "assets/") || strings.HasPrefix(p, "vditor/") || path.Ext(p) != "" {
				response.Fail(c, errors.ErrResourceNotFound)
				return
			}
		}

		// SPA fallback：返回 index.html
		index, err := fs.ReadFile(webFS, "index.html")
		if err != nil {
			logger.Error("embedded index.html missing", "error", err)
			response.Fail(c, errors.ErrResourceNotFound)
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	}
}
