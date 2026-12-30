<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import Icon from '@/components/common/Icon.vue'
import PasswordGate from '@/components/share/PasswordGate.vue'
import ShareBrowser from '@/components/share/ShareBrowser.vue'
import { getPublicShareMeta, unlockPublicShare } from '@/api/shares'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 公开分享落地页 /s/:token（docs/05 §7）。
 * 流程：读取元信息 → 失效友好页 / 密码门禁 → ShareBrowser 浏览、预览、下载、批量 ZIP。
 * 解锁令牌（X-Share-Token，2 小时）仅保存在 sessionStorage，关闭标签页即清除。
 */
const route = useRoute()
const token = computed(() => String(route.params.token || ''))

const loading = ref(true)
const meta = ref(null)
const error = ref(null) // { code, message }
const shareToken = ref('')
const unlocking = ref(false)
const unlockError = ref('')

const storageKey = computed(() => `panlite-share-token:${token.value}`)

function loadStoredToken() {
  try {
    const raw = sessionStorage.getItem(storageKey.value)
    if (!raw) return ''
    const parsed = JSON.parse(raw)
    if (parsed?.token && parsed?.exp && parsed.exp > Date.now()) return parsed.token
    sessionStorage.removeItem(storageKey.value)
  } catch {
    // ignore
  }
  return ''
}

function storeToken(t, expiresIn) {
  shareToken.value = t
  try {
    sessionStorage.setItem(
      storageKey.value,
      JSON.stringify({ token: t, exp: Date.now() + (expiresIn || 7200) * 1000 }),
    )
  } catch {
    // ignore
  }
}

function clearToken() {
  shareToken.value = ''
  try {
    sessionStorage.removeItem(storageKey.value)
  } catch {
    // ignore
  }
}

function describeFailure(err) {
  const code = Number(err?.code || 0)
  if (code === 50001) {
    return {
      icon: 'x-mark',
      title: '分享不存在或已取消',
      message: '链接可能输入有误，或分享者已取消该分享。',
    }
  }
  if (code === 50002) {
    return {
      icon: 'clock',
      title: '分享已过期',
      message: '该分享已超过有效期，请联系分享者重新分享。',
    }
  }
  if (code === 50004) {
    return { icon: 'download', title: '下载次数已达上限', message: '该分享的下载次数已用完。' }
  }
  return {
    icon: 'exclamation',
    title: '无法打开分享',
    message: err?.message || '加载失败，请稍后重试。',
  }
}

const failure = computed(() => (error.value ? describeFailure(error.value) : null))
const needPassword = computed(() => Boolean(meta.value?.need_password) && !shareToken.value)

async function loadMeta() {
  loading.value = true
  error.value = null
  try {
    meta.value = await getPublicShareMeta(token.value)
  } catch (err) {
    meta.value = null
    error.value = { code: err?.code, message: err?.message }
  } finally {
    loading.value = false
  }
}

async function submitPassword(password) {
  if (unlocking.value) return
  unlockError.value = ''
  if (!password) {
    unlockError.value = '请输入访问密码'
    return
  }
  unlocking.value = true
  try {
    const res = await unlockPublicShare(token.value, password)
    storeToken(res.share_token, res.expires_in)
  } catch (err) {
    const code = Number(err?.code || 0)
    if (code === 50003) unlockError.value = '密码错误，请重新输入'
    else if (code === 50001 || code === 50002) {
      error.value = { code, message: err?.message }
      meta.value = null
    } else unlockError.value = err?.message || '解锁失败，请稍后重试'
  } finally {
    unlocking.value = false
  }
}

function onNeedUnlock() {
  clearToken()
}

onMounted(() => {
  shareToken.value = loadStoredToken()
  loadMeta()
})
</script>

<template>
  <div>
    <!-- 加载中 -->
    <div
      v-if="loading"
      class="flex flex-col items-center justify-center gap-2 py-24 text-sm text-base-content/55"
    >
      <span class="loading loading-spinner loading-md"></span>
      正在打开分享…
    </div>

    <!-- 失效页 -->
    <div
      v-else-if="failure"
      class="mx-auto flex max-w-md flex-col items-center rounded-box border border-base-300 bg-base-100 px-6 py-12 text-center shadow-sm"
    >
      <span
        class="flex h-14 w-14 items-center justify-center rounded-full bg-base-200 text-base-content/45"
      >
        <Icon :name="failure.icon" :size="28" />
      </span>
      <h1 class="mt-4 text-lg font-semibold">{{ failure.title }}</h1>
      <p class="mt-1.5 text-sm text-base-content/60">{{ failure.message }}</p>
      <button class="btn btn-outline btn-sm mt-5 gap-1" type="button" @click="loadMeta">
        <Icon name="refresh" :size="14" />
        重试
      </button>
    </div>

    <!-- 密码门禁 -->
    <PasswordGate
      v-else-if="needPassword"
      :file-name="meta?.file_name"
      :loading="unlocking"
      :error="unlockError"
      @submit="submitPassword"
    />

    <!-- 已解锁：元信息 + 浏览器 -->
    <div v-else-if="meta" class="space-y-3">
      <section class="rounded-box border border-base-300 bg-base-100 p-4 shadow-sm sm:p-5">
        <div class="flex flex-wrap items-start gap-3">
          <span
            class="flex h-12 w-12 shrink-0 items-center justify-center rounded-box bg-primary/10 text-primary"
          >
            <Icon :name="meta.file_kind === 'dir' ? 'folder' : 'file'" :size="26" />
          </span>
          <div class="min-w-0 flex-1">
            <h1 class="break-words text-lg font-semibold sm:text-xl">{{ meta.file_name }}</h1>
            <p
              class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-base-content/55"
            >
              <span class="inline-flex items-center gap-1">
                <Icon name="user" :size="13" />
                {{ meta.owner_name || '未知分享者' }} 分享
              </span>
              <span v-if="meta.file_kind === 'dir'" class="badge badge-outline badge-xs"
                >文件夹</span
              >
              <span v-else>大小 {{ formatBytes(meta.file_size) }}</span>
              <span v-if="meta.expires_at">
                {{ new Date(meta.expires_at).getTime() < Date.now() ? '已过期' : '到期' }}
                {{ formatDateTime(meta.expires_at) }}
              </span>
              <span v-else>永久有效</span>
            </p>
            <div class="mt-2 flex flex-wrap items-center gap-1.5 text-xs">
              <span class="badge badge-sm badge-outline gap-1">
                <Icon name="eye" :size="12" />
                访问 {{ meta.view_count ?? 0 }}
              </span>
              <span class="badge badge-sm badge-outline gap-1">
                <Icon name="download" :size="12" />
                下载 {{ meta.download_count ?? 0 }}
                <template v-if="meta.max_downloads > 0"> / {{ meta.max_downloads }}</template>
              </span>
              <span v-if="!meta.allow_preview" class="badge badge-sm badge-warning badge-outline">
                仅可下载
              </span>
              <span v-if="!meta.allow_download" class="badge badge-sm badge-warning badge-outline">
                仅可预览
              </span>
              <span
                v-if="meta.need_password"
                class="badge badge-sm badge-success badge-outline gap-1"
              >
                <Icon name="lock" :size="11" />
                已解锁
              </span>
            </div>
          </div>
        </div>
      </section>

      <section class="overflow-hidden rounded-box border border-base-300 bg-base-100 shadow-sm">
        <ShareBrowser
          mode="public"
          :token="token"
          :share-token="shareToken"
          :meta="meta"
          @need-unlock="onNeedUnlock"
        />
      </section>
    </div>
  </div>
</template>
