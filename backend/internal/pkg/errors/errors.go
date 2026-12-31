// Package errs 定义统一业务错误码与哨兵错误（docs/04 §2）。
// Handler / Service 返回 *Error，由统一响应层转换为 { code, message, request_id }。
package errs

import (
	"errors"
	"fmt"
	"net/http"
)

// 错误码区段（docs/04 §2）。
const (
	CodeOK = 0

	// 1000x 认证
	CodeUnauthorized      = 10001 // 未登录 / token 失效
	CodeWrongPassword     = 10002 // 密码错误
	CodeRefreshInvalid    = 10003 // refresh 失效
	CodeNeed2FA           = 10004 // 需要 2FA
	CodeAccountDisabled   = 10005 // 账号禁用
	CodeRegisterClosed    = 10006 // 当前不允许自助注册
	CodeInviteInvalid     = 10007 // 邀请码无效
	CodeLoginLocked       = 10008 // 登录失败次数过多，暂时锁定
	CodeEmailCodeInvalid  = 10009 // 邮箱验证码错误或已过期
	CodeMailNotConfigured = 10010 // 邮箱服务未开启
	CodeEmailNotBound     = 10011 // 账号未绑定邮箱
	CodeMailSendFailed    = 10012 // 邮件发送失败
	CodeEmailCodeCooldown = 10013 // 邮箱验证码发送过于频繁

	// 2000x 用户 / 配额
	CodeUserNotFound         = 20001 // 用户不存在
	CodeUsernameTaken        = 20002 // 用户名占用
	CodeQuotaExceeded        = 20003 // 配额不足
	CodeOldPasswordWrong     = 20004 // 旧密码错误
	CodeEmailTaken           = 20005 // 邮箱占用
	CodeRoleNotFound         = 20006 // 角色不存在
	CodeRoleBuiltin          = 20007 // 内置角色不可删除
	CodeRoleInUse            = 20008 // 角色仍被用户使用
	CodeRoleNameExists       = 20009 // 角色名称已存在
	CodeWebDAVDeviceNotFound = 20010 // WebDAV 设备凭据不存在或已吊销

	// 3000x 文件
	CodeFileNotFound    = 30001 // 不存在
	CodeNoPermission    = 30002 // 无权限
	CodeNameConflict    = 30003 // 同名冲突
	CodeInvalidTarget   = 30004 // 目标非法（移入自身子树等）
	CodeUnsupportedType = 30005 // 类型不支持
	CodeTagNotFound     = 30006 // 标签不存在
	CodeTagNameExists   = 30007 // 标签名称已存在

	// 4000x 上传
	CodeUploadSessionExpired = 40001 // 会话过期
	CodePartChecksumFailed   = 40002 // 分片校验失败
	CodeFileTooLarge         = 40003 // 超出单文件上限
	CodeInstantMiss          = 40004 // 秒传未命中
	CodeMergeFailed          = 40005 // 合并失败

	// 5000x 分享
	CodeShareNotFound     = 50001 // 不存在 / 已取消
	CodeShareExpired      = 50002 // 已过期
	CodeShareWrongPass    = 50003 // 密码错误
	CodeShareLimitReached = 50004 // 超出下载次数
	CodeShareNoDownload   = 50005 // 无下载权限
	CodeShareDirectOff    = 50006 // 直链分享未开启

	// 6000x 便签
	CodeNoteNotFound      = 60001 // 不存在
	CodeNoteContentTooBig = 60002 // 内容过大

	// 7000x 隐私空间
	CodePrivacyLocked        = 70001 // 未解锁
	CodePrivacyWrongPassword = 70002 // 密码错误
	CodePrivacyCooldown      = 70003 // 已锁定（冷却）
	CodePrivacyTokenExpired  = 70004 // 解锁令牌过期

	// 8000x 存储
	CodePolicyNotFound     = 80001 // 策略不存在
	CodeDriverUnavailable  = 80002 // 驱动不可用
	CodeStorageUnreachable = 80003 // 连通性失败
	CodePolicyDisabled     = 80004 // 策略停用
	CodeStorageFull        = 80005 // 所有存储池均已满 / 空间不足

	// 8100x 离线下载
	CodeOfflineDisabled          = 81001 // 离线下载未开启
	CodeOfflineNotConfigured     = 81002 // 未配置可用下载器
	CodeOfflineDownloaderError   = 81003 // 下载器请求失败
	CodeOfflineSourceUnsupported = 81004 // 当前下载器不支持该来源类型
	CodeOfflineSourceInvalid     = 81005 // 下载来源非法（磁力链 / URL / 种子文件）

	// 9100x 即时聊天
	CodeChatDisabled      = 91001 // 聊天功能未开启
	CodeChatNotFound      = 91002 // 会话或消息不存在
	CodeChatNotMember     = 91003 // 非会话成员
	CodeChatTicketInvalid = 91004 // WS ticket 无效 / 过期 / 已使用
	CodeChatMessageTooBig = 91005 // 消息内容过大
	CodeChatRateLimited   = 91006 // 消息发送过于频繁
	CodeChatTargetInvalid = 91007 // 目标用户非法 / 会话成员不合法

	// 9000x 系统
	CodeInvalidParams = 90001 // 参数校验失败
	CodeRateLimited   = 90002 // 限流
	CodeInternal      = 90003 // 内部错误
)

