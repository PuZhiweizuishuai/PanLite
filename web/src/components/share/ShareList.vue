<script setup>
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { revokeShare, directLink, shareLink } from '@/api/shares'
import { useToastStore } from '@/stores/toast'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 我分享的列表（docs/05 §4）：卡片式列表，展示状态、访问 / 下载统计、目标与有效期，
 * 支持复制链接、打开落地页、编辑设置、查看访问日志、取消分享。
 */
defineProps({
  items: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false },
})

const emit = defineEmits(['refresh', 'edit', 'logs'])
const toast = useToastStore()

const confirm = ref({ open: false, share: null, loading: false })

function statusOf(share) {
  if (share.status === 'revoked') return { label: '已取消', cls: 'badge-ghost' }
  if (share.expired) return { label: '已过期', cls: 'badge-warning' }
  if (share.max_downloads > 0 && share.download_count >= share.max_downloads) {
    return { label: '次数已用尽', cls: 'badge-warning' }
  }
  return { label: '分享中', cls: 'badge-success badge-outline' }
}

function isActive(share) {
  return share.status === 'active' && !share.expired
}

function kindLabel(kind) {
  if (kind === 'direct') return '直链分享'
  if (kind === 'internal') return '站内共享'
  return '公开链接'
}

function linkOf(share) {
  return share.kind === 'direct' ? directLink(share.token) : shareLink(share.token)
}

async function copyLink(share) {
  try {
    await navigator.clipboard.writeText(linkOf(share))
    toast.success(share.kind === 'direct' ? '直链地址已复制' : '分享链接已复制')
  } catch {
    toast.error('复制失败，请手动复制')
  }
}

function askRevoke(share) {
  confirm.value = { open: true, share, loading: false }
}

async function doRevoke() {
  const sh = confirm.value.share
  if (!sh || confirm.value.loading) return
  confirm.value.loading = true
  try {
    await revokeShare(sh.id)
    toast.success('已取消分享，链接立即失效')
    confirm.value.open = false
    emit('refresh')
  } catch (err) {
    toast.error(err?.message || '取消分享失败')
  } finally {
    confirm.value.loading = false
  }
}

function targetLabel(t) {
  return `${t.target_type === 'role' ? '角色' : '用户'}·${t.display_name || t.name}`
}
</script>

