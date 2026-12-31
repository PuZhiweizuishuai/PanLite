<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import Icon from '@/components/common/Icon.vue'
import FileIcon from '@/components/common/FileIcon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import NoteFilePicker from '@/components/note/NoteFilePicker.vue'
import PreviewModal from '@/components/preview/PreviewModal.vue'
import { createNoteFileRefs, exportNote, listNoteFileRefs, uploadNoteAttachment } from '@/api/notes'
import { downloadFile, triggerBlobDownload } from '@/api/files'
import { useNoteStore } from '@/stores/notes'
import { useTagsStore } from '@/stores/tags'
import { useToastStore } from '@/stores/toast'
import { useUIStore } from '@/stores/ui'
import { formatBytes, formatDateTime } from '@/utils/format'
import { extractNoteFileIds, mergeNoteFileRefs } from '@/utils/noteFiles'
import { prepareVditor } from '@/utils/vditorCdn'

/**
 * 便签编辑器（docs/05 §5）：Vditor 即时渲染 + 1.5s 防抖自动保存 + 本地草稿兜底 + 附件上传 + 引入网盘文件 + 导出。
 * - 自动保存仅提交 content；标题 / 颜色 / 置顶 / 标签按字段部分更新；
 * - 未保存内容同步写入 localStorage 草稿，刷新 / 断网后可恢复；
 * - 附件经 POST /notes/attachments 上传，插入后端返回的 Markdown 片段（图片为 ![]()，其它为 []()）；
 * - 参考 Nextcloud：编辑器工具条 / 操作条提供「引入文件」入口，打开网盘文件选择器（浏览 / 搜索 / 多选），
 *   经 POST /notes/file-refs 生成稳定签名 Markdown（图片内联、其它文件为下载链接）并插入光标处；
 *   编辑区底部「引用文件」栏按引用顺序展示文件卡片，支持在线预览与下载。
 */
const props = defineProps({
  note: { type: Object, required: true },
})

const emit = defineEmits(['back'])
const store = useNoteStore()
const tagsStore = useTagsStore()
const toast = useToastStore()
const ui = useUIStore()

const editorEl = ref(null)
let vditor = null
let ready = false
let disposed = false
let initSeq = 0

const title = ref(props.note.title || '')
const dirty = ref(false)
const uploading = ref(false)
const exportBusy = ref('')
const colorOpen = ref(false)
const tagOpen = ref(false)
const draftInfo = ref(null) // { title, content, savedAt }
const deleteConfirm = ref({ open: false, loading: false })

const noteId = computed(() => props.note.id)
const contentMaxBytes = 2 * 1024 * 1024
const draftKey = computed(() => `panlite-note-draft:${noteId.value}`)

const COLORS = [
  { value: '', label: '默认' },
  { value: '#fff3bf', label: '琥珀' },
  { value: '#ffe8cc', label: '橙色' },
  { value: '#ffd8d8', label: '红色' },
  { value: '#ffe0f0', label: '粉色' },
  { value: '#e5dbff', label: '紫色' },
  { value: '#d0ebff', label: '蓝色' },
  { value: '#d3f9d8', label: '绿色' },
  { value: '#e3fafc', label: '青色' },
  { value: '#f1f3f5', label: '灰色' },
]

const noteTags = computed(() => props.note.tags || [])
const availableTags = computed(() => tagsStore.items || [])

const saveLabel = computed(() => {
  if (store.saveStatus === 'saving' || (dirty.value && store.saveStatus !== 'error')) {
    return store.saveStatus === 'saving' ? '保存中…' : '编辑中…'
  }
  if (store.saveStatus === 'error') return '保存失败'
  if (store.lastSavedAt) {
    const d = store.lastSavedAt
    const hh = String(d.getHours()).padStart(2, '0')
    const mm = String(d.getMinutes()).padStart(2, '0')
    return `已保存 ${hh}:${mm}`
  }
  return '已保存'
})

// ---------- 草稿 ----------
function writeDraft(content, t) {
  try {
    localStorage.setItem(
      draftKey.value,
      JSON.stringify({ title: t ?? title.value, content, savedAt: Date.now() }),
    )
  } catch {
    // 存储满 / 隐私模式忽略
  }
}

function clearDraft() {
  try {
    localStorage.removeItem(draftKey.value)
  } catch {
    // ignore
  }
}

