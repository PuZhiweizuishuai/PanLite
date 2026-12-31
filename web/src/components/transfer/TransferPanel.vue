<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { onClickOutside } from '@vueuse/core'
import Icon from '@/components/common/Icon.vue'
import { useUploadStore } from '@/stores/upload'
import { useTransfersStore } from '@/stores/transfers'
import { useUserStore } from '@/stores/user'
import { formatBytes } from '@/utils/format'
import TransferTaskItem from './TransferTaskItem.vue'

/**
 * 传输列表弹框（docs/05 §4.2，对标百度网盘）：顶栏右上角入口展开，分为
 * - 上传任务：本地电脑 → 全部文件（浏览器分片上传队列）+ 全部文件 → 挂载空间（服务端后台导出）；
 * - 下载任务：挂载空间 → 全部文件（服务端后台导入）；
 * - 离线下载：磁力链 / HTTP / 种子由 aria2 或 qBittorrent 下载后导入全部文件（需独立权限）。
 * 服务端任务点击保存后即入队后台执行，此处轮询展示进度，支持取消 / 重试 / 移除 / 清理。
 */
const upload = useUploadStore()
const transfers = useTransfersStore()
const user = useUserStore()
const panelRef = ref(null)

// 点击弹框外部关闭（顶栏入口按钮除外，避免「关闭后立即被 toggle 重新打开」）
onClickOutside(
  panelRef,
  () => {
    if (transfers.panelOpen) transfers.closePanel()
  },
  { ignore: ['[data-transfer-toggle]'] },
)

// 本地上传入队时自动展开传输列表并切到上传分栏
watch(
  () => upload.items.length,
  (len, old) => {
    if (len > (old || 0)) transfers.openPanel('upload')
  },
)

function onKeydown(e) {
  if (e.key === 'Escape' && transfers.panelOpen) transfers.closePanel()
}
watch(
  () => transfers.panelOpen,
  (open) => {
    if (open) document.addEventListener('keydown', onKeydown)
    else document.removeEventListener('keydown', onKeydown)
  },
)
onBeforeUnmount(() => document.removeEventListener('keydown', onKeydown))

const uploadCount = computed(() => upload.items.length + transfers.exportItems.length)
const downloadCount = computed(() => transfers.importItems.length)
const offlineCount = computed(() => transfers.offlineItems.length)
// 离线下载为独立权限：管理员已开启离线下载功能，且（有 offline:use 权限或存在历史离线任务）时显示分栏
const showOfflineTab = computed(
  () =>
    user.offlineEnabled &&
    (user.hasPermission('offline:use') ||
      transfers.offlineItems.length > 0 ||
      transfers.offlineActive > 0),
)
watch(showOfflineTab, (show) => {
  if (!show && transfers.activeTab === 'offline') transfers.activeTab = 'download'
})
const busyTotal = computed(() => upload.activeCount + upload.pendingCount + transfers.activeCount)
const summary = computed(() =>
  busyTotal.value > 0 ? `${busyTotal.value} 个任务进行中` : '暂无进行中的任务',
)
const hasFinished = computed(
  () =>
    upload.items.some((it) => ['done', 'error', 'canceled'].includes(it.status)) ||
    transfers.hasFinished,
)

function clearFinished() {
  upload.clearFinished()
  transfers.clearFinished()
}

// ---------- 本地上传任务（沿用原上传管理器语义） ----------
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

function percent(item) {
  return Math.max(0, Math.min(100, Math.round(item.progress || 0)))
}

function isBusy(item) {
  return ['hashing', 'initing', 'uploading', 'merging'].includes(item.status)
}

function uploadIcon(item) {
  if (item.status === 'done') return 'check-circle'
  if (item.status === 'error') return 'exclamation'
  if (item.status === 'canceled') return 'x-mark'
  return 'document'
}

