package handler

import (
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	errs "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
	"panlite/internal/service"
)

const maxAvatarUploadBytes = 2 << 20

// UserHandler 提供个人中心接口（/users/me/*）与公开头像读取。
type UserHandler struct {
	users *service.UserService
	auth  *service.AuthService
}

// NewUserHandler 创建个人中心处理器。
func NewUserHandler(users *service.UserService, authSvc *service.AuthService) *UserHandler {
	return &UserHandler{users: users, auth: authSvc}
}

// Me GET /api/v1/users/me：资料 + 角色 + 权限点。
func (h *UserHandler) Me(c *gin.Context) {
	user := CurrentUser(c)
	profile, err := h.users.Profile(c.Request.Context(), user.ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, profile)
}

type updateProfileRequest struct {
	Nickname *string `json:"nickname"`
	Bio      *string `json:"bio"`
	Email    *string `json:"email"`
}

// UpdateMe PUT /api/v1/users/me：修改资料。
func (h *UserHandler) UpdateMe(c *gin.Context) {
	var req updateProfileRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	profile, err := h.users.UpdateProfile(c.Request.Context(), user.ID, requestMeta(c), service.UpdateProfileInput{
		Nickname: req.Nickname, Bio: req.Bio, Email: req.Email,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, profile)
}

type updatePreferencesRequest struct {
	Theme           *string `json:"theme"`
	Language        *string `json:"language"`
	DefaultView     *string `json:"default_view"`
	DefaultPolicyID *uint64 `json:"default_policy_id"`
}

// UpdatePreferences PUT /api/v1/users/me/preferences：修改偏好。
func (h *UserHandler) UpdatePreferences(c *gin.Context) {
	var req updatePreferencesRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	profile, err := h.users.UpdatePreferences(c.Request.Context(), user.ID, requestMeta(c), service.UpdatePreferencesInput{
		Theme: req.Theme, Language: req.Language, DefaultView: req.DefaultView, DefaultPolicyID: req.DefaultPolicyID,
	})
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, profile)
}

type changePasswordRequest struct {
	OldPassword string `json:"old_password" binding:"required"`
	NewPassword string `json:"new_password" binding:"required"`
}

// ChangePassword PUT /api/v1/users/me/password：验旧改密，吊销其它会话的 refresh。
func (h *UserHandler) ChangePassword(c *gin.Context) {
	var req changePasswordRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	claims := CurrentClaims(c)
	familyID := ""
	if claims != nil {
		familyID = claims.SessionID
	}
	if err := h.auth.ChangePassword(c.Request.Context(), requestMeta(c), user.ID, familyID, req.OldPassword, req.NewPassword); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"changed": true})
}

// UploadAvatar POST /api/v1/users/me/avatar：上传客户端裁剪后的头像（multipart 字段 file）。
func (h *UserHandler) UploadAvatar(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAvatarUploadBytes+4096)
	fileHeader, err := c.FormFile("file")
	if err != nil {
		response.Fail(c, errs.New(errs.CodeInvalidParams, http.StatusBadRequest, "请上传头像文件（表单字段 file）"))
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		response.Fail(c, errs.New(errs.CodeInvalidParams, http.StatusBadRequest, "无法读取头像文件"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAvatarUploadBytes+1))
	if err != nil {
		response.Fail(c, errs.New(errs.CodeInvalidParams, http.StatusBadRequest, "读取头像文件失败"))
		return
	}
	if len(data) > maxAvatarUploadBytes {
		response.Fail(c, errs.New(errs.CodeInvalidParams, http.StatusBadRequest, "头像不能超过 2MB"))
		return
	}
	user := CurrentUser(c)
	profile, err := h.users.UpdateAvatar(c.Request.Context(), user.ID, requestMeta(c), data)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, profile)
}

// Avatar GET /api/v1/avatars/:id：公开读取头像图片（URL 带版本参数，可长期缓存）。
func (h *UserHandler) Avatar(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	path, contentType, err := h.users.AvatarFile(c.Request.Context(), id)
	if err != nil {
		response.Fail(c, err)
		return
	}
	c.Header("Content-Type", contentType)
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(path)
}

// Quota GET /api/v1/users/me/quota：配额与已用。
func (h *UserHandler) Quota(c *gin.Context) {
	user := CurrentUser(c)
	summary, err := h.users.Quota(c.Request.Context(), user.ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, summary)
}