function readDraft(id) {
  try {
    const raw = localStorage.getItem(`panlite-note-draft:${id}`)
    if (!raw) return null
    const d = JSON.parse(raw)
    return d && typeof d.content === 'string' ? d : null
  } catch {
    return null
  }
}

function applyDraft() {
  if (!draftInfo.value) return
  const d = draftInfo.value
  title.value = d.title || ''
  if (vditor) vditor.setValue(d.content || '')
  syncContentRefs(d.content || '')
  dirty.value = true
  draftInfo.value = null
  scheduleSave(50)
}

function discardDraft() {
  draftInfo.value = null
  clearDraft()
}

// ---------- 保存 ----------
let saveTimer = null

function scheduleSave(delay = 1500) {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = setTimeout(() => {
    saveTimer = null
    saveNow()
  }, delay)
}

async function saveNow() {
  if (!vditor || !ready) return true
  if (saveTimer) {
    clearTimeout(saveTimer)
    saveTimer = null
  }
  const content = vditor.getValue()
  if (new TextEncoder().encode(content).length > contentMaxBytes) {
    store.saveStatus = 'error'
    store.saveError = '便签内容超过 2 MiB 上限，请精简后再保存'
    return false
  }
  dirty.value = false
  const ok = await store.saveCurrent({ content })
  if (ok && store.saveStatus === 'saved') {
    clearDraft()
  } else {
    dirty.value = true
  }
  return ok
}

function onInput(value) {
  if (!ready || !vditor) return
  dirty.value = true
  syncContentRefs(value)
  writeDraft(value, title.value)
  if (store.saveStatus === 'error') store.saveStatus = 'saving'
  scheduleSave(1500)
}

async function retrySave() {
  await store.retrySave()
  const ok = await saveNow()
  if (ok) toast.success('已恢复保存')
}

/** 供父组件切换便签前同步落盘（清防抖、提交标题与正文）。 */
async function flushNow() {
  await commitTitle()
  return saveNow()
}

// ---------- 标题 / 属性 ----------
let titleTimer = null

function onTitleInput() {
  if (title.value.length > 255) title.value = title.value.slice(0, 255)
  dirty.value = true
  if (vditor) writeDraft(vditor.getValue(), title.value)
  if (titleTimer) clearTimeout(titleTimer)
  titleTimer = setTimeout(() => {
    titleTimer = null
    store.saveCurrent({ title: title.value.trim() })
  }, 600)
}

async function commitTitle() {
  if (titleTimer) {
    clearTimeout(titleTimer)
    titleTimer = null
  }
  const normalized = title.value.trim()
  if (normalized === (props.note.title || '')) return
  title.value = normalized
  await store.saveCurrent({ title: normalized })
}

async function togglePin() {
  await store.saveCurrent({ pinned: !props.note.pinned })
}

async function setColor(color) {
  colorOpen.value = false
  await store.saveCurrent({ color })
}

function toggleTag(tagId) {
  const ids = noteTags.value.map((t) => t.id)
  const idx = ids.indexOf(tagId)
  if (idx >= 0) ids.splice(idx, 1)
  else ids.push(tagId)
  store.saveCurrent({ tag_ids: ids })
}

// ---------- 导出 ----------
async function doExport(format) {
  if (exportBusy.value) return
  exportBusy.value = format
  try {
    await commitTitle()
    const ok = await saveNow()
    if (!ok) {
      toast.error('便签尚未保存成功，请先重试保存后再导出')
      return
    }
    const res = await exportNote(noteId.value, format)
    if (format === 'pdf') {
      const win = window.open('', '_blank')
      if (!win) {
        toast.error('浏览器阻止了新窗口，请允许弹窗后重试')
        return
      }
      win.document.open()
      win.document.write(res.content || '')
      win.document.close()
      setTimeout(() => {
        try {
          win.focus()
          win.print()
        } catch {
          // ignore
        }
      }, 400)
      toast.info('已打开打印预览，可选择「另存为 PDF」')
    } else {
      const blob = new Blob([res.content || ''], {
        type: res.mime_type || 'text/plain;charset=utf-8',
      })
      triggerBlobDownload(blob, res.filename || `note.${format}`)
      toast.success('导出已开始')
    }
  } catch (err) {
    toast.error(err?.message || '导出失败')
  } finally {
    exportBusy.value = ''
  }
}

