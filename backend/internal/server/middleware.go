package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// RequestID 为每个请求分配 X-Request-ID（优先沿用上游合法值，否则生成 req_ 前缀随机 ID）。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if !isValidRequestID(id) {
			id = newRequestID()
		}
		response.SetRequestID(c, id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}

func isValidRequestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		if !isAlphaNum && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

func newRequestID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		// 极端情况下退化为时间戳，保证请求不中断
		return fmt.Sprintf("req_%x", time.Now().UnixNano())
	}
	return "req_" + hex.EncodeToString(b)
}

// SecurityHeaders 设置安全响应头（docs/07 §7）：
// 全局：X-Content-Type-Options / X-Frame-Options / Referrer-Policy / Permissions-Policy；
// 非 API 路径（SPA 页面）追加 CSP：仅允许同源脚本，样式允许内联（DaisyUI / Vditor 运行时需要），
// 媒体与框架允许 blob:（预览弹窗）。
// Vditor 资源为线上 CDN 模式（系统设置 site.vditor_cdn 为 http(s):// 地址）时，
// 自动把该 CDN 的源（scheme://host）加入 script/style/img/media/font/connect 指令，
// 便于页面从 CDN 加载 Vditor 运行时资源；本地自托管（/vditor）时策略保持仅同源。
func SecurityHeaders(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// CSP 仅对 SPA 页面（非 /api/ 路径）下发，避免干扰 API 响应；
		// 静态资源响应无需按设置动态计算 CSP（且避免每个静态请求都查库），直接使用本地策略。
		if !strings.HasPrefix(c.Request.URL.Path, "/api/") {
			cdn := service.DefaultVditorCDN
			if settings != nil && !isStaticPath(c.Request.URL.Path) {
				cdn = settings.VditorCDN(c.Request.Context())
			}
			h.Set("Content-Security-Policy", buildCSP(cdn))
		}
		c.Next()
	}
}

const cspTemplate = "default-src 'self'; script-src 'self'%s; style-src 'self' 'unsafe-inline'%s; " +
	"img-src 'self' data: blob:%s; media-src 'self' blob:%s; font-src 'self' data:%s; " +
	"connect-src 'self' ws: wss:%s; frame-src 'self' blob:; object-src 'none'; base-uri 'self'; " +
	"form-action 'self'; frame-ancestors 'self'"

// buildCSP 按 Vditor 资源地址生成 CSP；外部 CDN 时追加其源，本地 /vditor 时与原策略完全一致。
func buildCSP(vditorCDN string) string {
	origin := cdnOrigin(vditorCDN)
	extra := ""
	if origin != "" {
		extra = " " + origin
	}
	return fmt.Sprintf(cspTemplate, extra, extra, extra, extra, extra, extra)
}

// cdnOrigin 从 Vditor 资源地址中提取 CSP 源（scheme://host[:port]）；本地路径 / 非法地址返回空串。
func cdnOrigin(raw string) string {
	v := strings.TrimSpace(raw)
	if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	if u.User != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// AccessLog 记录 HTTP 访问日志（静态资源不记录，避免刷屏）。
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		path := c.Request.URL.Path
		if isStaticPath(path) {
			return
		}
		attrs := []any{
			"request_id", response.RequestID(c),
			"method", c.Request.Method,
			"path", path,
			"status", c.Writer.Status(),
			"latency_ms", float64(time.Since(start).Microseconds()) / 1000.0,
			"client_ip", c.ClientIP(),
		}
		switch {
		case c.Writer.Status() >= http.StatusInternalServerError:
			logger.Error("http request", attrs...)
		case c.Writer.Status() >= http.StatusBadRequest:
			logger.Warn("http request", attrs...)
		default:
			logger.Info("http request", attrs...)
		}
	}
}

func isStaticPath(path string) bool {
	return strings.HasPrefix(path, "/assets/") ||
		strings.HasPrefix(path, "/vditor/") ||
		path == "/favicon.svg" ||
		path == "/favicon.ico"
}

// Recovery 捕获 panic，记录堆栈并返回统一内部错误响应，避免泄露内部细节。
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("panic recovered",
					"request_id", response.RequestID(c),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
					"panic", fmt.Sprint(r),
					"stack", string(debug.Stack()),
				)
				if !c.Writer.Written() {
					response.Fail(c, errors.Wrap(
						errors.CodeInternal, http.StatusInternalServerError, "内部错误", fmt.Errorf("panic: %v", r),
					))
				} else {
					c.Abort()
				}
			}
		}()
		c.Next()
	}
}

// CORS 按白名单设置跨域响应头，并处理 OPTIONS 预检请求。
func CORS(allowOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowOrigins))
	allowAll := false
	for _, o := range allowOrigins {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			continue
		}
		allowed[o] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin == "" {
			c.Next()
			return
		}
		_, ok := allowed[origin]
		if !ok && !allowAll {
			// 非白名单来源：不设置 CORS 头（浏览器会拦截）；预检直接结束
			if c.Request.Method == http.MethodOptions {
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
			c.Next()
			return
		}

		// 精确回显 Origin（credentials=true 场景下不能返回 *）
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Vary", "Origin")
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID, X-Privacy-Token, X-Share-Token, Idempotency-Key")
		c.Header("Access-Control-Expose-Headers", "X-Request-ID, Content-Disposition")
		c.Header("Access-Control-Max-Age", "600")

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
