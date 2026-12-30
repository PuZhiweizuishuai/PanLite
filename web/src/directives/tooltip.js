/**
 * v-tooltip：图标按钮悬浮提示（对标 Nextcloud 顶栏图标提示）。
 * - 值：字符串文本，或 `{ text, placement }`；placement 支持 top / bottom / left / right（默认 bottom），
 *   也可用指令参数 `v-tooltip:right="'文本'"` 指定；空值表示不启用。
 * - 单一共享浮层挂到 body 并用 fixed 定位，避免被 overflow 容器（顶栏 / 侧栏 / 表格）裁剪。
 * - 鼠标悬停、键盘聚焦（:focus-visible）显示；移出、失焦、Esc、页面滚动与窗口缩放时隐藏。
 * - 显示期间给宿主补 `aria-describedby`，并移除原生 `title`（作为兜底文案），避免出现双重提示。
 */
const GAP = 8
const SHOW_DELAY = 120
const TIP_ID = 'panlite-tooltip'

/** @type {HTMLDivElement | null} */
let tip = null
/** @type {ReturnType<typeof setTimeout> | 0} */
let showTimer = 0
/** @type {HTMLElement | null} */
let activeEl = null
let globalBound = false

function ensureTip() {
  if (tip) return tip
  tip = document.createElement('div')
  tip.id = TIP_ID
  tip.className = 'panlite-tooltip'
  tip.setAttribute('role', 'tooltip')
  document.body.appendChild(tip)
  if (!globalBound) {
    globalBound = true
    window.addEventListener('scroll', hide, true)
    window.addEventListener('resize', hide)
    window.addEventListener('keydown', onKeydown, true)
  }
  return tip
}

function onKeydown(e) {
  if (e.key === 'Escape') hide()
}

function place(el, placement) {
  const node = ensureTip()
  const rect = el.getBoundingClientRect()
  const { width, height } = node.getBoundingClientRect()
  let top = 0
  let left = 0
  switch (placement) {
    case 'top':
      top = rect.top - height - GAP
      left = rect.left + rect.width / 2 - width / 2
      break
    case 'left':
      top = rect.top + rect.height / 2 - height / 2
      left = rect.left - width - GAP
      break
    case 'right':
      top = rect.top + rect.height / 2 - height / 2
      left = rect.right + GAP
      break
    default:
      top = rect.bottom + GAP
      left = rect.left + rect.width / 2 - width / 2
  }
  // 夹紧到视口内，避免贴边被裁
  left = Math.max(GAP, Math.min(left, window.innerWidth - width - GAP))
  top = Math.max(GAP, Math.min(top, window.innerHeight - height - GAP))
  node.style.transform = `translate3d(${Math.round(left)}px, ${Math.round(top)}px, 0)`
}

function show(el, text, placement) {
  if (!text) return
  const node = ensureTip()
  node.textContent = text
  node.classList.add('is-visible')
  place(el, placement)
  if (activeEl && activeEl !== el) activeEl.removeAttribute('aria-describedby')
  activeEl = el
  el.setAttribute('aria-describedby', TIP_ID)
}

function hide() {
  clearTimeout(showTimer)
  if (tip) tip.classList.remove('is-visible')
  if (activeEl) activeEl.removeAttribute('aria-describedby')
  activeEl = null
}

function parse(value, arg) {
  if (!value) return null
  if (typeof value === 'string') return { text: value, placement: arg || 'bottom' }
  if (typeof value === 'object' && value.text) {
    return { text: String(value.text), placement: value.placement || arg || 'bottom' }
  }
  return null
}

/** @type {WeakMap<HTMLElement, any>} */
const states = new WeakMap()

function sync(el, binding) {
  const entry = states.get(el)
  if (!entry) return
  const parsed = parse(binding.value, binding.arg)
  entry.text = parsed?.text || entry.nativeTitle || ''
  entry.placement = parsed?.placement || 'bottom'
}

export const tooltip = {
  mounted(el, binding) {
    const nativeTitle = el.getAttribute('title')
    if (nativeTitle !== null) el.removeAttribute('title')
    const entry = {
      nativeTitle,
      text: '',
      placement: 'bottom',
      onEnter: () => {
        clearTimeout(showTimer)
        showTimer = setTimeout(() => {
          if (states.get(el) !== entry) return
          show(el, entry.text, entry.placement)
        }, SHOW_DELAY)
      },
      onLeave: () => hide(),
      onFocus: () => {
        if (!el.matches(':focus-visible')) return
        clearTimeout(showTimer)
        show(el, entry.text, entry.placement)
      },
    }
    states.set(el, entry)
    el.addEventListener('pointerenter', entry.onEnter)
    el.addEventListener('pointerleave', entry.onLeave)
    el.addEventListener('focus', entry.onFocus)
    el.addEventListener('blur', entry.onLeave)
    sync(el, binding)
  },
  updated(el, binding) {
    sync(el, binding)
    const entry = states.get(el)
    if (!entry || activeEl !== el) return
    if (entry.text) show(el, entry.text, entry.placement)
    else hide()
  },
  unmounted(el) {
    const entry = states.get(el)
    if (!entry) return
    el.removeEventListener('pointerenter', entry.onEnter)
    el.removeEventListener('pointerleave', entry.onLeave)
    el.removeEventListener('focus', entry.onFocus)
    el.removeEventListener('blur', entry.onLeave)
    states.delete(el)
    if (activeEl === el) hide()
  },
}
