import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as filesApi from '@/api/files'
import { useToastStore } from '@/stores/toast'

/**
 * 分片上传队列（docs/05 §5.2）：秒传探测 → 初始化会话 → 分片上传（并发 2）→ 合并完成。
 * - 断点续传：会话信息写入 localStorage，刷新页面后重新拖入同一文件可继续上传未完成分片；
 * - 失败自动指数退避重试（最多 2 次），也可手动重试 / 暂停 / 继续 / 取消。
 */

const MAX_CONCURRENT = 2
const HASH_LIMIT = 512 * 1024 * 1024 // 超过 512MB 跳过本地秒传摘要（后端合并时仍会计算 SHA-256）
const PART_TIMEOUT = 0

function sessionKey(item) {
  return `panlite-upload:${item.parentId}:${item.name}:${item.size}:${item.file?.lastModified || 0}`
}

function loadSavedSession(item) {
  try {
    const raw = localStorage.getItem(sessionKey(item))
    if (!raw) return ''
    const data = JSON.parse(raw)
    return data?.sessionId || ''
  } catch {
    return ''
  }
}

function saveSession(item) {
  try {
    localStorage.setItem(sessionKey(item), JSON.stringify({ sessionId: item.sessionId }))
  } catch {
    // ignore quota errors
  }
}

