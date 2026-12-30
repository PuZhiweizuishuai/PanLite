package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

const (
	// RefreshCookieName 是 refresh token 的 httpOnly Cookie 名（docs/07 §2.2）。
	RefreshCookieName = "panlite_refresh"
	refreshCookiePath = "/api/v1/auth"
)

func requestMeta(c *gin.Context) service.RequestMeta {
	return service.RequestMeta{IP: c.ClientIP(), UserAgent: c.Request.UserAgent()}
}

// bindJSON 绑定 JSON 请求体；失败时直接返回统一参数错误。
func bindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		response.Fail(c, errors.WithMessage(errors.ErrInvalidParams, "请求参数格式错误"))
		return false
	}
	return true
}

// setRefreshCookie 将 refresh token 写入 httpOnly + SameSite=Strict Cookie（HTTPS 时加 Secure）。
func setRefreshCookie(c *gin.Context, token string, ttl time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    token,
		Path:     refreshCookiePath,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(c),
		SameSite: http.SameSiteStrictMode,
	})
}

// clearRefreshCookie 清除 refresh Cookie。
func clearRefreshCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    "",
		Path:     refreshCookiePath,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   isHTTPS(c),
		SameSite: http.SameSiteStrictMode,
	})
}

// refreshTokenFromRequest 优先取请求体 refresh_token，其次取 httpOnly Cookie。
func refreshTokenFromRequest(c *gin.Context, bodyToken string) string {
	if strings.TrimSpace(bodyToken) != "" {
		return strings.TrimSpace(bodyToken)
	}
	if v, err := c.Cookie(RefreshCookieName); err == nil {
		return v
	}
	return ""
}

func isHTTPS(c *gin.Context) bool {
	if c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

// parseIDParam 解析路径参数中的正整数 ID；失败时返回 400。
func parseIDParam(c *gin.Context, name string) (uint64, bool) {
	raw := c.Param(name)
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		response.Fail(c, errors.New(errors.CodeInvalidParams, http.StatusBadRequest, "无效的 ID 参数"))
		return 0, false
	}
	return id, true
}

// parseQueryInt 解析整数查询参数（缺省或非法时返回默认值）。
func parseQueryInt(c *gin.Context, name string, def int) int {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}
