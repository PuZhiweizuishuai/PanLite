<script setup>
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useUIStore } from '@/stores/ui'
import { prepareVditor } from '@/utils/vditorCdn'

/**
 * Vditor 只读渲染（docs/05 §6）：
 * - Markdown：富文本渲染；
 * - 代码 / 文本：按语言包成围栏代码块（语法高亮 + 行号）；
 * - Vditor 资源加载地址按系统设置动态切换（本地 /vditor 或线上 CDN），JS 动态懒加载；
 *   markdown.sanitize 剥离危险 HTML。
 */
const props = defineProps({
  content: { type: String, default: '' },
  format: { type: String, default: 'markdown' }, // markdown | code
  language: { type: String, default: 'plaintext' },
})

const ui = useUIStore()
const el = ref(null)
let disposed = false

function longestBacktickRun(text) {
  let max = 0
  const matches = String(text).match(/`+/g) || []
  matches.forEach((run) => {
    if (run.length > max) max = run.length
  })
  return max
}

function buildMarkdown() {
  if (props.format === 'markdown') return props.content || ''
  const fenceLen = Math.max(3, longestBacktickRun(props.content) + 1)
  const fence = '`'.repeat(fenceLen)
  const body = props.content.endsWith('\n') ? props.content : `${props.content}\n`
  return `${fence}${props.language || 'plaintext'}\n${body}${fence}`
}

async function render() {
  if (!el.value) return
  el.value.innerHTML = ''
  if (!props.content) {
    el.value.innerHTML = '<p class="text-sm text-base-content/50">（空文件）</p>'
    return
  }
  try {
    const mod = await import('vditor')
    await import('vditor/dist/index.css')
    // 按系统设置解析 Vditor 资源地址（本地 /vditor 或线上 CDN）并预载图标脚本
    const cdn = await prepareVditor()
    if (disposed) return
    const Vditor = mod.default || mod
    const dark = ui.theme === 'dark'
    await Vditor.preview(el.value, buildMarkdown(), {
      cdn,
      mode: dark ? 'dark' : 'light',
      hljs: { enable: true, lineNumber: true, style: dark ? 'monokai' : 'github' },
      markdown: { sanitize: true },
      anchor: 0,
    })
  } catch (err) {
    if (el.value) {
      el.value.textContent = `渲染失败：${err?.message || '未知错误'}`
    }
  }
}

onMounted(render)
watch(
  () => [props.content, props.format, props.language, ui.theme],
  () => nextTick(render),
)
onBeforeUnmount(() => {
  disposed = true
})
</script>

<template>
  <div ref="el" class="vditor-preview-host w-full max-w-none text-sm"></div>
</template>

<style scoped>
/* 宿主元素在运行时会被 Vditor.preview 添加 .vditor-reset 类；用复合选择器覆盖其
   height:100% / overflow:auto，让内容自然撑开、滚动统一交给外部预览容器。 */
.vditor-preview-host.vditor-reset {
  max-width: none;
  min-height: 0;
  height: auto;
  padding: 0;
  overflow: visible;
  font-size: 14px;
  background-color: transparent;
  color: inherit;
}
</style>