// Error 是带业务码与 HTTP 状态码的错误类型。
type Error struct {
	Code       int    // 业务错误码（docs/04 §2）
	HTTPStatus int    // 对应 HTTP 状态码
	Message    string // 可安全返回给调用方的提示
	RetryAfter int    // 建议重试等待秒数（>0 时由响应层写入 Retry-After 头）
	Err        error  // 内部原因（仅记录日志，不返回给调用方）
}

// Error 实现 error 接口，包含内部原因用于日志排查。
func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s (code=%d): %v", e.Message, e.Code, e.Err)
	}
	return fmt.Sprintf("%s (code=%d)", e.Message, e.Code)
}

// Unwrap 支持 errors.Is / errors.As 链式判断。
func (e *Error) Unwrap() error { return e.Err }

// New 创建业务错误。
func New(code, httpStatus int, message string) *Error {
	return &Error{Code: code, HTTPStatus: httpStatus, Message: message}
}

// Wrap 创建带内部原因的业务错误。
func Wrap(code, httpStatus int, message string, cause error) *Error {
	return &Error{Code: code, HTTPStatus: httpStatus, Message: message, Err: cause}
}

// WithMessage 克隆错误并替换对外提示文案（保留 RetryAfter / 内部原因）。
func WithMessage(base *Error, message string) *Error {
	return &Error{Code: base.Code, HTTPStatus: base.HTTPStatus, Message: message, RetryAfter: base.RetryAfter, Err: base.Err}
}

