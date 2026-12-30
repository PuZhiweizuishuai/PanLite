// Package response 提供统一 JSON 响应格式（docs/04 §1）：
//
//	{ "code": 0, "message": "ok", "data": {}, "request_id": "req_xxx" }
package response

import (
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	errors "panlite/internal/pkg/errors"
)

// ContextKeyRequestID 是请求 ID 在 gin.Context 中的键名。
const ContextKeyRequestID = "request_id"

// Envelope 是统一响应结构。
type Envelope struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	Data      any    `json:"data"`
	RequestID string `json:"request_id"`
}

// SetRequestID 写入当前请求的 ID（由 RequestID 中间件调用）。
func SetRequestID(c *gin.Context, id string) {
	c.Set(ContextKeyRequestID, id)
}

// RequestID 读取当前请求的 ID。
func RequestID(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(ContextKeyRequestID)
}

// OK 返回 HTTP 200 成功响应。
func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Envelope{
		Code:      0,
		Message:   "ok",
		Data:      data,
		RequestID: RequestID(c),
	})
}

// Fail 将错误转换为统一错误响应并中止后续处理。
// 非 *errs.Error 一律按内部错误处理；内部原因仅记录日志，不返回给调用方。
func Fail(c *gin.Context, err error) {
	appErr, ok := errors.As(err)
	if !ok {
		appErr = errors.Wrap(errors.CodeInternal, http.StatusInternalServerError, "内部错误", err)
	}
	if appErr.HTTPStatus >= http.StatusInternalServerError {
		slog.ErrorContext(c.Request.Context(), "request failed",
			"request_id", RequestID(c),
			"method", c.Request.Method,
			"path", c.FullPath(),
			"code", appErr.Code,
			"error", appErr.Error(),
		)
	}
	status := appErr.HTTPStatus
	if status == 0 {
		status = http.StatusInternalServerError
	}
	if appErr.RetryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(appErr.RetryAfter))
	}
	c.AbortWithStatusJSON(status, Envelope{
		Code:      appErr.Code,
		Message:   appErr.Message,
		Data:      nil,
		RequestID: RequestID(c),
	})
}
