<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import ShareBrowser from '@/components/share/ShareBrowser.vue'
import { useShareStore } from '@/stores/shares'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 共享给我（/shared-with-me，docs/05 §2）：展示直接共享给当前用户或所属角色的内部分享，
 * 可在线浏览文件夹、预览、下载与打包下载（权限校验由后端 ACL 保证）。
 */
const user = useUserStore()
const shareStore = useShareStore()
const toast = useToastStore()

const active = ref(null) // 当前打开的分享
const browserKey = ref(0)

const canRead = () => user.hasPermission('share:read')

async function load() {
  if (!canRead()) return
  try {
    await shareStore.fetchReceived()
  } catch (err) {
    toast.error(err?.message || '加载共享列表失败')
  }
}

function openShare(share) {
  active.value = share
  browserKey.value += 1
}

function closeBrowser() {
  active.value = null
  shareStore.fetchReceived()
}

function permLabel(perm) {
  return perm === 'edit' ? '可编辑' : '只读'
}

function onKeydown(e) {
  if (e.key === 'Escape' && active.value) closeBrowser()
}

onMounted(() => {
  load()
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="mx-auto w-full max-w-5xl p-3 sm:p-5">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h1 class="flex items-center gap-2 text-xl font-semibold">
          <Icon name="users" :size="22" class="text-primary" />
          共享给我
        </h1>
        <p class="mt-0.5 text-sm text-base-content/55">
          同事或管理员通过「站内共享」共享给你的文件与文件夹
        </p>
      </div>
      <button
        class="btn btn-ghost btn-sm gap-1"
        type="button"
        :disabled="shareStore.receivedLoading"
        @click="load"
      >
        <span v-if="shareStore.receivedLoading" class="loading loading-spinner loading-xs"></span>
        <Icon v-else name="refresh" :size="15" />
        刷新
      </button>
    </div>

    <div
      v-if="!canRead()"
      class="mt-5 rounded-box border border-warning/40 bg-warning/10 px-4 py-6 text-center text-sm"
    >
      当前账号没有查看共享的权限（share:read），请联系管理员。
    </div>

    <template v-else>
      <!-- 加载骨架 -->
      <div
        v-if="shareStore.receivedLoading && !shareStore.received.length"
        class="mt-4 grid gap-2.5 sm:grid-cols-2"
      >
        <div v-for="i in 4" :key="i" class="rounded-box border border-base-300 bg-base-100 p-4">
          <div class="skeleton h-4 w-1/2"></div>
          <div class="skeleton mt-2 h-3 w-2/3"></div>
        </div>
      </div>

      <!-- 空状态 -->
      <div
        v-else-if="!shareStore.received.length"
        class="mt-4 flex flex-col items-center justify-center rounded-box border border-dashed border-base-300 bg-base-100 px-6 py-14 text-center"
      >
        <span
          class="flex h-12 w-12 items-center justify-center rounded-full bg-base-200 text-base-content/40"
        >
          <Icon name="users" :size="24" />
        </span>
        <p class="mt-3 text-sm font-medium">暂无共享给你的内容</p>
        <p class="mt-1 text-xs text-base-content/50">
          当同事在创建分享时选择「站内共享」并指定你或你的角色，内容会出现在这里
        </p>
      </div>

      <!-- 卡片网格 -->
      <div v-else class="mt-4 grid gap-2.5 sm:grid-cols-2">
        <article
          v-for="share in shareStore.received"
          :key="share.id"
          class="flex flex-col rounded-box border border-base-300 bg-base-100 p-3.5 transition hover:border-primary/50 hover:shadow-sm"
        >
          <div class="flex items-start gap-2.5">
            <span
              class="flex h-10 w-10 shrink-0 items-center justify-center rounded-box bg-base-200"
              :class="share.file_kind === 'dir' ? 'text-warning' : 'text-primary'"
            >
              <Icon :name="share.file_kind === 'dir' ? 'folder' : 'file'" :size="20" />
            </span>
            <div class="min-w-0 flex-1">
              <h3 class="truncate text-sm font-semibold" :title="share.file_name">
                {{ share.file_name || '（文件已删除）' }}
              </h3>
              <p
                class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-base-content/55"
              >
                <span class="inline-flex items-center gap-1">
                  <Icon name="user" :size="12" />
                  {{ share.owner_name || '未知用户' }}
                </span>
                <span v-if="share.file_kind === 'file'">{{ formatBytes(share.file_size) }}</span>
                <span v-else>文件夹</span>
              </p>
            </div>
            <span
              class="badge badge-sm shrink-0"
              :class="share.permission === 'edit' ? 'badge-primary badge-outline' : 'badge-ghost'"
            >
              {{ permLabel(share.permission) }}
            </span>
          </div>

          <div
            class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-base-content/50"
          >
            <span>共享于 {{ formatDateTime(share.created_at) }}</span>
            <span v-if="share.expires_at">到期 {{ formatDateTime(share.expires_at) }}</span>
            <span v-else>长期有效</span>
          </div>

          <div class="mt-3 flex items-center justify-between gap-2 border-t border-base-200 pt-2.5">
            <span class="flex items-center gap-2 text-xs text-base-content/45">
              <span class="inline-flex items-center gap-1">
                <Icon name="eye" :size="12" />
                {{ share.view_count ?? 0 }}
              </span>
              <span class="inline-flex items-center gap-1">
                <Icon name="download" :size="12" />
                {{ share.download_count ?? 0 }}
              </span>
              <span v-if="!share.allow_download" class="text-warning">禁止下载</span>
            </span>
            <button class="btn btn-primary btn-xs gap-1" type="button" @click="openShare(share)">
              <Icon name="folder" :size="13" />
              浏览 / 下载
            </button>
          </div>
        </article>
      </div>
    </template>

    <!-- 内部分享浏览浮层 -->
    <div
      v-if="active"
      class="fixed inset-0 z-40 flex items-center justify-center bg-black/50 p-0 sm:p-4"
      role="dialog"
      aria-modal="true"
      :aria-label="`浏览分享 ${active.file_name || ''}`"
      @click.self="closeBrowser"
    >
      <div
        class="flex h-full w-full flex-col overflow-hidden bg-base-100 shadow-2xl sm:h-[86vh] sm:max-w-4xl sm:rounded-box"
      >
        <div class="flex items-center gap-2.5 border-b border-base-300 px-3 py-3 sm:px-4">
          <span
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-box bg-base-200"
            :class="active.file_kind === 'dir' ? 'text-warning' : 'text-primary'"
          >
            <Icon :name="active.file_kind === 'dir' ? 'folder' : 'file'" :size="19" />
          </span>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <h2 class="truncate text-base font-semibold">{{ active.file_name }}</h2>
              <span class="badge badge-sm badge-outline">{{ permLabel(active.permission) }}</span>
            </div>
            <p class="mt-0.5 truncate text-xs text-base-content/55">
              {{ active.owner_name }} 共享 · 共享于 {{ formatDateTime(active.created_at) }}
              <template v-if="active.expires_at">
                · 到期 {{ formatDateTime(active.expires_at) }}
              </template>
            </p>
          </div>
          <button
            class="btn btn-ghost btn-sm btn-square"
            type="button"
            aria-label="关闭"
            @click="closeBrowser"
          >
            <Icon name="x-mark" :size="18" />
          </button>
        </div>
        <div class="min-h-0 flex-1 overflow-hidden">
          <ShareBrowser :key="browserKey" mode="internal" :share-id="active.id" :meta="active" />
        </div>
      </div>
    </div>
  </div>
</template>
