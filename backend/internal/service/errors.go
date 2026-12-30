package service

import (
	"errors"
	"net/http"

	errs "panlite/internal/pkg/errors"
)

var (
	// errNoStoragePolicy 表示系统尚未配置任何可用的存储策略（正常由 Bootstrap 保证）。
	errNoStoragePolicy = errors.New("未配置可用的存储策略")
)

// validationError 返回参数校验失败错误（code 90001 / HTTP 400），message 可直接展示给用户。
func validationError(message string) error {
	return errs.New(errs.CodeInvalidParams, http.StatusBadRequest, message)
}

// conflictError 返回冲突错误（HTTP 409）。
func conflictError(code int, message string) error {
	return errs.New(code, http.StatusConflict, message)
}

// forbiddenError 返回权限不足错误（HTTP 403）。
func forbiddenError(message string) error {
	return errs.New(errs.CodeNoPermission, http.StatusForbidden, message)
}
