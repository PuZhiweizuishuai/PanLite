<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import UnlockPrivacyDialog from '@/components/privacy/UnlockPrivacyDialog.vue'
import PrivacyPasswordDialog from '@/components/privacy/PrivacyPasswordDialog.vue'
import { usePrivacyStore } from '@/stores/privacy'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
import { formatDateTime } from '@/utils/format'

/**
 * 隐私空间（/privacy，docs/05 §4）：已设隐私的文件夹列表、解锁 / 上锁、改密与解除。
 */
const router = useRouter()
const privacy = usePrivacyStore()
const toast = useToastStore()
const user = useUserStore()

const error = ref('')
const now = ref(Date.now())
const unlockState = ref({ open: false, folderId: 0, folderName: '', thenOpen: false })
const passwordState = ref({ open: false, mode: 'change', folderId: 0, folderName: '' })
const confirmState = ref({ open: false, folder: null, busy: false })
let ticker = null

const activeSession = computed(() => privacy.session)
const remainingMs = computed(() => {
  if (!activeSession.value?.expiresAt) return 0
  return Math.max(0, new Date(activeSession.value.expiresAt).getTime() - now.value)
})
const remainingText = computed(() => {
  const total = Math.ceil(remainingMs.value / 1000)
  const mm = String(Math.floor(total / 60)).padStart(2, '0')
  const ss = String(total % 60).padStart(2, '0')
  return `${mm}:${ss}`
})

async function load() {
  error.value = ''
  try {
    await privacy.loadFolders()
  } catch (err) {
    error.value = err?.message || '加载隐私空间失败'
  }
}

function isUnlocked(folder) {
  return Boolean(
    activeSession.value &&
    Number(activeSession.value.folderId) === Number(folder.file_id) &&
    remainingMs.value > 0,
  )
}

function isCoolingDown(folder) {
  if (!folder?.locked_until) return false
  return new Date(folder.locked_until).getTime() > now.value
}

function openUnlock(folder, thenOpen = false) {
  unlockState.value = {
    open: true,
    folderId: folder.file_id,
    folderName: folder.name,
    thenOpen,
  }
}

function onUnlocked() {
  const { folderId, thenOpen } = unlockState.value
  load()
  if (thenOpen && folderId) {
    router.push({ path: '/files', query: { parent_id: String(folderId) } })
  }
}

function enterFolder(folder) {
  if (!isUnlocked(folder)) {
    openUnlock(folder, true)
    return
  }
  router.push({ path: '/files', query: { parent_id: String(folder.file_id) } })
}

async function lockFolder(folder) {
  try {
    await privacy.lock(folder.file_id)
    toast.success(`已锁定「${folder.name || '隐私空间'}」`)
    await load()
  } catch (err) {
    toast.error(err?.message || '上锁失败')
  }
}

function openChangePassword(folder) {
  if (!isUnlocked(folder)) {
    toast.info('请先解锁该隐私空间再修改密码')
    openUnlock(folder, false)
    return
  }
  passwordState.value = {
    open: true,
    mode: 'change',
    folderId: folder.file_id,
    folderName: folder.name,
  }
}

function openResetPassword(folder) {
  passwordState.value = {
    open: true,
    mode: 'reset',
    folderId: folder.file_id,
    folderName: folder.name,
  }
}

function askRemove(folder) {
  confirmState.value = { open: true, folder, busy: false }
}

async function confirmRemove() {
  const folder = confirmState.value.folder
  if (!folder || confirmState.value.busy) return
  if (!isUnlocked(folder)) {
    confirmState.value.open = false
    toast.info('解除隐私保护前请先解锁该空间')
    openUnlock(folder, false)
    return
  }
  confirmState.value.busy = true
  try {
    await privacy.removeFolder(folder.file_id)
    toast.success('已解除隐私保护，目录恢复为普通文件夹')
    confirmState.value.open = false
    await load()
  } catch (err) {
    toast.error(err?.message || '解除失败')
  } finally {
    confirmState.value.busy = false
  }
}

onMounted(() => {
  load()
  ticker = setInterval(() => {
    now.value = Date.now()
    if (activeSession.value && remainingMs.value <= 0) {
      privacy.clearLocal(activeSession.value.folderId)
      load()
    }
  }, 1000)
})

onBeforeUnmount(() => {
  if (ticker) clearInterval(ticker)
})
</script>