// Sessions GET /api/v1/users/me/sessions：活跃会话列表。
func (h *UserHandler) Sessions(c *gin.Context) {
	user := CurrentUser(c)
	claims := CurrentClaims(c)
	familyID := ""
	if claims != nil {
		familyID = claims.SessionID
	}
	list, err := h.auth.ListSessions(c.Request.Context(), user.ID, familyID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"items": list})
}

// LoginHistory GET /api/v1/users/me/login-history：当前用户登录历史（时间 / IP / 位置 / UA / 结果）。
// 支持 page / page_size / success / time_from / time_to，始终限定为当前登录用户自己的记录。
func (h *UserHandler) LoginHistory(c *gin.Context) {
	q := service.LoginHistoryQuery{
		Page:     parseQueryInt(c, "page", 1),
		PageSize: parseQueryInt(c, "page_size", 20),
		Success:  parseOptionalBoolQuery(c, "success"),
	}
	if raw := strings.TrimSpace(c.Query("time_from")); raw != "" {
		t, err := service.ParseLogTime(raw)
		if err != nil {
			response.Fail(c, err)
			return
		}
		q.TimeFrom = t
	}
	if raw := strings.TrimSpace(c.Query("time_to")); raw != "" {
		t, err := service.ParseLogTime(raw)
		if err != nil {
			response.Fail(c, err)
			return
		}
		q.TimeTo = t
	}
	result, err := h.auth.ListLoginHistory(c.Request.Context(), CurrentUser(c).ID, q)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, result)
}

// DeleteSession DELETE /api/v1/users/me/sessions/:id：下线指定会话。
func (h *UserHandler) DeleteSession(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	user := CurrentUser(c)
	if err := h.auth.RevokeSession(c.Request.Context(), requestMeta(c), user.ID, id); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"revoked": true})
}

// ---------- 两步验证（TOTP） ----------

// Setup2FA POST /api/v1/users/me/2fa/setup：生成 TOTP 密钥（未启用，扫码后 enable 确认）。
func (h *UserHandler) Setup2FA(c *gin.Context) {
	user := CurrentUser(c)
	dto, err := h.auth.Setup2FA(c.Request.Context(), user.ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, dto)
}

type totpCodeRequest struct {
	Code string `json:"code" binding:"required"`
}

// Enable2FA POST /api/v1/users/me/2fa/enable：用当前验证码开启两步验证。
func (h *UserHandler) Enable2FA(c *gin.Context) {
	var req totpCodeRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	if err := h.auth.Enable2FA(c.Request.Context(), requestMeta(c), user.ID, req.Code); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"enabled": true})
}

type disable2FARequest struct {
	Password string `json:"password" binding:"required"`
}

// Disable2FA POST /api/v1/users/me/2fa/disable：验证账号密码后关闭两步验证。
func (h *UserHandler) Disable2FA(c *gin.Context) {
	var req disable2FARequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	if err := h.auth.Disable2FA(c.Request.Context(), requestMeta(c), user.ID, req.Password); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"enabled": false})
}

// ---------- 邮箱二次验证（邮箱验证码） ----------

// SendEmail2FACode POST /api/v1/users/me/2fa/email/send：向绑定邮箱发送开启确认码。
func (h *UserHandler) SendEmail2FACode(c *gin.Context) {
	user := CurrentUser(c)
	masked, err := h.auth.SendEnableEmail2FACode(c.Request.Context(), requestMeta(c), user.ID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"sent": true, "masked_email": masked})
}

// EnableEmail2FA POST /api/v1/users/me/2fa/email/enable：校验邮箱验证码后开启邮箱二次验证。
func (h *UserHandler) EnableEmail2FA(c *gin.Context) {
	var req totpCodeRequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	if err := h.auth.EnableEmail2FA(c.Request.Context(), requestMeta(c), user.ID, req.Code); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"enabled": true})
}

// DisableEmail2FA POST /api/v1/users/me/2fa/email/disable：验证账号密码后关闭邮箱二次验证。
func (h *UserHandler) DisableEmail2FA(c *gin.Context) {
	var req disable2FARequest
	if !bindJSON(c, &req) {
		return
	}
	user := CurrentUser(c)
	if err := h.auth.DisableEmail2FA(c.Request.Context(), requestMeta(c), user.ID, req.Password); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"enabled": false})
}
