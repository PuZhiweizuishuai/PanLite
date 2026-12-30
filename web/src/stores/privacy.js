import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import * as privacyApi from '@/api/privacy'
import {
  clearPrivacySession,
  getPrivacySession,
  setPrivacySession,
  subscribePrivacyToken,
} from '@/api/privacyToken'

/**
 * 隐私空间门禁状态：当前标签页活动解锁会话、自动上锁定时器与隐私空间列表。
 */
export const usePrivacyStore = defineStore('privacy', () => {
  const session = ref(getPrivacySession())
  const folders = ref([])
  const loading = ref(false)
  /** 最近一次手动上锁的隐私空间 id 与递增计数（供文件浏览器在上锁后自动退出该目录） */
  const lastLockedId = ref(0)
  const lockEvents = ref(0)
  let lockTimer = null

  subscribePrivacyToken((next) => {
    session.value = next
    scheduleAutoLock()
  })

  const activeToken = computed(() => session.value?.token || '')
  const activeFolderId = computed(() => session.value?.folderId || 0)
  const unlocked = computed(() => Boolean(session.value?.token))

  function scheduleAutoLock() {
    if (lockTimer) {
      clearTimeout(lockTimer)
      lockTimer = null
    }
    const current = session.value
    if (!current) return
    const remain = new Date(current.expiresAt).getTime() - Date.now()
    if (remain <= 0) {
      clearPrivacySession()
      return
    }
    lockTimer = setTimeout(
      () => {
        const latest = getPrivacySession()
        if (!latest) {
          session.value = null
          return
        }
        // 到期自动上锁：清理本地令牌（服务端令牌本身到期失效）
        if (new Date(latest.expiresAt).getTime() <= Date.now()) {
          clearPrivacySession(latest.folderId)
        } else {
          session.value = latest
          scheduleAutoLock()
        }
      },
      Math.min(remain + 50, 2 ** 31 - 1),
    )
  }

  scheduleAutoLock()

  /** 解锁隐私空间并保存会话。 */
  async function unlock(fileId, password) {
    const res = await privacyApi.unlockPrivacy(fileId, password)
    setPrivacySession(res)
    return res
  }

  /** 手动上锁：递增服务端版本并使令牌失效。 */
  async function lock(fileId) {
    await privacyApi.lockPrivacy(fileId)
    clearPrivacySession(fileId)
    lastLockedId.value = Number(fileId) || 0
    lockEvents.value += 1
  }

  /** 改密（需已解锁）：返回新令牌并更新会话。 */
  async function changePassword(fileId, newPassword) {
    const res = await privacyApi.changePrivacyPassword(fileId, newPassword)
    setPrivacySession(res)
    return res
  }

  /** 解除隐私空间（需已解锁）。 */
  async function removeFolder(fileId) {
    await privacyApi.removePrivacyFolder(fileId)
    clearPrivacySession(fileId)
  }

  function clearLocal(folderId) {
    clearPrivacySession(folderId)
  }

  async function loadFolders() {
    loading.value = true
    try {
      const res = await privacyApi.listPrivacyFolders()
      folders.value = res?.items ?? []
      return folders.value
    } finally {
      loading.value = false
    }
  }

  function reset() {
    clearPrivacySession()
    folders.value = []
    if (lockTimer) {
      clearTimeout(lockTimer)
      lockTimer = null
    }
  }

  return {
    session,
    folders,
    loading,
    activeToken,
    activeFolderId,
    unlocked,
    lastLockedId,
    lockEvents,
    unlock,
    lock,
    changePassword,
    removeFolder,
    clearLocal,
    loadFolders,
    reset,
  }
})