<template>
  <div class="mx-auto w-full max-w-5xl p-3 sm:p-5">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h1 class="flex items-center gap-2 text-xl font-semibold">
          <Icon name="lock" :size="22" class="text-primary" />
          隐私空间
        </h1>
        <p class="mt-0.5 text-sm text-base-content/55">
          为敏感文件夹加一道独立密码门禁：默认隐藏、解锁后可访问，闲置自动上锁；隐私空间内文件禁止分享。
          <span class="text-warning/80">注意：文件本身未加密，隐私空间仅是访问门禁（详见「设为隐私空间」时的安全边界提示）。</span>
        </p>
      </div>
      <button
        class="btn btn-ghost btn-sm gap-1"
        type="button"
        :disabled="privacy.loading"
        @click="load"
      >
        <Icon name="refresh" :size="15" :class="{ 'animate-spin': privacy.loading }" />
        刷新
      </button>
    </div>

    <!-- 当前活动的解锁会话与自动上锁倒计时 -->
    <div
      v-if="activeSession && remainingMs > 0"
      role="status"
      class="alert alert-warning alert-soft mt-4 flex flex-wrap items-center justify-between gap-2 py-2 text-sm"
    >
      <span class="flex items-center gap-2">
        <Icon name="unlock" :size="16" />
        当前标签页已解锁文件夹 #{{ activeSession.folderId }}，剩余自动上锁倒计时
        <strong class="font-mono tabular-nums">{{ remainingText }}</strong>
      </span>
      <button
        class="btn btn-ghost btn-xs gap-1"
        type="button"
        @click="lockFolder({ file_id: activeSession.folderId, name: '隐私空间' })"
      >
        <Icon name="lock" :size="13" />
        立即上锁
      </button>
    </div>

    <div v-if="error" role="alert" class="alert alert-error alert-soft mt-4 py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
      <button class="btn btn-ghost btn-xs" type="button" @click="load">重试</button>
    </div>

    <!-- 空状态 -->
    <div
      v-if="!privacy.folders.length && !privacy.loading && !error"
      class="mt-6 flex flex-col items-center gap-2 rounded-box border border-dashed border-base-300 p-10 text-center text-sm text-base-content/60"
    >
      <Icon name="lock" :size="32" class="text-base-content/30" />
      <p>还没有隐私空间。</p>
      <p>在「全部文件」中右键文件夹（或进入详情）选择「设为隐私空间」，即可设置独立隐私密码。</p>
      <RouterLink to="/files" class="btn btn-primary btn-sm mt-2 gap-1">
        <Icon name="folder" :size="15" />
        前往全部文件
      </RouterLink>
    </div>

    <div v-else class="mt-4 grid gap-3 sm:grid-cols-2">
      <div
        v-for="folder in privacy.folders"
        :key="folder.file_id"
        class="card border border-base-300 bg-base-100 shadow-sm"
      >
        <div class="card-body gap-2 p-4">
          <div class="flex items-start justify-between gap-2">
            <div class="flex min-w-0 items-center gap-2">
              <span
                class="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg"
                :class="
                  isUnlocked(folder)
                    ? 'bg-success/10 text-success'
                    : 'bg-base-200 text-base-content/60'
                "
              >
                <Icon :name="isUnlocked(folder) ? 'unlock' : 'lock'" :size="18" />
              </span>
              <div class="min-w-0">
                <div class="truncate font-medium">{{ folder.name || '未命名文件夹' }}</div>
                <div class="truncate text-xs text-base-content/50" :title="folder.path || ''">
                  {{ folder.path || '全部文件' }}
                </div>
              </div>
            </div>
            <span
              class="badge badge-sm shrink-0"
              :class="isUnlocked(folder) ? 'badge-success' : 'badge-neutral'"
            >
              {{ isUnlocked(folder) ? '已解锁' : '已锁定' }}
            </span>
          </div>

          <div class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-base-content/55">
            <span>自动上锁：{{ folder.auto_lock_minutes }} 分钟</span>
            <span v-if="folder.locked_until && isCoolingDown(folder)" class="text-error">
              密码失败冻结至 {{ formatDateTime(folder.locked_until) }}
            </span>
            <span v-else-if="folder.failed_attempts">
              连续失败 {{ folder.failed_attempts }} 次
            </span>
            <span>设置于 {{ formatDateTime(folder.created_at, 'YYYY-MM-DD') }}</span>
          </div>

          <div class="mt-1 flex flex-wrap gap-1.5">
            <button class="btn btn-primary btn-xs gap-1" type="button" @click="enterFolder(folder)">
              <Icon :name="isUnlocked(folder) ? 'folder' : 'unlock'" :size="13" />
              {{ isUnlocked(folder) ? '打开' : '解锁并打开' }}
            </button>
            <button
              v-if="isUnlocked(folder)"
              class="btn btn-outline btn-xs gap-1"
              type="button"
              @click="lockFolder(folder)"
            >
              <Icon name="lock" :size="13" />
              上锁
            </button>
            <button
              class="btn btn-outline btn-xs gap-1"
              type="button"
              @click="openChangePassword(folder)"
            >
              <Icon name="key" :size="13" />
              修改密码
            </button>
            <button
              v-if="user.hasPermission('user:manage')"
              class="btn btn-outline btn-xs gap-1"
              type="button"
              @click="openResetPassword(folder)"
            >
              <Icon name="shield" :size="13" />
              管理员重置
            </button>
            <button
              class="btn btn-error btn-outline btn-xs gap-1"
              type="button"
              @click="askRemove(folder)"
            >
              <Icon name="trash" :size="13" />
              解除保护
            </button>
          </div>
        </div>
      </div>
    </div>

    <UnlockPrivacyDialog
      :open="unlockState.open"
      :folder-id="unlockState.folderId"
      :folder-name="unlockState.folderName"
      @close="unlockState.open = false"
      @unlocked="onUnlocked"
    />

    <PrivacyPasswordDialog
      :open="passwordState.open"
      :mode="passwordState.mode"
      :folder-id="passwordState.folderId"
      :folder-name="passwordState.folderName"
      @close="passwordState.open = false"
      @done="load"
    />

    <ConfirmDialog
      :open="confirmState.open"
      title="解除隐私保护"
      :message="`将解除「${confirmState.folder?.name || '该文件夹'}」的隐私保护，其子树恢复为普通文件（历史分享不会自动恢复）。继续？`"
      confirm-text="解除保护"
      danger
      :loading="confirmState.busy"
      @cancel="confirmState.open = false"
      @confirm="confirmRemove"
    />
  </div>
</template>