// ---------- 删除 ----------
async function doDelete() {
  if (deleteConfirm.value.loading) return
  deleteConfirm.value.loading = true
  try {
    if (saveTimer) {
      clearTimeout(saveTimer)
      saveTimer = null
    }
    clearDraft()
    await store.removeNote(noteId.value)
    toast.success('便签已移入回收站')
    deleteConfirm.value.open = false
    emit('back')
  } catch (err) {
    toast.error(err?.message || '删除失败')
  } finally {
    deleteConfirm.value.loading = false
  }
}

// ---------- 引入网盘文件 / 引用文件栏 ----------
const filePickerOpen = ref(false)
const insertingFiles = ref(false)
const contentSnapshot = ref('')
const referencedFiles = ref([])
const refsLoading = ref(false)
const previewOpen = ref(false)
const previewFile = ref(null)
let refsTimer = null
let refsSeq = 0

const refIds = computed(() => extractNoteFileIds(contentSnapshot.value))
const refIdKey = computed(() => refIds.value.join(','))

// Vditor 工具条自定义按钮图标（Material attach_file，沿用 Vditor 填充式图标风格）
const FILE_TOOLBAR_ICON =
  '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M16.5 6v11.5c0 2.21-1.79 4-4 4s-4-1.79-4-4V5c0-1.38 1.12-2.5 2.5-2.5S13.5 3.62 13.5 5v10.5c0 .55-.45 1-1 1s-1-.45-1-1V6H10v9.5c0 1.38 1.12 2.5 2.5 2.5s2.5-1.12 2.5-2.5V5c0-2.21-1.79-4-4-4S7 2.79 7 5v12.5c0 3.04 2.46 5.5 5.5 5.5s5.5-2.46 5.5-5.5V6h-1.5z"/></svg>'

function resetFileRefs() {
  if (refsTimer) {
    clearTimeout(refsTimer)
    refsTimer = null
  }
  refsSeq += 1
  contentSnapshot.value = ''
  referencedFiles.value = []
  refsLoading.value = false
}

function syncContentRefs(content) {
  contentSnapshot.value = typeof content === 'string' ? content : ''
}

async function refreshFileRefs() {
  if (refsTimer) {
    clearTimeout(refsTimer)
    refsTimer = null
  }
  const ids = refIds.value
  if (!ids.length) {
    refsSeq += 1
    referencedFiles.value = []
    refsLoading.value = false
    return
  }
  const seq = ++refsSeq
  refsLoading.value = true
  try {
    const res = await listNoteFileRefs(ids)
    if (seq !== refsSeq || disposed) return
    referencedFiles.value = mergeNoteFileRefs(ids, res?.items || [])
  } catch {
    if (seq !== refsSeq || disposed) return
    // 元数据获取失败时保留引用占位，不影响正文编辑与保存
    referencedFiles.value = mergeNoteFileRefs(ids, [])
  } finally {
    if (seq === refsSeq) refsLoading.value = false
  }
}

watch(refIdKey, () => {
  if (refsTimer) clearTimeout(refsTimer)
  refsTimer = setTimeout(() => {
    refsTimer = null
    refreshFileRefs()
  }, 220)
})

function openFilePicker() {
  if (!ready) return
  filePickerOpen.value = true
}

async function insertDriveFiles(ids) {
  if (insertingFiles.value || !vditor || !ids?.length) return
  insertingFiles.value = true
  try {
    const res = await createNoteFileRefs(ids)
    const list = res?.items || []
    if (!list.length) {
      toast.error('未获取到可插入的文件')
      return
    }
    const snippet = list.map((item) => item.markdown).join('\n\n')
    vditor.insertValue(snippet, true)
    filePickerOpen.value = false
    const content = vditor.getValue()
    syncContentRefs(content)
    dirty.value = true
    writeDraft(content, title.value)
    if (store.saveStatus === 'error') store.saveStatus = 'saving'
    scheduleSave(1500)
    toast.success(
      list.length > 1
        ? `已插入 ${list.length} 个文件`
        : list[0].is_image
          ? '图片已插入便签'
          : '文件已插入便签',
    )
  } catch (err) {
    toast.error(err?.message || '插入网盘文件失败')
  } finally {
    insertingFiles.value = false
  }
}

function openPreviewRef(item) {
  if (!item?.available) return
  previewFile.value = {
    id: item.id,
    name: item.name,
    kind: 'file',
    mime_type: item.mime_type,
    size: item.size,
  }
  previewOpen.value = true
}

