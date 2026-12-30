package server

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/webdav"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
	"panlite/internal/service"
)

const webDAVPrefix = "/webdav"

// webDAVHandler 提供标准 WebDAV 协议入口（golang.org/x/net/webdav），供 Windows 资源管理器 /
// macOS 访达 / RaiDrive / rclone 等第三方客户端挂载 PanLite 文件空间。
//
// 认证方式：Basic（用户名或邮箱 + 密码，兼容所有 WebDAV 客户端）或 Bearer access token。
// 权限：读取方法要求 file:read，写入方法要求 file:write（与网页端 RBAC 一致）。
type webDAVHandler struct {
	svcs   *service.Services
	logger *slog.Logger
	// locks 按用户隔离内存锁系统（不同用户的同名路径互不阻塞）。
	locks sync.Map // map[uint64]webdav.LockSystem
}

func newWebDAVHandler(svcs *service.Services, logger *slog.Logger) *webDAVHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &webDAVHandler{svcs: svcs, logger: logger}
}

// registerWebDAVRoutes 注册 WebDAV 支持的全部 HTTP 方法。
// 注意 Gin 的 Any 不包含 PROPFIND / MKCOL / COPY / MOVE / LOCK / UNLOCK，需显式逐个注册。
func registerWebDAVRoutes(engine *gin.Engine, h *webDAVHandler) {
	methods := []string{
		http.MethodOptions, http.MethodGet, http.MethodHead, http.MethodPost,
		http.MethodPut, http.MethodDelete,
		"PROPFIND", "PROPPATCH", "MKCOL", "COPY", "MOVE", "LOCK", "UNLOCK",
	}
	for _, method := range methods {
		engine.Handle(method, webDAVPrefix, h.ServeHTTP)
		engine.Handle(method, webDAVPrefix+"/*path", h.ServeHTTP)
	}
}

func (h *webDAVHandler) lockSystem(userID uint64) webdav.LockSystem {
	if v, ok := h.locks.Load(userID); ok {
		return v.(webdav.LockSystem)
	}
	ls := webdav.NewMemLS()
	actual, _ := h.locks.LoadOrStore(userID, ls)
	return actual.(webdav.LockSystem)
}

func (h *webDAVHandler) ServeHTTP(c *gin.Context) {
	r := c.Request
	meta := service.RequestMeta{IP: c.ClientIP(), UserAgent: r.UserAgent()}
	user, err := h.authenticate(r.Context(), meta, r.Header.Get("Authorization"))
	if err != nil {
		// 登录失败锁定 / 限流时附带 Retry-After，但对外统一 401 + Basic 质询（兼容各类 WebDAV 客户端）
		if appErr, ok := errs.As(err); ok && appErr.Code == errs.CodeLoginLocked {
			c.Header("Retry-After", "60")
		}
		c.Header("WWW-Authenticate", `Basic realm="PanLite WebDAV", charset="UTF-8"`)
		c.String(http.StatusUnauthorized, "Unauthorized")
		return
	}

	perm := "write"
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodOptions, "PROPFIND":
		perm = "read"
	}
	if ok, rerr := h.svcs.RBAC.Enforce(user.ID, "file", perm); rerr != nil {
		h.logger.Error("webdav 权限校验失败", "user_id", user.ID, "error", rerr)
		c.String(http.StatusInternalServerError, "Internal Server Error")
		return
	} else if !ok {
		c.String(http.StatusForbidden, "Forbidden")
		return
	}

	ctx := service.WithRequestMeta(r.Context(), meta)
	dav := &webdav.Handler{
		Prefix:     webDAVPrefix,
		FileSystem: h.svcs.Files.NewWebDAVFileSystem(user.ID),
		LockSystem: h.lockSystem(user.ID),
		Logger: func(req *http.Request, lerr error) {
			if lerr == nil {
				return
			}
			// 客户端常规探测（404 / 403 / 409 / 锁定冲突）不记告警，避免刷屏；异常错误记告警便于排查
			if os.IsNotExist(lerr) || errors.Is(lerr, os.ErrNotExist) || errors.Is(lerr, os.ErrPermission) ||
				errors.Is(lerr, os.ErrExist) || errors.Is(lerr, webdav.ErrLocked) {
				return
			}
			h.logger.Warn("webdav request error", "method", req.Method, "path", req.URL.Path, "user_id", user.ID, "error", lerr)
		},
	}
	dav.ServeHTTP(c.Writer, r.WithContext(ctx))
}

func (h *webDAVHandler) authenticate(ctx context.Context, meta service.RequestMeta, header string) (*model.User, error) {
	header = strings.TrimSpace(header)
	if len(header) > 7 && strings.EqualFold(header[:7], "Bearer ") {
		return h.authenticateBearer(ctx, strings.TrimSpace(header[7:]))
	}
	if len(header) > 6 && strings.EqualFold(header[:6], "Basic ") {
		payload, err := base64.StdEncoding.DecodeString(strings.TrimSpace(header[6:]))
		if err != nil {
			return nil, errs.ErrUnauthorized
		}
		login, password, ok := strings.Cut(string(payload), ":")
		if !ok {
			return nil, errs.ErrUnauthorized
		}
		user, err := h.svcs.Auth.VerifyWebDAVBasic(ctx, meta, login, password)
		if err != nil {
			if _, isBiz := errs.As(err); !isBiz {
				h.logger.Warn("webdav 认证失败", "error", err)
			}
			return nil, err
		}
		return user, nil
	}
	return nil, errs.ErrUnauthorized
}

func (h *webDAVHandler) authenticateBearer(ctx context.Context, token string) (*model.User, error) {
	if token == "" {
		return nil, errs.ErrUnauthorized
	}
	claims, err := h.svcs.Tokens.ParseAccessToken(token)
	if err != nil {
		return nil, errs.ErrUnauthorized
	}
	user, err := h.svcs.Store.Users.FindByID(ctx, claims.UserID)
	if err != nil {
		if repository.IsNotFound(err) {
			return nil, errs.ErrUnauthorized
		}
		return nil, err
	}
	if user.Status != model.UserStatusActive {
		return nil, errs.ErrAccountDisabled
	}
	if !user.WebDAVEnabled {
		return nil, errs.WithMessage(errs.ErrUnauthorized, "WebDAV 服务未开启")
	}
	return user, nil
}
