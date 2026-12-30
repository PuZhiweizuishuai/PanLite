<script setup>
import { computed, onMounted, ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import NoteEditor from '@/components/note/NoteEditor.vue'
import NoteList from '@/components/note/NoteList.vue'
import { useNoteStore } from '@/stores/notes'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'

/**
 * 便签页（/notes，docs/05 §2、§5）：左侧列表（搜索 / 置顶 / 标签 / 回收站），右侧 Vditor 编辑器。
 * 窄屏（<lg）下列表与编辑器切换显示，编辑器头部提供返回按钮。
 */
const user = useUserStore()
const store = useNoteStore()
const toast = useToastStore()

const editorRef = ref(null)
const offlineDraft = ref(null)
const lastNoteKey = 'panlite-last-note-id'

const canRead = computed(() => user.hasPermission('note:read'))
const showEditor = computed(() => Boolean(store.current))

function readLastDraft() {
  try {
    const id = Number(localStorage.getItem(lastNoteKey) || 0)
    if (!id) return null
    const raw = localStorage.getItem(`panlite-note-draft:${id}`)
    if (!raw) return null
    const draft = JSON.parse(raw)
    if (!draft || typeof draft.content !== 'string') return null
    return { id, ...draft }
  } catch {
    return null
  }
}

async function loadList() {
  if (!canRead.value) return
  await store.fetchList(true)
  offlineDraft.value = store.listError ? readLastDraft() : null
}

async function openNote(note) {
  if (!note?.id) return
  if (store.current?.id === note.id) return
  try {
    if (editorRef.value?.flushNow) await editorRef.value.flushNow()
  } catch {
    // 忽略刷新失败，继续切换（草稿已保留）
  }
  try {
    await store.openNote(note.id)
    offlineDraft.value = null
    try {
      localStorage.setItem(lastNoteKey, String(note.id))
    } catch {
      // ignore
    }
  } catch (err) {
    toast.error(err?.message || '打开便签失败')
  }
}

async function goBack() {
  try {
    if (editorRef.value?.flushNow) await editorRef.value.flushNow()
  } catch {
    // ignore
  }
  store.current = null
  if (store.listError) offlineDraft.value = readLastDraft()
}

/** 断网且列表加载失败时，用本地草稿恢复上次编辑的便签（编辑器会弹出草稿恢复提示）。 */
function restoreOfflineNote() {
  const draft = offlineDraft.value
  if (!draft) return
  const ts = draft.savedAt ? new Date(draft.savedAt).toISOString() : new Date().toISOString()
  store.setCurrent({
    id: draft.id,
    title: '',
    content: '',
    excerpt: '',
    content_size: 0,
    pinned: false,
    color: '',
    tags: [],
    created_at: ts,
    updated_at: ts,
  })
  offlineDraft.value = null
}

onMounted(loadList)
</script>

<template>
  <div class="flex h-full min-h-0 flex-col bg-base-100">
    <!-- 无权限 -->
    <div
      v-if="!canRead"
      class="m-4 rounded-box border border-warning/40 bg-warning/10 px-4 py-6 text-center text-sm"
    >
      当前账号没有查看便签的权限（note:read），请联系管理员。
    </div>

    <!-- 断网草稿恢复提示 -->
    <div
      v-else-if="store.listError && offlineDraft"
      class="flex flex-wrap items-center gap-2 border-b border-warning/40 bg-warning/10 px-3 py-2 text-xs"
    >
      <Icon name="exclamation" :size="15" class="text-warning" />
      <span class="min-w-0 flex-1">
        无法连接服务器，但检测到上次编辑便签的本地草稿（
        {{ offlineDraft.title || '无标题便签' }}），可离线查看并继续编辑
      </span>
      <button class="btn btn-warning btn-xs" type="button" @click="restoreOfflineNote">
        打开本地草稿
      </button>
      <button class="btn btn-ghost btn-xs" type="button" @click="loadList">重试连接</button>
    </div>

    <div v-if="canRead" class="flex min-h-0 flex-1">
      <!-- 左：便签列表 -->
      <aside
        class="min-h-0"
        :class="
          showEditor
            ? 'hidden lg:flex lg:w-80 lg:shrink-0 xl:w-96'
            : 'flex w-full lg:w-80 lg:shrink-0 xl:w-96'
        "
      >
        <div class="min-h-0 w-full">
          <NoteList @select="openNote" />
        </div>
      </aside>

      <!-- 右：编辑器 / 空状态 -->
      <section class="min-h-0 min-w-0 flex-1" :class="showEditor ? 'flex' : 'hidden lg:flex'">
        <div v-if="store.current" class="flex h-full min-h-0 w-full flex-col">
          <NoteEditor
            ref="editorRef"
            :key="store.current.id"
            :note="store.current"
            @back="goBack"
          />
        </div>
        <div
          v-else
          class="flex h-full w-full flex-col items-center justify-center gap-2 bg-base-100 px-6 text-center"
        >
          <span
            class="flex h-14 w-14 items-center justify-center rounded-full bg-base-200 text-base-content/35"
          >
            <Icon name="note" :size="28" />
          </span>
          <p class="text-sm font-medium text-base-content/65">选择左侧便签开始阅读或编辑</p>
          <p class="text-xs text-base-content/45">
            支持 Markdown 即时渲染、图片与附件上传、自动保存与导出 MD / HTML / PDF
          </p>
        </div>
      </section>
    </div>
  </div>
</template>
