// Package handler 放置 HTTP 处理器（Handler 层只做参数绑定、调用 service、组装响应）。
package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/version"
)

// HealthResponse 是 /healthz 的响应数据。
type HealthResponse struct {
	Status        string `json:"status"`
	DB            string `json:"db"`
	Version       string `json:"version"`
	Time          string `json:"time"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

// HealthHandler 提供健康检查（docs/04 §3.11：GET /healthz，含 DB ping）。
type HealthHandler struct {
	db        *gorm.DB
	startedAt time.Time
}

// NewHealthHandler 创建健康检查处理器。
func NewHealthHandler(db *gorm.DB) *HealthHandler {
	return &HealthHandler{db: db, startedAt: time.Now()}
}

// Check 执行数据库 ping 并返回服务状态；数据库不可用时返回 503。
func (h *HealthHandler) Check(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	sqlDB, err := h.db.DB()
	if err == nil {
		err = sqlDB.PingContext(ctx)
	}
	if err != nil {
		response.Fail(c, errors.Wrap(
			errors.CodeInternal, http.StatusServiceUnavailable, "数据库不可用", err,
		))
		return
	}

	response.OK(c, HealthResponse{
		Status:        "ok",
		DB:            "ok",
		Version:       version.Version,
		Time:          time.Now().UTC().Format(time.RFC3339),
		UptimeSeconds: int64(time.Since(h.startedAt).Seconds()),
	})
}