async function downloadRef(item) {
  if (!item?.available) return
  try {
    await downloadFile({ id: item.id, name: item.name })
  } catch (err) {
    toast.error(err?.message || '下载失败')
  }
}

function onPreviewDownload(file) {
  if (file?.id) downloadRef({ id: file.id, name: file.name, available: true })
}

// ---------- Vditor 初始化 ----------
async function uploadHandler(files) {
  const file = files?.[0]
  if (!file) return null
  if (file.size > 50 * 1024 * 1024) {
    toast.error('单个附件不能超过 50 MiB')
    return '文件过大'
  }
  uploading.value = true
  try {
    const data = await uploadNoteAttachment(file)
    if (!vditor) return null
    const snippet = data.markdown || `[${data.name}](${data.url})`
    vditor.insertValue(snippet, true)
    toast.success(data.is_image ? '图片已上传' : '附件已上传')
    return null
  } catch (err) {
    toast.error(err?.message || '附件上传失败')
    return err?.message || '上传失败'
  } finally {
    uploading.value = false
  }
}

function destroyEditor() {
  if (vditor) {
    try {
      vditor.destroy()
    } catch {
      // ignore
    }
    vditor = null
  }
  ready = false
  if (editorEl.value) editorEl.value.innerHTML = ''
}

async function initEditor(note) {
  const seq = ++initSeq
  destroyEditor()
  await nextTick()
  if (seq !== initSeq || disposed || !editorEl.value) return
  try {
    const mod = await import('vditor')
    await import('vditor/dist/index.css')
    // 按系统设置解析 Vditor 资源地址（本地 /vditor 或线上 CDN）并预载图标脚本
    const cdn = await prepareVditor()
    if (seq !== initSeq || disposed || !editorEl.value) return
    const Vditor = mod.default || mod
    const dark = ui.theme === 'dark'
    vditor = new Vditor(editorEl.value, {
      cdn,
      mode: 'ir',
      theme: dark ? 'dark' : 'classic',
      icon: 'ant',
      height: '100%',
      minHeight: 360,
      placeholder:
        '记点什么…支持 Markdown，可直接粘贴图片、拖入附件或点击工具条回形针从网盘引入文件',
      value: note.content || '',
      cache: { enable: true, id: `panlite-note-${note.id}` },
      counter: { enable: true },
      outline: { enable: true, position: 'left' },
      toolbar: [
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
        'upload',
        {
          name: 'panlite-file',
          tip: '从网盘引入文件',
          tipPosition: 'ne',
          icon: FILE_TOOLBAR_ICON,
          click: () => openFilePicker(),
        },
        '|',
        'undo',
        'redo',
        '|',
        'edit-mode',
        'outline',
        'fullscreen',
      ],
      preview: {
        hljs: { enable: true, lineNumber: true, style: dark ? 'monokai' : 'github' },
      },
      toolbarConfig: { pin: true },
      upload: {
        accept:
          'image/*,video/*,audio/*,.pdf,.txt,.md,.zip,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.csv,.json',
        multiple: false,
        handler: uploadHandler,
      },
      input: (value) => onInput(value),
      after: () => {
        if (seq !== initSeq) return
        ready = true
        if (vditor) syncContentRefs(vditor.getValue())
      },
    })
  } catch (err) {
    toast.error(`编辑器加载失败：${err?.message || '未知错误'}`)
  }
}

function setupForNote(note) {
  title.value = note.title || ''
  dirty.value = false
  draftInfo.value = null
  colorOpen.value = false
  tagOpen.value = false
  filePickerOpen.value = false
  previewOpen.value = false
  previewFile.value = null
  resetFileRefs()
  if (saveTimer) {
    clearTimeout(saveTimer)
    saveTimer = null
  }
  if (titleTimer) {
    clearTimeout(titleTimer)
    titleTimer = null
  }
  const draft = readDraft(note.id)
  if (draft) {
    if (draft.content === (note.content || '') && (draft.title || '') === (note.title || '')) {
      clearDraft()
    } else {
      draftInfo.value = draft
    }
  }
  initEditor(note)
}

watch(
  () => props.note.id,
  () => setupForNote(props.note),
)

watch(
  () => ui.theme,
  (theme) => {
    if (vditor) {
      try {
        vditor.setTheme(theme === 'dark' ? 'dark' : 'classic')
      } catch {
        // ignore
      }
    }
  },
)

