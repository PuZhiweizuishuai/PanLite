package handler

import (
	"github.com/gin-gonic/gin"

	"panlite/internal/auth"
	"panlite/internal/model"
)

const (
	ctxUserKey   = "panlite.auth.user"
	ctxClaimsKey = "panlite.auth.claims"
)

// SetAuth 将认证通过的用户与令牌声明写入请求上下文（由认证中间件调用）。
func SetAuth(c *gin.Context, user *model.User, claims *auth.AccessClaims) {
	c.Set(ctxUserKey, user)
	c.Set(ctxClaimsKey, claims)
}

// CurrentUser 读取当前登录用户；未认证时返回 nil。
func CurrentUser(c *gin.Context) *model.User {
	v, ok := c.Get(ctxUserKey)
	if !ok {
		return nil
	}
	u, _ := v.(*model.User)
	return u
}

// CurrentClaims 读取当前 access token 声明；未认证时返回 nil。
func CurrentClaims(c *gin.Context) *auth.AccessClaims {
	v, ok := c.Get(ctxClaimsKey)
	if !ok {
		return nil
	}
	claims, _ := v.(*auth.AccessClaims)
	return claims
}
