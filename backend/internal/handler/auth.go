package handler

import (
	"errors"
	"io"
	"time"

	"github.com/gin-gonic/gin"

	errs "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

// AuthHandler 提供注册 / 登录 / 刷新 / 登出接口（docs/04 §3.1）。
type AuthHandler struct {
	svc *service.AuthService
}

// NewAuthHandler 创建认证处理器。
func NewAuthHandler(svc *service.AuthService) *AuthHandler {
	return &AuthHandler{svc: svc}
}

type registerRequest struct {
	Username   string `json:"username" binding:"required"`
	Email      string `json:"email"`
	Password   string `json:"password" binding:"required"`
	InviteCode string `json:"invite_code"`
	Nickname   string `json:"nickname"`
}

// Register POST /api/v1/auth/register：按注册模式创建普通用户并自动登录。
func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.svc.Register(c.Request.Context(), requestMeta(c), service.RegisterInput{
		Username:   req.Username,
		Email:      req.Email,
		Password:   req.Password,
		InviteCode: req.InviteCode,
		Nickname:   req.Nickname,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	setRefreshCookie(c, result.RefreshToken, time.Duration(result.RefreshExpiresIn)*time.Second)
	response.OK(c, result)
}

type loginRequest struct {
	Username  string `json:"username" binding:"required"`
	Password  string `json:"password" binding:"required"`
	TOTPCode  string `json:"totp_code"`
	EmailCode string `json:"email_code"`
}

// Login POST /api/v1/auth/login：用户名 / 邮箱 + 密码登录（开启两步验证后需 totp_code 或 email_code）。
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.svc.Login(c.Request.Context(), requestMeta(c), service.LoginInput{
		Username:  req.Username,
		Password:  req.Password,
		TOTPCode:  req.TOTPCode,
		EmailCode: req.EmailCode,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	setRefreshCookie(c, result.RefreshToken, time.Duration(result.RefreshExpiresIn)*time.Second)
	response.OK(c, result)
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Refresh POST /api/v1/auth/refresh：轮换 refresh token（请求体或 httpOnly Cookie）。
func (h *AuthHandler) Refresh(c *gin.Context) {
	var req refreshRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		response.Fail(c, errs.WithMessage(errs.ErrInvalidParams, "请求参数格式错误"))
		return
	}
	raw := refreshTokenFromRequest(c, req.RefreshToken)
	result, err := h.svc.Refresh(c.Request.Context(), requestMeta(c), raw)
	if err != nil {
		clearRefreshCookie(c)
		response.Fail(c, err)
		return
	}
	setRefreshCookie(c, result.RefreshToken, time.Duration(result.RefreshExpiresIn)*time.Second)
	response.OK(c, result)
}

// ---------- 邮箱验证码：忘记密码 / 二次登录验证 ----------

type forgotPasswordRequest struct {
	Identifier string `json:"identifier" binding:"required"`
}

// SendPasswordResetCode POST /api/v1/auth/password/forgot：向绑定邮箱发送重置密码验证码。
func (h *AuthHandler) SendPasswordResetCode(c *gin.Context) {
	var req forgotPasswordRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.SendPasswordResetCode(c.Request.Context(), requestMeta(c), req.Identifier); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"sent": true})
}

type resetPasswordRequest struct {
	Identifier  string `json:"identifier" binding:"required"`
	Code        string `json:"code" binding:"required"`
	NewPassword string `json:"new_password" binding:"required"`
}

// ResetPassword POST /api/v1/auth/password/reset：校验邮箱验证码并重置密码。
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req resetPasswordRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.ResetPasswordByEmail(c.Request.Context(), requestMeta(c), req.Identifier, req.Code, req.NewPassword); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"reset": true})
}

type sendLoginEmailCodeRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// SendLoginEmailCode POST /api/v1/auth/2fa/email/send：校验账号密码后向绑定邮箱发送登录验证码。
func (h *AuthHandler) SendLoginEmailCode(c *gin.Context) {
	var req sendLoginEmailCodeRequest
	if !bindJSON(c, &req) {
		return
	}
	masked, err := h.svc.SendLoginEmailCode(c.Request.Context(), requestMeta(c), req.Username, req.Password)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"sent": true, "masked_email": masked})
}

type logoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Logout POST /api/v1/auth/logout：吊销当前 refresh 所在会话族并清除 Cookie。
func (h *AuthHandler) Logout(c *gin.Context) {
	var req logoutRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		// 登出以清理会话为先，请求体解析失败时忽略 body，继续按 Cookie / access claims 吊销
		req.RefreshToken = ""
	}
	user := CurrentUser(c)
	claims := CurrentClaims(c)
	if user == nil || claims == nil {
		clearRefreshCookie(c)
		response.OK(c, gin.H{"logged_out": true})
		return
	}
	raw := refreshTokenFromRequest(c, req.RefreshToken)
	if err := h.svc.Logout(c.Request.Context(), requestMeta(c), user.ID, claims.SessionID, raw); err != nil {
		response.Fail(c, err)
		return
	}
	clearRefreshCookie(c)
	response.OK(c, gin.H{"logged_out": true})
}
