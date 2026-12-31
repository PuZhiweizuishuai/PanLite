/**
 * Vditor 图标雪碧图加载（ant）。
 *
 * Vditor 初始化编辑器时（icon: 'ant'）会用同步 XHR 拉取 `${cdn}/dist/js/icons/ant.js`，
 * 再把脚本正文作为**内联** <script> 注入执行，由脚本内的
 * `document.body.insertAdjacentHTML('afterbegin', '<svg>…<symbol id="vditor-icon-*">…')`
 * 写入图标雪碧图。该内联脚本会被 CSP `script-src 'self'` 拦截，导致工具条 / 代码块 / 大纲等处的
 * <use xlink:href="#vditor-icon-*"> 全部空白。
 *
 * 这里改为以**外链脚本**方式加载同一个图标脚本（同源 /vditor 或线上 CDN 由 CSP 放行，
 * 不使用内联脚本），脚本本身负责写入雪碧图；加载成功后给 script 元素写入 Vditor 的幂等标记
 * `#vditorIconScript`，使 Vditor 的 addScriptSync / addScript 提前返回。
 * 注意：vditor.destroy() 会移除 #vditorIconScript 元素（此时雪碧图仍在 DOM 中），
 * 因此每次创建编辑器前都要调用本函数补回标记。
 */
const DEFAULT_CDN = '/vditor'
const MARKER_ID = 'vditorIconScript' // Vditor 内部幂等标记 ID（addScriptSync / destroy 使用）
const PROBE_SYMBOL_ID = 'vditor-icon-bold' // 雪碧图中必然存在的 symbol，用于判断是否已注入

let loading = null
let loadingCdn = ''

function hasSprite() {
  return Boolean(document.getElementById(PROBE_SYMBOL_ID))
}

function ensureMarker() {
  if (document.getElementById(MARKER_ID)) return
  const marker = document.createElement('span')
  marker.id = MARKER_ID
  marker.hidden = true
  marker.setAttribute('aria-hidden', 'true')
  document.body.appendChild(marker)
}

function loadIconScript(url) {
  return new Promise((resolve, reject) => {
    const script = document.createElement('script')
    script.src = url
    script.async = true
    script.onload = () => {
      script.id = MARKER_ID
      resolve(true)
    }
    script.onerror = () => {
      script.remove()
      reject(new Error(`无法加载 ${url}`))
    }
    document.head.appendChild(script)
  })
}

/**
 * 确保 Vditor 图标雪碧图与幂等标记已就绪（可重复调用；雪碧图只加载一次）。
 * @param {string} [cdn] Vditor 资源基础地址（本地 '/vditor' 或 CDN，如 https://unpkg.com/vditor@4.0.1）
 * @returns {Promise<boolean>} 雪碧图是否已成功注入（失败时返回 false，由调用方按原流程降级）
 */
export function ensureVditorIcons(cdn = DEFAULT_CDN) {
  const base =
    String(cdn || DEFAULT_CDN)
      .trim()
      .replace(/\/+$/, '') || DEFAULT_CDN
  if (hasSprite()) {
    ensureMarker()
    return Promise.resolve(true)
  }
  if (loading && loadingCdn === base) return loading
  loadingCdn = base
  loading = loadIconScript(`${base}/dist/js/icons/ant.js`)
    .then(() => true)
    .catch((err) => {
      // 允许下次重试；不写标记，保持与修复前一致的可观测降级行为
      loading = null
      console.warn('[vditor-icons] 图标脚本加载失败：', err)
      return false
    })
  return loading
}
