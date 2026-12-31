<script setup>
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useTransfersStore } from '@/stores/transfers'
import { formatBytes } from '@/utils/format'

/**
 * 传输列表 - 服务端传输任务条目（挂载空间导入 / 导出后台任务）：
 * 展示文件名 / 状态 / 进度条 / 文件夹当前条目 / 失败原因，提供取消 / 重试 / 移除操作。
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

const task = computed(() => props.task)
const busy = computed(() => task.value.status === 'pending' || task.value.status === 'running')
const finished = computed(() => ['done', 'failed', 'canceled'].includes(task.value.status))
// 单文件有字节总量时走百分比进度；文件夹导入按已导入文件数 + 当前条目展示
const hasByteProgress = computed(() => !task.value.is_dir && task.value.size > 0)

const statusText = computed(() => {
  const it = task.value
  if (it.is_dir && (it.status === 'running' || it.status === 'done')) {
    const parts = [`${it.status === 'running' ? '已导入' : '成功'} ${it.imported_count || 0} 个文件`]
    if (it.skipped_count) parts.push(`跳过 ${it.skipped_count} 项`)
    if (it.failed_count) parts.push(`失败 ${it.failed_count} 项`)
    return parts.join('，')
  }
  return STATUS_LABEL[it.status] || it.status
})

const percent = computed(() => {
  const it = task.value
  if (it.status === 'done') return 100
  if (!it.size) return 0
  return Math.min(99, Math.floor(((it.transferred_bytes || 0) / it.size) * 100))
})

const icon = computed(() => {
  if (task.value.status === 'done') return 'check-circle'
  if (task.value.status === 'failed') return 'exclamation'
  if (task.value.status === 'canceled') return 'x-mark'
  return task.value.type === 'import' ? 'download' : 'upload'
})

const toneClass = computed(() => {
  if (task.value.status === 'done') return 'bg-success/10 text-success'
  if (task.value.status === 'failed') return 'bg-error/10 text-error'
  if (task.value.status === 'canceled') return 'bg-base-200 text-base-content/40'
  return 'bg-primary/10 text-primary'
})

const subtitle = computed(() =>
  task.value.type === 'import'
    ? `来自 ${task.value.policy_name || '挂载空间'}`
    : `上传到 ${task.value.policy_name || '挂载空间'}`,
)
</script>

<template>
  <li class="flex flex-col gap-1.5 px-4 py-3 transition-colors hover:bg-base-200/50">
    <div class="flex items-center gap-2.5">
      <span
        class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg"
        :class="toneClass"
      >
        <Icon :name="icon" :size="17" />
      </span>

      <div class="min-w-0 flex-1">
        <div class="truncate text-[13px] leading-5 font-medium" :title="task.remote_path || task.name">
          {{ task.name }}
        </div>
        <div class="mt-0.5 flex items-center gap-1 text-[11px] leading-4 text-base-content/55">
          <span class="truncate">{{ statusText }}</span>
          <span v-if="task.status === 'running' && hasByteProgress" class="shrink-0">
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
          title="取消传输"
          aria-label="取消传输"
          @click="transfers.cancel(task.id)"
        >
          <Icon name="x-mark" :size="15" />
        </button>
        <button
          v-if="['failed', 'canceled'].includes(task.status)"
          type="button"
          class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-primary/10 hover:text-primary"
          title="重试"
          aria-label="重试传输"
          @click="transfers.retry(task.id)"
        >
          <Icon name="refresh" :size="15" />
        </button>
        <button
          v-if="finished"
          type="button"
          class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-base-300 hover:text-base-content"
          title="移除记录"
          aria-label="移除传输记录"
          @click="transfers.remove(task.id)"
        >
          <Icon name="trash" :size="15" />
        </button>
      </div>
    </div>

    <!-- 进行中进度条：单文件按字节百分比，文件夹为不确定进度条 + 当前条目 -->
    <div v-if="task.status === 'running'" class="flex items-center gap-2 pl-[2.875rem]">
      <progress
        v-if="hasByteProgress"
        class="progress progress-primary h-1.5 flex-1"
        :value="percent"
        max="100"
      ></progress>
      <progress v-else class="progress progress-primary h-1.5 flex-1"></progress>
      <span
        v-if="hasByteProgress"
        class="w-9 shrink-0 text-right text-[11px] tabular-nums text-base-content/55"
      >
        {{ percent }}%
      </span>
    </div>
    <p
      v-if="task.status === 'running' && task.is_dir && task.current_file"
      class="truncate pl-[2.875rem] text-[11px] leading-4 text-base-content/45"
    >
      当前：{{ task.current_file }}
    </p>
    <p
      v-if="task.error"
      class="pl-[2.875rem] text-[11px] leading-4 break-all text-error"
    >
      {{ task.error }}
    </p>
  </li>
</template>