function onBeforeUnload(e) {
  if (dirty.value || store.hasPendingSave() || store.saveStatus === 'saving') {
    e.preventDefault()
    e.returnValue = ''
  }
}

onBeforeRouteLeave(async () => {
  await commitTitle()
  const ok = await saveNow()
  if (!ok || store.saveStatus === 'error') {
    return window.confirm('便签尚未保存成功，本地草稿已保留。确定离开吗？')
  }
  return true
})

onMounted(() => {
  window.addEventListener('beforeunload', onBeforeUnload)
  setupForNote(props.note)
})

onBeforeUnmount(() => {
  disposed = true
  window.removeEventListener('beforeunload', onBeforeUnload)
  if (saveTimer) clearTimeout(saveTimer)
  if (titleTimer) clearTimeout(titleTimer)
  if (refsTimer) clearTimeout(refsTimer)
  // 离开前尽量落盘（页面内切换便签不阻断）
  if (ready && vditor && props.note?.id === store.current?.id) {
    const content = vditor.getValue()
    if (dirty.value) {
      writeDraft(content, title.value)
      store.saveCurrent({ content })
    }
  }
  destroyEditor()
})

// 点击外部关闭颜色 / 标签下拉
function closePopovers(e) {
  const target = e.target
  if (!(target instanceof Element)) return
  if (!target.closest('[data-note-popover]')) {
    colorOpen.value = false
    tagOpen.value = false
  }
}

onMounted(() => document.addEventListener('click', closePopovers))
onBeforeUnmount(() => document.removeEventListener('click', closePopovers))

defineExpose({ flushNow })
</script>

