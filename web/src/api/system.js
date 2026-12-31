import { http } from './http'

/**
 * 系统健康检查（后端同时暴露 GET /healthz 与 GET /api/v1/healthz）。
 * @returns {Promise<{ status: string, db: string, version: string, time: string, uptime_seconds: number }>}
 */
export function fetchHealth() {
  return http.get('/healthz')
}

/**
 * 公开系统信息（登录 / 注册页展示站点名、注册模式与密码策略；前端据此动态选择 Vditor 资源加载地址）。
 * @returns {Promise<{ site_name: string, site_logo: string, vditor_cdn: string, version: string, register_mode: string, invite_required: boolean, password_min_length: number, mail_enabled: boolean }>}
 */
export function fetchSystemInfo() {
  return http.get('/system/info', { skipAuth: true })
}
