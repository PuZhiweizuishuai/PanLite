<script setup>
import { computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useQuotaStore } from '@/stores/quota'
import { useUploadStore } from '@/stores/upload'
import { useTransfersStore } from '@/stores/transfers'
import { formatBytes } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'

/**
 * 文件管理侧栏底部存储空间进度（对标 Nextcloud）：
 * 显示已用 / 剩余空间与使用率，点击进入个人设置「存储空间」。
 */
const quota = useQuotaStore()
const upload = useUploadStore()
const transfers = useTransfersStore()
const route = useRoute()

const progressClass = computed(() => {
  if (quota.percent >= 95) return 'progress-error'
  if (quota.percent >= 80) return 'progress-warning'
  return 'progress-primary'
})

const progressValue = computed(() => (quota.unlimited ? 0 : quota.percent))

let timer = null

function refreshQuota() {
  quota.refresh()
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') refreshQuota()
}

onMounted(() => {
  quota.load()
  timer = window.setInterval(refreshQuota, 60_000)
  document.addEventListener('visibilitychange', onVisibilityChange)
})

onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibilityChange)
})

// 路由切换、上传完成时刷新（删除 / 移动 / 恢复等操作后切换页面即可同步）
watch(
  () => route.fullPath,
  () => {
    if (quota.loaded) refreshQuota()
  },
)
watch(
  () => upload.lastCompletedAt,
  (value) => {
    if (value) refreshQuota()
  },
)
// 挂载空间后台导入完成同样占用配额，同步刷新空间进度
watch(
  () => transfers.lastCompletedAt,
  (value) => {
    if (value) refreshQuota()
  },
)
</script>

<template>
  <div class="mt-auto border-t border-base-200 p-3">
    <RouterLink
      to="/settings/quota"
      class="group block rounded-box p-2 transition-colors hover:bg-base-200/70"
      title="查看存储空间详情"
    >
      <div class="mb-1.5 flex items-center justify-between gap-2">
        <span class="flex items-center gap-1.5 text-xs font-medium text-base-content/70">
          <Icon name="database" :size="14" />
          存储空间
        </span>
        <span v-if="quota.data && !quota.unlimited" class="text-[11px] text-base-content/55">
          {{ quota.percent }}%
        </span>
        <span v-else-if="quota.data && quota.unlimited" class="text-[11px] text-base-content/55">
          不限
        </span>
      </div>

      <div v-if="!quota.data && quota.loading" class="space-y-1.5">
        <div class="skeleton h-2 w-full"></div>
        <div class="skeleton h-3 w-2/3"></div>
      </div>
      <div v-else-if="quota.error && !quota.data" class="text-[11px] text-base-content/50">
        空间信息加载失败
        <button type="button" class="link link-primary ml-1" @click.prevent="refreshQuota">重试</button>
      </div>
      <template v-else>
        <progress
          class="progress h-2 w-full"
          :class="progressClass"
          :value="progressValue"
          max="100"
          :aria-label="`存储空间已用 ${quota.percent}%`"
        ></progress>
        <div class="mt-1.5 flex items-center justify-between gap-2 text-[11px] leading-4">
          <span class="truncate text-base-content/65">
            已用 {{ formatBytes(quota.usedBytes) }}
          </span>
          <span class="truncate text-base-content/65">
            剩余 {{ quota.unlimited ? '不限' : formatBytes(quota.availableBytes) }}
          </span>
        </div>
      </template>
    </RouterLink>
  </div>
</template>