// 通用哨兵错误（按 docs/04 §2 错误码表）。
var (
	ErrUnauthorized      = New(CodeUnauthorized, http.StatusUnauthorized, "未登录或登录已失效")
	ErrWrongPassword     = New(CodeWrongPassword, http.StatusBadRequest, "用户名或密码错误")
	ErrRefreshInvalid    = New(CodeRefreshInvalid, http.StatusUnauthorized, "登录已失效，请重新登录")
	ErrNeed2FA           = New(CodeNeed2FA, http.StatusUnauthorized, "需要两步验证码")
	ErrTOTPInvalid       = New(CodeNeed2FA, http.StatusUnauthorized, "两步验证码错误或已过期")
	ErrAccountDisabled   = New(CodeAccountDisabled, http.StatusForbidden, "账号已被禁用")
	ErrRegisterClosed    = New(CodeRegisterClosed, http.StatusForbidden, "当前未开放自助注册")
	ErrInviteInvalid     = New(CodeInviteInvalid, http.StatusBadRequest, "邀请码无效")
	ErrLoginLocked       = New(CodeLoginLocked, http.StatusTooManyRequests, "登录失败次数过多，请稍后再试")
	ErrEmailCodeInvalid  = New(CodeEmailCodeInvalid, http.StatusBadRequest, "验证码错误或已过期")
	ErrMailNotConfigured = New(CodeMailNotConfigured, http.StatusBadRequest, "邮箱服务未开启，请联系管理员")
	ErrEmailNotBound     = New(CodeEmailNotBound, http.StatusBadRequest, "账号未绑定邮箱，请先在个人资料中绑定邮箱")
	ErrMailSendFailed    = New(CodeMailSendFailed, http.StatusBadGateway, "邮件发送失败，请稍后重试")
	ErrEmailCodeCooldown = New(CodeEmailCodeCooldown, http.StatusTooManyRequests, "验证码发送过于频繁，请稍后再试")

	ErrUserNotFound         = New(CodeUserNotFound, http.StatusNotFound, "用户不存在")
	ErrUsernameTaken        = New(CodeUsernameTaken, http.StatusConflict, "用户名已被占用")
	ErrQuotaExceeded        = New(CodeQuotaExceeded, http.StatusBadRequest, "存储配额不足")
	ErrOldPasswordWrong     = New(CodeOldPasswordWrong, http.StatusBadRequest, "旧密码错误")
	ErrEmailTaken           = New(CodeEmailTaken, http.StatusConflict, "邮箱已被占用")
	ErrRoleNotFound         = New(CodeRoleNotFound, http.StatusNotFound, "角色不存在")
	ErrRoleBuiltin          = New(CodeRoleBuiltin, http.StatusBadRequest, "内置角色不可删除")
	ErrRoleInUse            = New(CodeRoleInUse, http.StatusConflict, "角色仍被用户使用，无法删除")
	ErrRoleNameExists       = New(CodeRoleNameExists, http.StatusConflict, "角色名称已存在")
	ErrWebDAVDeviceNotFound = New(CodeWebDAVDeviceNotFound, http.StatusNotFound, "WebDAV 设备不存在或已吊销")

	ErrFileNotFound    = New(CodeFileNotFound, http.StatusNotFound, "文件不存在")
	ErrNoPermission    = New(CodeNoPermission, http.StatusForbidden, "无权限执行该操作")
	ErrNameConflict    = New(CodeNameConflict, http.StatusConflict, "同名文件或文件夹已存在")
	ErrInvalidTarget   = New(CodeInvalidTarget, http.StatusBadRequest, "目标位置非法")
	ErrUnsupportedType = New(CodeUnsupportedType, http.StatusBadRequest, "不支持的文件类型")
	ErrTagNotFound     = New(CodeTagNotFound, http.StatusNotFound, "标签不存在")
	ErrTagNameExists   = New(CodeTagNameExists, http.StatusConflict, "同名标签已存在")

	ErrUploadSessionExpired = New(CodeUploadSessionExpired, http.StatusNotFound, "上传会话不存在或已过期")
	ErrPartChecksumFailed   = New(CodePartChecksumFailed, http.StatusBadRequest, "分片校验失败")
	ErrFileTooLarge         = New(CodeFileTooLarge, http.StatusRequestEntityTooLarge, "文件超出单文件大小上限")
	ErrInstantMiss          = New(CodeInstantMiss, http.StatusNotFound, "秒传未命中")
	ErrMergeFailed          = New(CodeMergeFailed, http.StatusInternalServerError, "分片合并失败")

	ErrShareNotFound     = New(CodeShareNotFound, http.StatusNotFound, "分享不存在或已取消")
	ErrShareExpired      = New(CodeShareExpired, http.StatusGone, "分享已过期")
	ErrShareWrongPass    = New(CodeShareWrongPass, http.StatusForbidden, "分享密码错误")
	ErrShareLimitReached = New(CodeShareLimitReached, http.StatusForbidden, "分享下载次数已达上限")
	ErrShareNoDownload   = New(CodeShareNoDownload, http.StatusForbidden, "该分享不允许下载")
	ErrShareDirectOff    = New(CodeShareDirectOff, http.StatusForbidden, "直链分享未开启，请联系管理员")

	ErrNoteNotFound      = New(CodeNoteNotFound, http.StatusNotFound, "便签不存在")
	ErrNoteContentTooBig = New(CodeNoteContentTooBig, http.StatusRequestEntityTooLarge, "便签内容过大")

	ErrPrivacyLocked        = New(CodePrivacyLocked, http.StatusForbidden, "隐私空间未解锁")
	ErrPrivacyWrongPassword = New(CodePrivacyWrongPassword, http.StatusForbidden, "隐私密码错误")
	ErrPrivacyCooldown      = New(CodePrivacyCooldown, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
	ErrPrivacyTokenExpired  = New(CodePrivacyTokenExpired, http.StatusForbidden, "隐私解锁已过期，请重新解锁")

	ErrPolicyNotFound     = New(CodePolicyNotFound, http.StatusNotFound, "存储策略不存在")
	ErrDriverUnavailable  = New(CodeDriverUnavailable, http.StatusServiceUnavailable, "存储驱动不可用")
	ErrStorageUnreachable = New(CodeStorageUnreachable, http.StatusBadGateway, "存储连通性检查失败")
	ErrPolicyDisabled     = New(CodePolicyDisabled, http.StatusBadRequest, "存储策略已停用")
	ErrStorageFull        = New(CodeStorageFull, http.StatusInsufficientStorage, "存储空间不足，所有存储池均已满")

	ErrOfflineDisabled          = New(CodeOfflineDisabled, http.StatusForbidden, "离线下载未开启，请联系管理员")
	ErrOfflineNotConfigured     = New(CodeOfflineNotConfigured, http.StatusBadRequest, "离线下载尚未配置可用下载器，请联系管理员")
	ErrOfflineDownloaderError   = New(CodeOfflineDownloaderError, http.StatusBadGateway, "下载器请求失败")
	ErrOfflineSourceUnsupported = New(CodeOfflineSourceUnsupported, http.StatusBadRequest, "当前下载器不支持该下载来源类型")
	ErrOfflineSourceInvalid     = New(CodeOfflineSourceInvalid, http.StatusBadRequest, "下载来源格式不正确")

	ErrChatDisabled      = New(CodeChatDisabled, http.StatusForbidden, "聊天功能未开启")
	ErrChatNotFound      = New(CodeChatNotFound, http.StatusNotFound, "会话或消息不存在")
	ErrChatNotMember     = New(CodeChatNotMember, http.StatusForbidden, "您不是该会话成员")
	ErrChatTicketInvalid = New(CodeChatTicketInvalid, http.StatusUnauthorized, "聊天连接凭据无效或已过期")
	ErrChatMessageTooBig = New(CodeChatMessageTooBig, http.StatusRequestEntityTooLarge, "消息内容过长")
	ErrChatRateLimited   = New(CodeChatRateLimited, http.StatusTooManyRequests, "消息发送过于频繁，请稍后再试")
	ErrChatTargetInvalid = New(CodeChatTargetInvalid, http.StatusBadRequest, "目标用户不合法")

	ErrInvalidParams    = New(CodeInvalidParams, http.StatusBadRequest, "参数校验失败")
	ErrRateLimited      = New(CodeRateLimited, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
	ErrInternal         = New(CodeInternal, http.StatusInternalServerError, "内部错误")
	ErrRouteNotFound    = New(CodeInvalidParams, http.StatusNotFound, "接口不存在")
	ErrResourceNotFound = New(CodeInvalidParams, http.StatusNotFound, "资源不存在")
)

// As 判断 err 是否为业务错误并提取。
func As(err error) (*Error, bool) {
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr, true
	}
	return nil, false
}