function dropSavedSession(item) {
  try {
    localStorage.removeItem(sessionKey(item))
  } catch {
    // ignore
  }
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function sha256Hex(file) {
  if (!file || file.size <= 0 || file.size > HASH_LIMIT || !globalThis.crypto?.subtle) return ''
  try {
    const buffer = await file.arrayBuffer()
    const digest = await globalThis.crypto.subtle.digest('SHA-256', buffer)
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('')
  } catch {
    return ''
  }
}

export const useUploadStore = defineStore('upload', () => {
  const toast = useToastStore()
  const items = ref([])
  const active = ref(0)
  const panelOpen = ref(false)
  const lastCompletedAt = ref(0)
  let seq = 0

  const pendingCount = computed(() => items.value.filter((it) => it.status === 'queued').length)
  const activeCount = computed(
    () =>
      items.value.filter((it) => ['hashing', 'initing', 'uploading', 'merging'].includes(it.status))
        .length,
  )
  const visible = computed(() => items.value.length > 0)

  function enqueueFiles(fileList, parentId = 0) {
    const files = Array.from(fileList || [])
    if (!files.length) return
    for (const file of files) {
      seq += 1
      items.value.push({
        uid: `up-${Date.now()}-${seq}`,
        file,
        name: file.name,
        size: file.size,
        parentId,
        status: 'queued',
        progress: 0,
        uploadedBytes: 0,
        uploaded: [],
        sessionId: '',
        chunkSize: 0,
        totalChunks: 0,
        conflict: 'rename',
        error: '',
        paused: false,
        canceled: false,
        attempts: 0,
        instant: false,
      })
    }
    panelOpen.value = true
    pump()
  }

  function pump() {
    while (active.value < MAX_CONCURRENT) {
      const next = items.value.find((it) => it.status === 'queued' && !it.canceled)
      if (!next) break
      active.value += 1
      runItem(next).finally(() => {
        active.value -= 1
        pump()
      })
    }
  }

  function updateProgress(item) {
    if (item.size <= 0) {
      item.progress = 100
      return
    }
    item.progress = Math.min(99, Math.floor((item.uploadedBytes / item.size) * 100))
    if (item.status === 'done') item.progress = 100
  }

  async function prepareSession(item) {
    const file = item.file

    // 1. 尝试恢复刷新前遗留的服务端会话（同一文件重新拖入即可续传）
    if (!item.sessionId) {
      const saved = loadSavedSession(item)
      if (saved) {
        try {
          const session = await filesApi.getUploadSession(saved)
          if (
            ['init', 'uploading', 'merging'].includes(session.status) &&
            session.total_chunks ===
              Math.ceil(session.chunk_size ? item.size / session.chunk_size : 0)
          ) {
            item.sessionId = session.session_id
            item.chunkSize = session.chunk_size
            item.totalChunks = session.total_chunks
            item.uploaded = session.uploaded || []
            item.uploadedBytes = item.uploaded.reduce((sum, idx) => {
              const size =
                idx === session.total_chunks - 1
                  ? item.size - (session.total_chunks - 1) * session.chunk_size
                  : session.chunk_size
              return sum + size
            }, 0)
            updateProgress(item)
            return true
          }
        } catch {
          dropSavedSession(item)
        }
      }
    } else if (item.uploaded.length || item.chunkSize) {
      return true
    }

    // 2. 秒传探测（仅有摘要且 ≤512MB）
    item.status = 'hashing'
    const hash = item.sha256 ?? (await sha256Hex(file))
    item.sha256 = hash
    if (hash) {
      try {
        const result = await filesApi.instantUpload({
          parent_id: item.parentId,
          name: item.name,
          size: item.size,
          sha256: hash,
          conflict: 'rename',
        })
        if (result?.instant && result.file) {
          item.instant = true
          item.result = result.file
          item.status = 'done'
          item.progress = 100
          dropSavedSession(item)
          lastCompletedAt.value = Date.now()
          toast.success(`秒传成功：${result.file.name}`)
          return false
        }
      } catch (err) {
        // 40004 秒传未命中属正常流程，继续走分片上传
        if (err?.code !== 40004) throw err
      }
    }

    // 3. 初始化分片会话
    item.status = 'initing'
    const session = await filesApi.initUpload({
      parent_id: item.parentId,
      name: item.name,
      size: item.size,
      sha256: hash || undefined,
    })
    item.sessionId = session.session_id
    item.chunkSize = session.chunk_size
    item.totalChunks = session.total_chunks
    item.uploaded = session.uploaded || []
    saveSession(item)
    return true
  }

  async function runItem(item) {
    if (item.canceled) return
    try {
      item.error = ''
      item.attempts += 1
      const needParts = await prepareSession(item)
      if (item.canceled) return
      if (!needParts) return

      const uploadedSet = new Set(item.uploaded || [])
      for (let index = 0; index < item.totalChunks; index += 1) {
        if (item.canceled) return
        while (item.paused) {
          if (item.canceled) return
          await sleep(150)
        }
        if (uploadedSet.has(index)) continue
        item.status = 'uploading'
        const start = index * item.chunkSize
        const end = Math.min(item.size, start + item.chunkSize)
        const chunk = item.file.slice(start, end)
        // 网络失败时重试 2 次（指数退避），仍失败则进入 error 由用户重试或稍后恢复会话
        let lastErr = null
        for (let attempt = 0; attempt < 3; attempt += 1) {
          if (item.canceled) return
          try {
            await filesApi.uploadPart(item.sessionId, index, chunk, { timeout: PART_TIMEOUT })
            lastErr = null
            break
          } catch (err) {
            lastErr = err
            if (item.canceled) return
            await sleep(800 * 2 ** attempt)
          }
        }
        if (lastErr) throw lastErr
        uploadedSet.add(index)
        item.uploaded = Array.from(uploadedSet)
        item.uploadedBytes += end - start
        updateProgress(item)
      }

      item.status = 'merging'
      const result = await filesApi.completeUpload(item.sessionId, item.conflict)
      item.result = result
      item.status = 'done'
      item.progress = 100
      dropSavedSession(item)
      lastCompletedAt.value = Date.now()
      toast.success(`上传完成：${result?.name || item.name}`)
    } catch (err) {
      if (item.canceled) return
      item.status = 'error'
      item.error = err?.message || '上传失败'
      toast.error(`${item.name}：${item.error}`)
    }
  }

  function pause(uid) {
    const item = items.value.find((it) => it.uid === uid)
    if (!item) return
    if (item.status === 'queued') {
      item.status = 'paused'
      return
    }
    item.paused = true
  }

  function resume(uid) {
    const item = items.value.find((it) => it.uid === uid)
    if (!item) return
    item.paused = false
    if (item.status === 'paused') {
      item.status = 'queued'
      pump()
    }
  }

  async function cancel(uid) {
    const item = items.value.find((it) => it.uid === uid)
    if (!item) return
    item.canceled = true
    item.paused = false
    if (['queued', 'paused', 'error'].includes(item.status)) {
      item.status = 'canceled'
    }
    if (item.sessionId) {
      try {
        await filesApi.cancelUpload(item.sessionId)
      } catch {
        // 会话可能已完成或已过期，忽略
      }
    }
    if (item.status !== 'done') item.status = 'canceled'
    dropSavedSession(item)
  }

  function retry(uid) {
    const item = items.value.find((it) => it.uid === uid)
    if (!item) return
    item.canceled = false
    item.paused = false
    item.error = ''
    item.status = 'queued'
    pump()
  }

  function dismiss(uid) {
    const item = items.value.find((it) => it.uid === uid)
    if (!item) return
    if (['queued', 'hashing', 'initing', 'uploading', 'merging'].includes(item.status)) return
    items.value = items.value.filter((it) => it.uid !== uid)
  }

  function clearFinished() {
    items.value = items.value.filter((it) => !['done', 'canceled', 'error'].includes(it.status))
  }

  function reset() {
    items.value = []
    active.value = 0
    panelOpen.value = false
  }

  return {
    items,
    activeCount,
    pendingCount,
    visible,
    panelOpen,
    lastCompletedAt,
    enqueueFiles,
    pause,
    resume,
    cancel,
    retry,
    dismiss,
    clearFinished,
    reset,
  }
})
