import { fetchSystemInfo } from '@/api/system'
import { ensureVditorIcons } from './vditorIcons'

/**
 * Vditor 运行时资源加载模式（动态切换，由系统设置 site.vditor_cdn 控制，公开接口 /system/info 下发）：
 * - 本地自托管：cdn = '/vditor'（随前端构建产物同域分发，内网 / 离线可用）；
 * - 线上 CDN：cdn = 'https://unpkg.com/vditor@<version>'（版本号由 vite.config.js 从 node_modules/vditor 注入，
 *   与随包内置的 Vditor JS 版本保持一致；服务端 CSP 会自动放行该 CDN 源）。
 * 说明：`vditor` 库本体（index.js / index.css）由 Vite 打包在前端产物中，此处的 cdn 与 Vditor 的
 * `cdn` 选项一致，控制其运行时按需加载的 lute / 高亮 / 图标 / 主题 / i18n 等 dist 资源。
 */
export const LOCAL_VDITOR_CDN = '/vditor'
export const VDITOR_VERSION = __VDITOR_VERSION__
export const UNPKG_VDITOR_CDN = `https://unpkg.com/vditor@${VDITOR_VERSION}`

let currentCdn = LOCAL_VDITOR_CDN
let loadPromise = null

/**
 * 规范化 Vditor 资源地址：仅接受站内路径（单个 / 开头）或 http(s):// 地址，其余回退本地自托管。
 * @param {string} value
 * @returns {string}
 */
export function normalizeVditorCdn(value) {
  const raw = String(value ?? '')
    .trim()
    .replace(/\/+$/, '')
  if (!raw) return LOCAL_VDITOR_CDN
  if (raw.startsWith('/')) {
    return raw.startsWith('//') ? LOCAL_VDITOR_CDN : raw
  }
  try {
    const url = new URL(raw)
    if ((url.protocol === 'https:' || url.protocol === 'http:') && url.host) {
      // unpkg 官方地址视为「unpkg 公共 CDN」预设：始终跟随当前内置 Vditor 版本，
      // 避免升级 vditor 后数据库里仍保存旧版本号（如 vditor@3.11.3）导致 CDN 资源与核心版本不一致。
      if (
        url.protocol === 'https:' &&
        url.host === 'unpkg.com' &&
        url.pathname.startsWith('/vditor@')
      ) {
        return UNPKG_VDITOR_CDN
      }
      return `${url.origin}${url.pathname.replace(/\/+$/, '')}`
    }
  } catch {
    // 非法 URL 回退本地
  }
  return LOCAL_VDITOR_CDN
}

/** 当前生效的 Vditor 资源基础地址（默认本地 '/vditor'）。 */
export function getVditorCdn() {
  return currentCdn
}

/** 设置当前生效的 Vditor 资源地址（管理后台保存设置后也会调用以立即生效）。 */
export function setVditorCdn(value) {
  currentCdn = normalizeVditorCdn(value)
  return currentCdn
}

/**
 * 从公开系统信息接口读取当前生效的 Vditor 资源地址（每页只请求一次；失败回退本地自托管）。
 * @param {{ force?: boolean }} [options]
 * @returns {Promise<string>}
 */
export function loadVditorCdn({ force = false } = {}) {
  if (force) loadPromise = null
  if (!loadPromise) {
    loadPromise = fetchSystemInfo()
      .then((info) => setVditorCdn(info?.vditor_cdn))
      .catch(() => {
        // 失败不清空 currentCdn，下次编辑 / 预览时重试
        loadPromise = null
        return currentCdn
      })
  }
  return loadPromise
}

/**
 * 创建 / 预览 Vditor 前的统一准备：确定 CDN 模式并预载图标脚本，返回 cdn。
 * @returns {Promise<string>}
 */
export async function prepareVditor() {
  await loadVditorCdn()
  const cdn = getVditorCdn()
  await ensureVditorIcons(cdn)
  return cdn
}