function uploadToneClass(item) {
  if (item.status === 'done' || item.instant) return 'bg-success/10 text-success'
  if (item.status === 'error') return 'bg-error/10 text-error'
  if (item.status === 'canceled' || item.status === 'paused')
    return 'bg-base-200 text-base-content/40'
  return 'bg-primary/10 text-primary'
}

const ACTION_BTN =
  'inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors'
</script>

<template>
  <div
    v-if="transfers.panelOpen"
    ref="panelRef"
    class="fixed top-14 right-2 z-[70] flex max-h-[min(42rem,calc(100vh-4.5rem))] w-[32rem] max-w-[calc(100vw-1rem)] flex-col overflow-hidden rounded-box border border-base-300 bg-base-100 text-base-content shadow-2xl ring-1 ring-black/5 sm:right-4"
    role="dialog"
    aria-label="传输列表"
  >
    <!-- 头部：图标 + 标题 / 进行中摘要 + 清理 / 关闭 -->
    <div class="flex shrink-0 items-center gap-2.5 border-b border-base-300 px-4 py-3">
      <span
        class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary"
      >
        <Icon name="transfer" :size="18" />
      </span>
      <div class="min-w-0 flex-1">
        <div class="truncate text-sm leading-5 font-semibold">传输列表</div>
        <div class="truncate text-[11px] leading-4 text-base-content/55">{{ summary }}</div>
      </div>
      <button
        v-if="hasFinished"
        type="button"
        class="inline-flex h-7 cursor-pointer items-center rounded-lg px-2 text-xs font-medium text-base-content/60 transition-colors hover:bg-base-200 hover:text-base-content"
        title="清理已完成 / 失败 / 已取消的记录"
        @click="clearFinished"
      >
        清理
      </button>
      <button
        type="button"
        class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-base-200 hover:text-base-content"
        title="关闭传输列表"
        aria-label="关闭传输列表"
        @click="transfers.closePanel()"
      >
        <Icon name="x-mark" :size="16" />
      </button>
    </div>

    <!-- 分栏切换：分段式 tab（悬停手掌光标 + 高亮，激活态白底主色） -->
    <div class="shrink-0 border-b border-base-200 bg-base-200/40 px-3 py-2">
      <div
        class="grid gap-1 rounded-lg bg-base-200 p-1"
        :class="showOfflineTab ? 'grid-cols-3' : 'grid-cols-2'"
        role="tablist"
        aria-label="传输任务分类"
      >
        <button
          type="button"
          role="tab"
          :aria-selected="transfers.activeTab === 'upload'"
          class="flex cursor-pointer items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-[13px] font-medium transition-colors select-none"
          :class="
            transfers.activeTab === 'upload'
              ? 'bg-base-100 text-primary shadow-sm'
              : 'text-base-content/60 hover:bg-base-300/70 hover:text-base-content'
          "
          @click="transfers.activeTab = 'upload'"
        >
          <Icon name="upload" :size="15" />
          <span>上传任务</span>
          <span
            v-if="uploadCount"
            class="min-w-4 rounded-full px-1.5 text-center text-[10px] leading-4 font-semibold tabular-nums"
            :class="
              transfers.activeTab === 'upload'
                ? 'bg-primary/10 text-primary'
                : 'bg-base-300 text-base-content/55'
            "
          >
            {{ uploadCount }}
          </span>
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="transfers.activeTab === 'download'"
          class="flex cursor-pointer items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-[13px] font-medium transition-colors select-none"
          :class="
            transfers.activeTab === 'download'
              ? 'bg-base-100 text-primary shadow-sm'
              : 'text-base-content/60 hover:bg-base-300/70 hover:text-base-content'
          "
          @click="transfers.activeTab = 'download'"
        >
          <Icon name="download" :size="15" />
          <span>下载任务</span>
          <span
            v-if="downloadCount"
            class="min-w-4 rounded-full px-1.5 text-center text-[10px] leading-4 font-semibold tabular-nums"
            :class="
              transfers.activeTab === 'download'
                ? 'bg-primary/10 text-primary'
                : 'bg-base-300 text-base-content/55'
            "
          >
            {{ downloadCount }}
          </span>
        </button>
        <button
          v-if="showOfflineTab"
          type="button"
          role="tab"
          :aria-selected="transfers.activeTab === 'offline'"
          class="flex cursor-pointer items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-[13px] font-medium transition-colors select-none"
          :class="
            transfers.activeTab === 'offline'
              ? 'bg-base-100 text-primary shadow-sm'
              : 'text-base-content/60 hover:bg-base-300/70 hover:text-base-content'
          "
          @click="transfers.activeTab = 'offline'"
        >
          <Icon name="cloud-download" :size="15" />
          <span>离线下载</span>
          <span
            v-if="offlineCount"
            class="min-w-4 rounded-full px-1.5 text-center text-[10px] leading-4 font-semibold tabular-nums"
            :class="
              transfers.activeTab === 'offline'
                ? 'bg-primary/10 text-primary'
                : 'bg-base-300 text-base-content/55'
            "
          >
            {{ offlineCount }}
          </span>
        </button>
      </div>
    </div>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <!-- 上传任务：本地分片上传 + 服务端导出到挂载空间 -->
      <template v-if="transfers.activeTab === 'upload'">
        <ul v-if="upload.items.length" class="divide-y divide-base-200">
          <li
            v-for="item in upload.items"
            :key="item.uid"
            class="flex flex-col gap-1.5 px-4 py-3 transition-colors hover:bg-base-200/50"
          >
            <div class="flex items-center gap-2.5">
              <span
                class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg"
                :class="uploadToneClass(item)"
              >
                <Icon :name="uploadIcon(item)" :size="17" />
              </span>
              <div class="min-w-0 flex-1">
                <div
                  class="truncate text-[13px] leading-5 font-medium"
                  :title="item.relativePath || item.name"
                >
                  {{ item.relativePath || item.name }}
                </div>
                <div
                  class="mt-0.5 flex items-center gap-1 text-[11px] leading-4 text-base-content/55"
                >
                  <span class="shrink-0">{{
                    item.instant ? '秒传完成' : STATUS_LABEL[item.status] || item.status
                  }}</span>
                  <span v-if="item.status !== 'done' && !item.instant" class="truncate">
                    · {{ formatBytes(item.uploadedBytes || 0) }} / {{ formatBytes(item.size) }}
                  </span>
                  <span v-if="item.instant" class="shrink-0 text-success">· 未占用上传流量</span>
                </div>
              </div>
              <div class="flex shrink-0 items-center gap-0.5">
                <button
                  v-if="item.status === 'queued' || (isBusy(item) && !item.paused)"
                  type="button"
                  :class="[ACTION_BTN, 'hover:bg-primary/10 hover:text-primary']"
                  title="暂停"
                  aria-label="暂停上传"
                  @click="upload.pause(item.uid)"
                >
                  <Icon name="pause" :size="15" />
                </button>
                <button
                  v-if="item.status === 'paused' || (isBusy(item) && item.paused)"
                  type="button"
                  :class="[ACTION_BTN, 'hover:bg-primary/10 hover:text-primary']"
                  title="继续"
                  aria-label="继续上传"
                  @click="upload.resume(item.uid)"
                >
                  <Icon name="play" :size="15" />
                </button>
                <button
                  v-if="item.status === 'error'"
                  type="button"
                  :class="[ACTION_BTN, 'hover:bg-primary/10 hover:text-primary']"
                  title="重试"
                  aria-label="重试上传"
                  @click="upload.retry(item.uid)"
                >
                  <Icon name="refresh" :size="15" />
                </button>
                <button
                  v-if="['queued', 'paused', 'error'].includes(item.status) || isBusy(item)"
                  type="button"
                  :class="[ACTION_BTN, 'hover:bg-error/10 hover:text-error']"
                  title="取消"
                  aria-label="取消上传"
                  @click="upload.cancel(item.uid)"
                >
                  <Icon name="x-mark" :size="15" />
                </button>
                <button
                  v-if="['done', 'canceled', 'error'].includes(item.status)"
                  type="button"
                  :class="[ACTION_BTN, 'hover:bg-base-300 hover:text-base-content']"
                  title="移除记录"
                  aria-label="移除上传记录"
                  @click="upload.dismiss(item.uid)"
                >
                  <Icon name="trash" :size="15" />
                </button>
              </div>
            </div>
            <div
              v-if="item.status !== 'done' && !item.instant && item.status !== 'canceled'"
              class="flex items-center gap-2 pl-[2.875rem]"
            >
              <progress
                class="progress progress-primary h-1.5 flex-1"
                :value="percent(item)"
                max="100"
              ></progress>
              <span class="w-9 shrink-0 text-right text-[11px] tabular-nums text-base-content/55">
                {{ percent(item) }}%
              </span>
            </div>
            <p v-if="item.error" class="pl-[2.875rem] text-[11px] leading-4 break-all text-error">
              {{ item.error }}
            </p>
          </li>
        </ul>

        <ul
          v-if="transfers.exportItems.length"
          class="divide-y divide-base-200"
          :class="{ 'border-t border-base-200': upload.items.length }"
        >
          <TransferTaskItem v-for="it in transfers.exportItems" :key="`srv-${it.id}`" :task="it" />
        </ul>

        <div
          v-if="!upload.items.length && !transfers.exportItems.length"
          class="flex flex-col items-center justify-center gap-2 px-4 py-12 text-center"
        >
          <span
            class="flex h-12 w-12 items-center justify-center rounded-full bg-base-200 text-base-content/35"
          >
            <Icon name="upload" :size="22" />
          </span>
          <p class="text-xs text-base-content/45">暂无上传任务</p>
          <p class="text-[11px] text-base-content/35">
            在「全部文件」上传文件，或上传到挂载空间后，任务会显示在这里
          </p>
        </div>
      </template>

      <!-- 下载任务：挂载空间保存到全部文件（服务端后台导入） -->
      <template v-else-if="transfers.activeTab === 'download'">
        <ul v-if="transfers.importItems.length" class="divide-y divide-base-200">
          <TransferTaskItem v-for="it in transfers.importItems" :key="`srv-${it.id}`" :task="it" />
        </ul>
        <div v-else class="flex flex-col items-center justify-center gap-2 px-4 py-12 text-center">
          <span
            class="flex h-12 w-12 items-center justify-center rounded-full bg-base-200 text-base-content/35"
          >
            <Icon name="download" :size="22" />
          </span>
          <p class="text-xs text-base-content/45">暂无下载任务</p>
          <p class="text-[11px] text-base-content/35">
            在挂载空间点击「保存到我的文件」后，任务会显示在这里
          </p>
        </div>
      </template>

      <!-- 离线下载：磁力链 / HTTP / 种子由 aria2 或 qBittorrent 下载后导入全部文件 -->
      <template v-else>
        <ul v-if="transfers.offlineItems.length" class="divide-y divide-base-200">
          <TransferTaskItem v-for="it in transfers.offlineItems" :key="`srv-${it.id}`" :task="it" />
        </ul>
        <div v-else class="flex flex-col items-center justify-center gap-2 px-4 py-12 text-center">
          <span
            class="flex h-12 w-12 items-center justify-center rounded-full bg-base-200 text-base-content/35"
          >
            <Icon name="cloud-download" :size="22" />
          </span>
          <p class="text-xs text-base-content/45">暂无离线下载任务</p>
          <p class="text-[11px] text-base-content/35">
            在「全部文件」点击「离线下载」，创建磁力链 / HTTP / 种子任务后，进度会显示在这里
          </p>
        </div>
      </template>
    </div>
  </div>
</template>
