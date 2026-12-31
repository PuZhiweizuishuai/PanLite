<script setup>
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useTransfersStore } from '@/stores/transfers'
import { formatBytes } from '@/utils/format'

/**
 * 传输列表 - 服务端传输任务条目（挂载空间导入 / 导出、离线下载后台任务）：
 * 展示文件名 / 状态 / 进度条 / 当前条目 / 失败原因，提供取消 / 重试 / 移除操作。
 */
const props = defineProps({
  task: { type: Object, required: true },
})

const transfers = useTransfersStore()

const STATUS_LABEL = {
  pending: '等待传输',
  running: '传输中',
  done: '已完成',
  failed: '传输失败',
  canceled: '已取消',
}

const OFFLINE_STATUS_LABEL = {
  pending: '等待提交下载器',
  running: '下载中',
  done: '已完成',
  failed: '下载失败',
  canceled: '已取消',
}

const SOURCE_LABEL = {
  magnet: '磁力链接',
  http: 'HTTP 链接',
  torrent: '种子文件',
}

const DOWNLOADER_LABEL = {
  aria2: 'aria2',
  qbittorrent: 'qBittorrent',
}

const task = computed(() => props.task)
const isOffline = computed(() => task.value.type === 'offline')
const busy = computed(() => task.value.status === 'pending' || task.value.status === 'running')
const finished = computed(() => ['done', 'failed', 'canceled'].includes(task.value.status))
// 单文件有字节总量时展示字节进度；文件夹导入按已导入文件数 + 当前条目展示
const hasByteProgress = computed(() => !task.value.is_dir && task.value.size > 0)
const isImporting = computed(
  () =>
    isOffline.value &&
    task.value.status === 'running' &&
    String(task.value.current_file || '').includes('正在导入'),
)

const statusText = computed(() => {
  const it = task.value
  if (it.is_dir && it.status === 'done') {
    const parts = [`${isOffline.value ? '已保存' : '成功'} ${it.imported_count || 0} 个文件`]
    if (it.skipped_count) parts.push(`跳过 ${it.skipped_count} 项`)
    if (it.failed_count) parts.push(`失败 ${it.failed_count} 项`)
    return parts.join('，')
  }
  if (isOffline.value) {
    if (isImporting.value) return '正在导入到网盘'
    if (it.status === 'done') return '已保存到「全部文件」'
    return OFFLINE_STATUS_LABEL[it.status] || it.status
  }
  if (it.is_dir && it.status === 'running') {
    const parts = [`已导入 ${it.imported_count || 0} 个文件`]
    if (it.skipped_count) parts.push(`跳过 ${it.skipped_count} 项`)
    if (it.failed_count) parts.push(`失败 ${it.failed_count} 项`)
    return parts.join('，')
  }
  return STATUS_LABEL[it.status] || it.status
})

const percent = computed(() => {
  const it = task.value
  if (it.status === 'done') return 100
  if (isOffline.value) {
    const value = Math.round(Number(it.progress) || 0)
    return Math.max(0, Math.min(99, value))
  }
  if (!it.size) return 0
  return Math.min(99, Math.floor(((it.transferred_bytes || 0) / it.size) * 100))
})

const icon = computed(() => {
  if (task.value.status === 'done') return 'check-circle'
  if (task.value.status === 'failed') return 'exclamation'
  if (task.value.status === 'canceled') return 'x-mark'
  if (isOffline.value) return 'cloud-download'
  return task.value.type === 'import' ? 'download' : 'upload'
})

const toneClass = computed(() => {
  if (task.value.status === 'done') return 'bg-success/10 text-success'
  if (task.value.status === 'failed') return 'bg-error/10 text-error'
  if (task.value.status === 'canceled') return 'bg-base-200 text-base-content/40'
  return 'bg-primary/10 text-primary'
})

const subtitle = computed(() => {
  const it = task.value
  if (isOffline.value) {
    const source = SOURCE_LABEL[it.source_type] || '离线下载'
    const downloader = DOWNLOADER_LABEL[it.downloader] || it.downloader || '下载器'
    return `${source} · ${downloader}`
  }
  return it.type === 'import'
    ? `来自 ${it.policy_name || '挂载空间'}`
    : `上传到 ${it.policy_name || '挂载空间'}`
})

