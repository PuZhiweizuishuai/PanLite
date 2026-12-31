<script setup>
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useUploadStore } from '@/stores/upload'
import { formatBytes } from '@/utils/format'

/**
 * 上传管理器（docs/05 §5.2）：底部浮层队列，展示每个任务状态 / 进度，支持暂停 / 继续 / 取消 / 重试 / 清理。
 */
const upload = useUploadStore()

const STATUS_LABEL = {
  queued: '等待上传',
  paused: '已暂停',
  hashing: '计算校验值…',
  initing: '初始化会话…',
  uploading: '上传中',
  merging: '合并校验中…',
  done: '已完成',
  error: '上传失败',
  canceled: '已取消',
}

const summary = computed(() => {
  if (upload.activeCount > 0) return `${upload.activeCount} 个任务进行中`
  if (upload.pendingCount > 0) return `${upload.pendingCount} 个任务等待中`
  return '传输列表'
})

function percent(item) {
  return Math.max(0, Math.min(100, Math.round(item.progress || 0)))
}

function isBusy(item) {
  return ['hashing', 'initing', 'uploading', 'merging'].includes(item.status)
}
</script>

<template>
  <div
    v-if="upload.visible"
    class="fixed bottom-4 right-4 z-[60] w-[calc(100vw-2rem)] max-w-sm overflow-hidden rounded-box border border-base-300 bg-base-100 shadow-2xl"
    role="region"
    aria-label="上传管理器"
  >
    <div class="flex items-center gap-2 border-b border-base-300 bg-base-200/60 px-3 py-2">
      <Icon name="upload" :size="16" class="text-primary" />
      <span class="flex-1 text-sm font-medium">{{ summary }}</span>
      <button
        v-if="upload.items.some((it) => ['done', 'error', 'canceled'].includes(it.status))"
        type="button"
        class="btn btn-ghost btn-xs"
        title="清理已完成 / 已取消任务"
        @click="upload.clearFinished()"
      >
        清理
      </button>
      <button
        type="button"
        class="btn btn-ghost btn-xs btn-square"
        :title="upload.panelOpen ? '收起' : '展开'"
        :aria-label="upload.panelOpen ? '收起上传列表' : '展开上传列表'"
        @click="upload.panelOpen = !upload.panelOpen"
      >
        <Icon :name="upload.panelOpen ? 'chevron-down' : 'chevron-right'" :size="15" />
      </button>
    </div>

    <ul v-if="upload.panelOpen" class="max-h-72 divide-y divide-base-200 overflow-y-auto">
      <li v-for="item in upload.items" :key="item.uid" class="space-y-1.5 px-3 py-2">
        <div class="flex items-center gap-2">
          <Icon
            :name="
              item.status === 'done'
                ? 'check-circle'
                : item.status === 'error'
                  ? 'exclamation'
                  : item.status === 'canceled'
                    ? 'x-mark'
                    : item.instant
                      ? 'check-circle'
                      : 'document'
            "
            :size="16"
            :class="{
              'text-success': item.status === 'done' || item.instant,
              'text-error': item.status === 'error',
              'text-primary': isBusy(item) || item.status === 'queued',
              'text-base-content/40': item.status === 'canceled' || item.status === 'paused',
            }"
          />
          <div class="min-w-0 flex-1">
            <div class="truncate text-xs font-medium" :title="item.relativePath || item.name">
              {{ item.relativePath || item.name }}
            </div>
            <div class="flex items-center gap-1 text-[11px] text-base-content/50">
              <span>{{
                item.instant ? '秒传完成' : STATUS_LABEL[item.status] || item.status
              }}</span>
              <span v-if="item.status !== 'done' && !item.instant">
                · {{ formatBytes(item.uploadedBytes || 0) }} / {{ formatBytes(item.size) }}
              </span>
              <span v-if="item.instant" class="text-success">· 未占用上传流量</span>
            </div>
          </div>
          <div class="flex shrink-0 items-center gap-0.5">
            <button
              v-if="item.status === 'queued'"
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              title="暂停"
              aria-label="暂停上传"
              @click="upload.pause(item.uid)"
            >
              <Icon name="pause" :size="14" />
            </button>
            <button
              v-if="isBusy(item) && !item.paused"
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              title="暂停"
              aria-label="暂停上传"
              @click="upload.pause(item.uid)"
            >
              <Icon name="pause" :size="14" />
            </button>
            <button
              v-if="item.status === 'paused' || (isBusy(item) && item.paused)"
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              title="继续"
              aria-label="继续上传"
              @click="upload.resume(item.uid)"
            >
              <Icon name="play" :size="14" />
            </button>
            <button
              v-if="item.status === 'error'"
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              title="重试"
              aria-label="重试上传"
              @click="upload.retry(item.uid)"
            >
              <Icon name="refresh" :size="14" />
            </button>
            <button
              v-if="['queued', 'paused', 'error'].includes(item.status) || isBusy(item)"
              type="button"
              class="btn btn-ghost btn-xs btn-square text-error"
              title="取消"
              aria-label="取消上传"
              @click="upload.cancel(item.uid)"
            >
              <Icon name="x-mark" :size="14" />
            </button>
            <button
              v-if="['done', 'canceled', 'error'].includes(item.status)"
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              title="移除记录"
              aria-label="移除上传记录"
              @click="upload.dismiss(item.uid)"
            >
              <Icon name="trash" :size="14" />
            </button>
          </div>
        </div>

        <div
          v-if="item.status !== 'done' && !item.instant && item.status !== 'canceled'"
          class="flex items-center gap-2"
        >
          <progress
            class="progress progress-primary h-1.5 flex-1"
            :value="percent(item)"
            max="100"
          ></progress>
          <span class="w-9 text-right text-[10px] tabular-nums text-base-content/50">
            {{ percent(item) }}%
          </span>
        </div>
        <p v-if="item.error" class="text-[11px] text-error">{{ item.error }}</p>
      </li>
    </ul>
  </div>
</template>
