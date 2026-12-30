package server

import (
	"strings"

	"github.com/gin-gonic/gin"

	"panlite/internal/auth"
	"panlite/internal/handler"
	"panlite/internal/model"
	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/repository"
	"panlite/internal/service"
)

// RequireAuth 校验 Authorization: Bearer <access token>，并从数据库加载用户状态。
// 每次请求实时检查用户状态，保证「禁用用户即时失效」（docs/07 §2.2）。
func RequireAuth(tokens *auth.TokenManager, store *repository.Store, privacy *service.PrivacyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := strings.TrimSpace(c.GetHeader("Authorization"))
		if len(header) <= 7 || !strings.EqualFold(header[:7], "Bearer ") {
			response.Fail(c, errors.ErrUnauthorized)
			return
		}
		tokenString := strings.TrimSpace(header[7:])
		if tokenString == "" {
			response.Fail(c, errors.ErrUnauthorized)
			return
		}
		claims, err := tokens.ParseAccessToken(tokenString)
		if err != nil {
			response.Fail(c, errors.ErrUnauthorized)
			return
		}
		user, err := store.Users.FindByID(c.Request.Context(), claims.UserID)
		if err != nil {
			if repository.IsNotFound(err) {
				response.Fail(c, errors.ErrUnauthorized)
				return
			}
			response.Fail(c, err)
			return
		}
		if user.Status != model.UserStatusActive {
			response.Fail(c, errors.ErrAccountDisabled)
			return
		}
		handler.SetAuth(c, user, claims)
		// 隐私空间：解析 X-Privacy-Token 写入请求上下文，并在有效期内滑动续期
		if token := strings.TrimSpace(c.GetHeader("X-Privacy-Token")); token != "" {
			ctx := service.WithPrivacyToken(c.Request.Context(), token)
			if privacy != nil {
				if renewed, ok := privacy.RenewToken(ctx, token); ok {
					c.Header("X-Privacy-Token", renewed)
					ctx = service.WithPrivacyToken(ctx, renewed)
				}
			}
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}

// RequirePermission 功能权限校验（Casbin RBAC）：越权返回 HTTP 403（code 30002）。
func RequirePermission(rbac *auth.RBAC, resource, action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		user := handler.CurrentUser(c)
		if user == nil {
			response.Fail(c, errors.ErrUnauthorized)
			return
		}
		ok, err := rbac.Enforce(user.ID, resource, action)
		if err != nil {
			response.Fail(c, err)
			return
		}
		if !ok {
			response.Fail(c, errors.ErrNoPermission)
			return
		}
		c.Next()
	}
}