<template>
  <div class="flex h-full min-h-0 flex-col bg-base-100">
    <!-- 头部：标题 + 保存状态 -->
    <div class="shrink-0 border-b border-base-300 px-3 pt-2.5 pb-2 sm:px-4">
      <div class="flex items-center gap-2">
        <button
          class="btn btn-ghost btn-xs btn-square lg:hidden"
          type="button"
          aria-label="返回便签列表"
          title="返回列表"
          @click="emit('back')"
        >
          <Icon name="chevron-left" :size="18" />
        </button>
        <input
          v-model="title"
          type="text"
          class="input input-ghost h-9 min-w-0 flex-1 px-1.5 text-lg font-semibold focus:bg-base-200/60"
          maxlength="255"
          placeholder="无标题便签"
          aria-label="便签标题"
          @input="onTitleInput"
          @blur="commitTitle"
          @keydown.enter.prevent="$event.target.blur()"
        />
        <!-- 保存状态 -->
        <button
          v-if="store.saveStatus === 'error'"
          type="button"
          class="btn btn-error btn-outline btn-xs shrink-0 gap-1"
          :title="store.saveError || '保存失败'"
          @click="retrySave"
        >
          <Icon name="exclamation" :size="13" />
          {{ saveLabel }} · 重试
        </button>
        <span
          v-else
          class="inline-flex shrink-0 items-center gap-1 text-xs"
          :class="store.saveStatus === 'saved' && !dirty ? 'text-success' : 'text-base-content/55'"
        >
          <span
            v-if="store.saveStatus === 'saving'"
            class="loading loading-spinner loading-xs"
          ></span>
          <Icon v-else-if="store.saveStatus === 'saved' && !dirty" name="check" :size="13" />
          <span v-else class="inline-block h-2 w-2 rounded-full bg-current opacity-60"></span>
          {{ saveLabel }}
        </span>
      </div>

      <!-- 工具条：置顶 / 颜色 / 标签 / 导出 / 删除 -->
      <div class="mt-2 flex flex-wrap items-center gap-1.5">
        <button
          class="btn btn-ghost btn-xs gap-1"
          :class="{ 'text-warning': note.pinned }"
          type="button"
          :title="note.pinned ? '取消置顶' : '置顶便签'"
          @click="togglePin"
        >
          <Icon name="pin" :size="14" :class="note.pinned ? 'fill-warning' : ''" />
          {{ note.pinned ? '已置顶' : '置顶' }}
        </button>

        <!-- 颜色 -->
        <div class="dropdown" data-note-popover>
          <button
            class="btn btn-ghost btn-xs gap-1"
            type="button"
            title="便签颜色"
            @click.stop="colorOpen = !colorOpen"
          >
            <span
              class="inline-block h-3 w-3 rounded-full border border-base-content/20"
              :style="{ backgroundColor: note.color || 'transparent' }"
            ></span>
            颜色
          </button>
          <div
            v-if="colorOpen"
            class="dropdown-content z-30 mt-1 grid w-40 grid-cols-5 gap-1.5 rounded-box border border-base-300 bg-base-100 p-2 shadow-lg"
          >
            <button
              v-for="c in COLORS"
              :key="c.value"
              type="button"
              class="flex h-6 w-6 items-center justify-center rounded-full border text-[10px]"
              :class="[
                note.color === c.value
                  ? 'ring-2 ring-primary ring-offset-1'
                  : 'border-base-content/20',
                c.value ? '' : 'bg-base-100',
              ]"
              :style="c.value ? { backgroundColor: c.value } : {}"
              :title="c.label"
              :aria-label="c.label"
              @click="setColor(c.value)"
            >
              <Icon v-if="!c.value" name="x-mark" :size="11" />
            </button>
          </div>
        </div>

        <!-- 标签 -->
        <div class="relative" data-note-popover>
          <div class="flex flex-wrap items-center gap-1">
            <button
              v-for="t in noteTags"
              :key="t.id"
              type="button"
              class="badge badge-outline badge-sm gap-1 pr-1"
              :title="`移除标签 ${t.name}`"
              @click="toggleTag(t.id)"
            >
              <span
                class="inline-block h-2 w-2 rounded-full"
                :style="{ backgroundColor: t.color || '#0082c9' }"
              ></span>
              {{ t.name }}
              <Icon name="x-mark" :size="10" />
            </button>
            <button
              class="btn btn-ghost btn-xs gap-1"
              type="button"
              title="管理便签标签"
              @click.stop="tagOpen = !tagOpen"
            >
              <Icon name="tag" :size="14" />
              标签
            </button>
          </div>
          <div
            v-if="tagOpen"
            class="absolute left-0 z-30 mt-1 max-h-56 w-52 overflow-y-auto rounded-box border border-base-300 bg-base-100 p-1.5 shadow-lg"
          >
            <p v-if="!availableTags.length" class="px-2 py-2 text-xs text-base-content/50">
              暂无标签，可在「标签」页创建
            </p>
            <button
              v-for="t in availableTags"
              :key="t.id"
              type="button"
              class="flex w-full items-center gap-2 rounded-field px-2 py-1.5 text-left text-sm hover:bg-base-200"
              @click="toggleTag(t.id)"
            >
              <span
                class="inline-block h-2.5 w-2.5 shrink-0 rounded-full"
                :style="{ backgroundColor: t.color || '#0082c9' }"
              ></span>
              <span class="min-w-0 flex-1 truncate">{{ t.name }}</span>
              <Icon
                v-if="noteTags.some((x) => x.id === t.id)"
                name="check"
                :size="14"
                class="text-primary"
              />
            </button>
          </div>
        </div>

        <button
          class="btn btn-ghost btn-xs gap-1"
          type="button"
          title="从网盘引入文件到便签"
          :disabled="insertingFiles"
          @click="openFilePicker"
        >
          <span v-if="insertingFiles" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="paperclip" :size="14" />
          引入文件
        </button>

        <span v-if="uploading" class="inline-flex items-center gap-1 text-xs text-primary">
          <span class="loading loading-spinner loading-xs"></span>
          附件上传中…
        </span>

        <div class="ml-auto flex items-center gap-1">
          <div class="dropdown dropdown-end">
            <button class="btn btn-ghost btn-xs gap-1" type="button" title="导出便签">
              <Icon name="download" :size="14" />
              导出
              <Icon name="chevron-down" :size="11" />
            </button>
            <ul
              class="dropdown-content menu z-30 mt-1 w-44 rounded-box border border-base-300 bg-base-100 p-1.5 shadow-lg"
            >
              <li>
                <button type="button" :disabled="Boolean(exportBusy)" @click="doExport('md')">
                  <Icon name="markdown" :size="15" />
                  导出 Markdown (.md)
                </button>
              </li>
              <li>
                <button type="button" :disabled="Boolean(exportBusy)" @click="doExport('html')">
                  <Icon name="code" :size="15" />
                  导出 HTML (.html)
                </button>
              </li>
              <li>
                <button type="button" :disabled="Boolean(exportBusy)" @click="doExport('pdf')">
                  <Icon name="pdf" :size="15" />
                  打印 / 另存为 PDF
                </button>
              </li>
            </ul>
          </div>
          <button
            class="btn btn-ghost btn-error btn-xs gap-1"
            type="button"
            title="移入回收站"
            @click="deleteConfirm.open = true"
          >
            <Icon name="trash" :size="14" />
            删除
          </button>
        </div>
      </div>

      <!-- 本地草稿恢复提示 -->
      <div
        v-if="draftInfo"
        class="mt-2 flex flex-wrap items-center gap-2 rounded-box border border-warning/50 bg-warning/10 px-2.5 py-1.5 text-xs"
      >
        <Icon name="info" :size="14" class="text-warning" />
        <span class="min-w-0 flex-1">
          检测到未保存的本地草稿（{{
            formatDateTime(draftInfo.savedAt)
          }}），可能来自上次断网或保存失败
        </span>
        <button class="btn btn-warning btn-xs" type="button" @click="applyDraft">恢复草稿</button>
        <button class="btn btn-ghost btn-xs" type="button" @click="discardDraft">丢弃</button>
      </div>

      <p class="mt-1.5 flex flex-wrap items-center gap-x-3 text-[11px] text-base-content/40">
        <span>更新于 {{ formatDateTime(note.updated_at) }}</span>
        <span>自动保存：停止输入约 1.5 秒后保存</span>
      </p>
    </div>

    <!-- 编辑器主体 -->
    <div class="min-h-0 flex-1 overflow-hidden bg-base-100">
      <div ref="editorEl" class="note-editor-host h-full w-full"></div>
    </div>

    <!-- 引用文件栏（参考 Nextcloud 附件区：按引用顺序展示便签内引入的网盘文件 / 附件） -->
    <div
      v-if="referencedFiles.length"
      class="shrink-0 border-t border-base-300 bg-base-100 px-3 py-2"
      aria-label="便签引用的文件"
    >
      <div class="flex items-center gap-1.5 text-xs text-base-content/55">
        <Icon name="paperclip" :size="13" />
        <span>引用文件</span>
        <span class="badge badge-ghost badge-xs">{{ referencedFiles.length }}</span>
        <span v-if="refsLoading" class="loading loading-spinner loading-xs"></span>
      </div>
      <div class="mt-1.5 flex gap-2 overflow-x-auto pb-0.5">
        <div
          v-for="file in referencedFiles"
          :key="file.id"
          class="flex w-56 shrink-0 items-center gap-2 rounded-box border border-base-300 bg-base-200/40 px-2 py-1.5"
          :class="file.available ? '' : 'opacity-60'"
        >
          <button
            type="button"
            class="flex min-w-0 flex-1 items-center gap-2 text-left disabled:cursor-default"
            :disabled="!file.available"
            :title="file.available ? `预览 ${file.name}` : '文件已删除或当前不可用'"
            @click="openPreviewRef(file)"
          >
            <FileIcon :file="file" :size="20" />
            <span class="min-w-0 flex-1">
              <span class="block truncate text-xs font-medium" :title="file.name">
                {{ file.name }}
              </span>
              <span class="block truncate text-[11px] text-base-content/50">
                {{ file.available ? formatBytes(file.size) : '已删除或当前不可用' }}
              </span>
            </span>
          </button>
          <button
            v-if="file.available"
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            title="下载"
            :aria-label="`下载 ${file.name}`"
            @click="downloadRef(file)"
          >
            <Icon name="download" :size="14" />
          </button>
        </div>
      </div>
    </div>

    <NoteFilePicker
      :open="filePickerOpen"
      :loading="insertingFiles"
      @cancel="filePickerOpen = false"
      @confirm="insertDriveFiles"
    />

    <PreviewModal
      :open="previewOpen"
      :file="previewFile"
      @close="previewOpen = false"
      @download="onPreviewDownload"
    />

    <ConfirmDialog
      :open="deleteConfirm.open"
      title="删除便签"
      :message="`将「${title || '无标题便签'}」移入便签回收站？可在回收站中恢复。`"
      confirm-text="移入回收站"
      danger
      :loading="deleteConfirm.loading"
      @confirm="doDelete"
      @cancel="deleteConfirm.open = false"
    />
  </div>
</template>

<style scoped>
.note-editor-host :deep(.vditor) {
  height: 100%;
  border: none;
  border-radius: 0;
}
.note-editor-host :deep(.vditor-toolbar) {
  border-bottom: 1px solid var(--color-base-200);
}
</style>