<template>
  <div class="space-y-2.5">
    <!-- 空状态 -->
    <div
      v-if="!loading && !items.length"
      class="flex flex-col items-center justify-center rounded-box border border-dashed border-base-300 bg-base-100 px-6 py-14 text-center"
    >
      <span
        class="flex h-12 w-12 items-center justify-center rounded-full bg-base-200 text-base-content/40"
      >
        <Icon name="share" :size="24" />
      </span>
      <p class="mt-3 text-sm font-medium">还没有分享</p>
      <p class="mt-1 text-xs text-base-content/50">
        在「全部文件」中右键文件或文件夹，选择「分享」即可创建公开链接或站内共享
      </p>
    </div>

    <!-- 加载骨架 -->
    <div v-if="loading && !items.length" class="space-y-2.5">
      <div v-for="i in 3" :key="i" class="rounded-box border border-base-300 bg-base-100 p-4">
        <div class="skeleton h-4 w-1/3"></div>
        <div class="skeleton mt-2 h-3 w-1/2"></div>
      </div>
    </div>

    <article
      v-for="share in items"
      :key="share.id"
      class="rounded-box border border-base-300 bg-base-100 p-3.5 transition hover:border-base-content/20 sm:p-4"
      :class="{ 'opacity-70': !isActive(share) }"
    >
      <div class="flex flex-wrap items-start gap-3">
        <span
          class="flex h-10 w-10 shrink-0 items-center justify-center rounded-box bg-base-200"
          :class="share.file_kind === 'dir' ? 'text-warning' : 'text-primary'"
        >
          <Icon :name="share.file_kind === 'dir' ? 'folder' : 'file'" :size="20" />
        </span>
        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-1.5">
            <h3 class="max-w-full truncate text-sm font-semibold sm:text-base">
              {{ share.file_name || '（文件已删除）' }}
            </h3>
            <span class="badge badge-sm badge-outline">
              {{ kindLabel(share.kind) }}
            </span>
            <span class="badge badge-sm" :class="statusOf(share).cls">{{
              statusOf(share).label
            }}</span>
            <span v-if="share.has_password" class="badge badge-sm badge-outline gap-1">
              <Icon name="lock" :size="11" />
              密码
            </span>
          </div>
          <p
            class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-base-content/55"
          >
            <span>创建于 {{ formatDateTime(share.created_at) }}</span>
            <span v-if="share.file_size">大小 {{ formatBytes(share.file_size) }}</span>
            <span v-if="share.expires_at">
              {{ share.expired ? '已于' : '到期' }} {{ formatDateTime(share.expires_at) }}
            </span>
            <span v-else>永久有效</span>
          </p>
          <div
            class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-base-content/60"
          >
            <span class="inline-flex items-center gap-1">
              <Icon name="eye" :size="13" />
              访问 {{ share.view_count }}
            </span>
            <span class="inline-flex items-center gap-1">
              <Icon name="download" :size="13" />
              下载 {{ share.download_count }}
              <template v-if="share.max_downloads > 0"> / {{ share.max_downloads }}</template>
              <template v-else>（不限）</template>
            </span>
            <span v-if="!share.allow_download" class="text-warning">禁止下载</span>
            <span v-if="!share.allow_preview" class="text-warning">禁止预览</span>
          </div>
          <div
            v-if="share.kind === 'internal' && share.targets?.length"
            class="mt-1.5 flex flex-wrap gap-1"
          >
            <span
              v-for="t in share.targets"
              :key="`${t.target_type}-${t.target_id}`"
              class="badge badge-outline badge-xs"
            >
              {{ targetLabel(t) }} · {{ t.permission === 'edit' ? '可编辑' : '只读' }}
            </span>
          </div>
        </div>

        <!-- 操作 -->
        <div class="flex shrink-0 flex-wrap items-center gap-1">
          <template v-if="share.kind === 'public' || share.kind === 'direct'">
            <template v-if="isActive(share)">
              <button class="btn btn-primary btn-xs gap-1" type="button" @click="copyLink(share)">
                <Icon name="copy" :size="13" />
                {{ share.kind === 'direct' ? '复制直链' : '复制链接' }}
              </button>
              <a
                v-if="share.kind === 'direct'"
                class="btn btn-ghost btn-xs gap-1"
                :href="linkOf(share)"
                target="_blank"
                rel="noopener noreferrer"
                title="在新标签页打开直链"
              >
                <Icon name="external" :size="13" />
                打开
              </a>
              <RouterLink
                v-else
                class="btn btn-ghost btn-xs gap-1"
                :to="`/s/${share.token}`"
                target="_blank"
                rel="noopener"
                title="打开分享落地页"
              >
                <Icon name="external" :size="13" />
                打开
              </RouterLink>
            </template>
          </template>
          <button
            class="btn btn-ghost btn-xs gap-1"
            type="button"
            title="查看访问日志"
            @click="emit('logs', share)"
          >
            <Icon name="list" :size="13" />
            日志
          </button>
          <button
            v-if="isActive(share)"
            class="btn btn-ghost btn-xs gap-1"
            type="button"
            title="编辑分享设置"
            @click="emit('edit', share)"
          >
            <Icon name="edit" :size="13" />
            编辑
          </button>
          <button
            v-if="isActive(share)"
            class="btn btn-ghost btn-error btn-xs gap-1"
            type="button"
            title="取消分享"
            @click="askRevoke(share)"
          >
            <Icon name="x-mark" :size="13" />
            取消
          </button>
        </div>
      </div>
    </article>

    <ConfirmDialog
      :open="confirm.open"
      title="取消分享"
      :message="`取消后「${confirm.share?.file_name || ''}」的分享链接将立即失效，已产生访问日志仍保留。确认取消吗？`"
      confirm-text="取消分享"
      cancel-text="再想想"
      danger
      :loading="confirm.loading"
      @confirm="doRevoke"
      @cancel="confirm.open = false"
    />
  </div>
</template>
