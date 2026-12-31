<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useUIStore } from '@/stores/ui'
import { prepareVditor } from '@/utils/vditorCdn'

/**
 * 文本文件在线编辑器（基于 Vditor，编辑模式固定为 sv 源码模式）：
 * - Markdown 文件：左侧源码 + 右侧实时预览，保留常用 Markdown 工具条；
 * - 普通文本 / 代码文件：隐藏预览面板，仅保留纯文本源码编辑区（等宽字体、撤销 / 重做）。
 * 通过 defineExpose 暴露 getValue() / isDirty()，由预览框头部「保存」按钮统一提交。
 */
const props = defineProps({
  /** 初始文件内容 */
  value: { type: String, default: '' },
  /** 预览类型：markdown | text */
  format: { type: String, default: 'text' },
  /** 代码语言（仅用于语义标识，不影响保存内容） */
  language: { type: String, default: 'plaintext' },
  /** 文件名（用于占位提示） */
  fileName: { type: String, default: '' },
})

const emit = defineEmits(['change', 'ready'])

const ui = useUIStore()
const host = ref(null)
let vditor = null
let disposed = false
let initSeq = 0
let initialValue = ''
let initialUsesCRLF = false

/** 仅用于比较是否修改：统一换行符并忽略 Vditor sv 模式固定补全的结尾换行。 */
function canonical(text) {
  return String(text ?? '')
    .replace(/\r\n/g, '\n')
    .replace(/\n$/, '')
}

function readRawValue() {
  if (!vditor) return initialValue
  try {
    return vditor.getValue() ?? ''
  } catch {
    return initialValue
  }
}

/**
 * Vditor sv 模式 getValue 会固定补一个结尾换行；若原文件本身不以换行结尾，
 * 保存时去掉这个补全换行，避免只改中间内容却在末尾凭空多出一行。
 */
function getValue() {
  let value = readRawValue()
  // 保留原文件换行风格：原文件使用 CRLF 时保存回 CRLF，否则统一为 LF
  if (initialUsesCRLF) {
    value = value.replace(/\r\n/g, '\n').replace(/\n/g, '\r\n')
  } else {
    value = value.replace(/\r\n/g, '\n')
  }
  const eol = initialUsesCRLF ? '\r\n' : '\n'
  if (!initialValue.endsWith('\n') && value.endsWith(eol)) {
    value = value.slice(0, -eol.length)
  }
  return value
}

function isDirty() {
  return canonical(readRawValue()) !== canonical(initialValue)
}

function destroy() {
  if (!vditor) return
  try {
    vditor.destroy()
  } catch {
    // 忽略销毁阶段异常（节点可能已被移除）
  }
  vditor = null
}

async function init() {
  if (!host.value) return
  const seq = ++initSeq
  disposed = false
  initialValue = props.value ?? ''
  initialUsesCRLF = initialValue.includes('\r\n')
  host.value.innerHTML = ''
  try {
    const mod = await import('vditor')
    await import('vditor/dist/index.css')
    // 按系统设置解析 Vditor 资源地址（本地 /vditor 或线上 CDN）并预载图标脚本
    const cdn = await prepareVditor()
    if (seq !== initSeq || disposed || !host.value) return
    const Vditor = mod.default || mod
    const dark = ui.theme === 'dark'
    const isMarkdown = props.format === 'markdown'
    vditor = new Vditor(host.value, {
      cdn,
      mode: 'sv',
      theme: dark ? 'dark' : 'classic',
      icon: 'ant',
      height: '100%',
      minHeight: 320,
      placeholder: isMarkdown ? '在此输入 Markdown 内容…' : '在此输入文本内容…',
      value: initialValue,
      // 不使用 localStorage 草稿缓存，避免与网盘文件真实内容不一致
      cache: { enable: false },
      counter: isMarkdown ? { enable: true } : { enable: false },
      toolbar: isMarkdown
        ? [
            'headings',
            'bold',
            'italic',
            'strike',
            '|',
            'list',
            'ordered-list',
            'check',
            '|',
            'quote',
            'code',
            'inline-code',
            'table',
            'link',
            '|',
            'undo',
            'redo',
          ]
        : ['undo', 'redo'],
      toolbarConfig: { pin: true },
      preview: {
        hljs: { enable: true, lineNumber: true, style: dark ? 'monokai' : 'github' },
        markdown: { sanitize: true },
      },
      input: () => {
        emit('change', isDirty())
      },
      after: () => {
        if (seq !== initSeq || disposed) return
        emit('change', false)
        emit('ready')
        try {
          vditor?.focus()
        } catch {
          // 忽略聚焦失败
        }
      },
    })
  } catch (err) {
    if (host.value && seq === initSeq && !disposed) {
      host.value.textContent = `编辑器加载失败：${err?.message || '未知错误'}`
    }
  }
}

watch(
  () => ui.theme,
  (theme) => {
    if (!vditor) return
    try {
      vditor.setTheme(theme === 'dark' ? 'dark' : 'classic')
    } catch {
      // 忽略主题切换失败
    }
  },
)

onMounted(init)
onBeforeUnmount(() => {
  disposed = true
  initSeq += 1
  destroy()
})

defineExpose({ getValue, isDirty, focus: () => vditor?.focus() })
</script>

<template>
  <div
    ref="host"
    class="text-file-editor-host h-full w-full"
    :class="{ 'is-plain': format !== 'markdown' }"
    :data-language="language"
    :data-file-name="fileName"
  ></div>
</template>

<style scoped>
.text-file-editor-host :deep(.vditor) {
  height: 100%;
  border: none;
  border-radius: 0;
}

.text-file-editor-host :deep(.vditor-toolbar) {
  border-bottom: 1px solid var(--color-base-200);
}

/* 普通文本 / 代码：隐藏 Markdown 预览面板，源码编辑区占满整个宽度 */
.text-file-editor-host.is-plain :deep(.vditor-preview) {
  display: none;
}

.text-file-editor-host.is-plain :deep(.vditor-sv) {
  padding: 12px 14px;
  font-family:
    ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, 'Liberation Mono', 'Courier New',
    monospace;
  font-size: 13px;
  line-height: 1.65;
  tab-size: 2;
}
</style>