const cancelTitle = computed(() => (isOffline.value ? '取消离线下载' : '取消传输'))
const retryTitle = computed(() => (isOffline.value ? '重试离线下载' : '重试传输'))
const removeTitle = computed(() => (isOffline.value ? '移除离线下载记录' : '移除传输记录'))

const showLiveBytes = computed(() => {
  if (task.value.status !== 'running') return false
  if (isOffline.value) return hasByteProgress.value
  return hasByteProgress.value
})

const showIndeterminate = computed(
  () => task.value.status === 'running' && !hasByteProgress.value && !isOffline.value,
)
const showOfflineProgress = computed(() => isOffline.value && task.value.status === 'running')
const showCurrentFile = computed(
  () => task.value.status === 'running' && task.value.current_file && !isImporting.value,
)
</script>

<template>
  <li class="flex flex-col gap-1.5 px-4 py-3 transition-colors hover:bg-base-200/50">
    <div class="flex items-center gap-2.5">
      <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg" :class="toneClass">
        <Icon :name="icon" :size="17" />
      </span>

      <div class="min-w-0 flex-1">
        <div class="flex min-w-0 items-center gap-1.5">
          <span
            class="truncate text-[13px] leading-5 font-medium"
            :title="task.remote_path || task.name"
          >
            {{ task.name }}
          </span>
          <span
            v-if="isOffline && task.source_type"
            class="shrink-0 rounded px-1.5 py-0.5 text-[10px] leading-3 font-medium"
            :class="
              task.source_type === 'magnet'
                ? 'bg-primary/10 text-primary'
                : task.source_type === 'http'
                  ? 'bg-info/10 text-info'
                  : 'bg-warning/10 text-warning'
            "
          >
            {{ SOURCE_LABEL[task.source_type] || task.source_type }}
          </span>
        </div>
        <div class="mt-0.5 flex items-center gap-1 text-[11px] leading-4 text-base-content/55">
          <span class="truncate">{{ statusText }}</span>
          <span v-if="showLiveBytes" class="shrink-0">
            · {{ formatBytes(task.transferred_bytes || 0) }} / {{ formatBytes(task.size) }}
          </span>
          <span class="truncate text-base-content/40">· {{ subtitle }}</span>
        </div>
      </div>

      <div class="flex shrink-0 items-center gap-0.5">
        <button
          v-if="busy"
          type="button"
          class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-error/10 hover:text-error"
          :title="cancelTitle"
          :aria-label="cancelTitle"
          @click="transfers.cancel(task.id)"
        >
          <Icon name="x-mark" :size="15" />
        </button>
        <button
          v-if="['failed', 'canceled'].includes(task.status)"
          type="button"
          class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-primary/10 hover:text-primary"
          :title="retryTitle"
          :aria-label="retryTitle"
          @click="transfers.retry(task.id)"
        >
          <Icon name="refresh" :size="15" />
        </button>
        <button
          v-if="finished"
          type="button"
          class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-base-300 hover:text-base-content"
          :title="removeTitle"
          :aria-label="removeTitle"
          @click="transfers.remove(task.id)"
        >
          <Icon name="trash" :size="15" />
        </button>
      </div>
    </div>

    <!-- 进行中进度条：离线下载按下载器上报 progress；单文件按字节百分比，文件夹为不确定进度条 + 当前条目 -->
    <div
      v-if="
        showOfflineProgress || (task.status === 'running' && (hasByteProgress || showIndeterminate))
      "
      class="flex items-center gap-2 pl-[2.875rem]"
    >
      <progress
        v-if="isOffline || hasByteProgress"
        class="progress progress-primary h-1.5 flex-1"
        :value="percent"
        max="100"
      ></progress>
      <progress v-else class="progress progress-primary h-1.5 flex-1"></progress>
      <span
        v-if="isOffline || hasByteProgress"
        class="w-9 shrink-0 text-right text-[11px] tabular-nums text-base-content/55"
      >
        {{ percent }}%
      </span>
    </div>
    <p
      v-if="showCurrentFile"
      class="truncate pl-[2.875rem] text-[11px] leading-4 text-base-content/45"
      :title="task.current_file"
    >
      当前：{{ task.current_file }}
    </p>
    <p v-if="task.error" class="pl-[2.875rem] text-[11px] leading-4 break-all text-error">
      {{ task.error }}
    </p>
  </li>
</template>
