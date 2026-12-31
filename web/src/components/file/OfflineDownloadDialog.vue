<script setup>
import { computed, ref, watch } from 'vue'
import { listTree } from '@/api/files'
import { createOfflineTask, getOfflineAvailability, uploadOfflineTorrent } from '@/api/transfers'
import FolderTreePicker from '@/components/file/FolderTreePicker.vue'
import Icon from '@/components/common/Icon.vue'
import { useToastStore } from '@/stores/toast'
import { useTransfersStore } from '@/stores/transfers'
import { formatBytes } from '@/utils/format'

/**
 * 离线下载创建对话框（docs/05 §5.4）：
 * 支持磁力链 / HTTP 链接（仅 aria2）/ 种子文件；由服务端 aria2 或 qBittorrent 下载完成后
 * 自动保存到目标文件夹。入口仅对拥有 offline:use 权限的用户显示，可用性由管理后台开关与下载器配置决定。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  parentId: { type: Number, default: 0 },
})

const emit = defineEmits(['close'])

const toast = useToastStore()
const transfers = useTransfersStore()

const MAX_TORRENT_BYTES = 2 * 1024 * 1024
const SOURCE_OPTIONS = [
  { value: 'magnet', label: '磁力链接', icon: 'magnet' },
  { value: 'http', label: 'HTTP 链接', icon: 'link' },
  { value: 'torrent', label: '种子文件', icon: 'document' },
]

const availability = ref({
  enabled: false,
  configured: false,
  available: false,
  downloader: 'aria2',
  supports_http: true,
  supports_magnet: true,
  supports_torrent: true,
})
const checking = ref(false)
const availabilityError = ref('')
const sourceType = ref('magnet')
const source = ref('')
const torrentFile = ref(null)
const torrentInput = ref(null)
const conflict = ref('rename')
const targetId = ref(0)
const roots = ref([])
const loadingTree = ref(false)
const treeError = ref('')
const submitting = ref(false)

const downloaderLabel = computed(() =>
  availability.value.downloader === 'qbittorrent' ? 'qBittorrent' : 'aria2',
)

const supports = computed(() => ({
  magnet: availability.value.supports_magnet !== false,
  http: availability.value.supports_http !== false,
  torrent: availability.value.supports_torrent !== false,
}))

const available = computed(() => Boolean(availability.value.available))

const unavailableReason = computed(() => {
  if (availabilityError.value) return availabilityError.value
  if (checking.value) return '正在检查离线下载服务状态…'
  if (!availability.value.enabled) {
    return '离线下载功能未开启，请联系管理员在管理后台「系统设置 → 离线下载」中开启。'
  }
  if (!availability.value.configured) {
    return '管理员尚未配置可用的下载器（aria2 或 qBittorrent），暂时无法创建离线下载任务。'
  }
  if (!availability.value.available) return '离线下载服务暂时不可用，请稍后重试或联系管理员。'
  return ''
})

const supportsHint = computed(() => {
  if (sourceType.value === 'http' && !supports.value.http) {
    return `当前下载器 ${downloaderLabel.value} 不支持 HTTP 直链下载，请切换到磁力链接或种子文件（或由管理员改用 aria2）。`
  }
  if (sourceType.value === 'magnet' && !supports.value.magnet) {
    return `当前下载器 ${downloaderLabel.value} 不支持磁力链接。`
  }
  if (sourceType.value === 'torrent' && !supports.value.torrent) {
    return `当前下载器 ${downloaderLabel.value} 不支持种子文件。`
  }
  return ''
})

function resetForm() {
  sourceType.value = 'magnet'
  source.value = ''
  torrentFile.value = null
  if (torrentInput.value) torrentInput.value.value = ''
  conflict.value = 'rename'
  targetId.value = props.parentId || 0
  availabilityError.value = ''
}

async function loadAvailability() {
  checking.value = true
  availabilityError.value = ''
  try {
    const data = await getOfflineAvailability()
    availability.value = {
      enabled: Boolean(data?.enabled),
      configured: Boolean(data?.configured),
      available: Boolean(data?.available),
      downloader: data?.downloader || 'aria2',
      supports_http: data?.supports_http !== false,
      supports_magnet: data?.supports_magnet !== false,
      supports_torrent: data?.supports_torrent !== false,
    }
    // 当前来源类型不受支持时自动切到可用类型
    if (!supports.value[sourceType.value]) {
      const fallback = SOURCE_OPTIONS.find((opt) => supports.value[opt.value])
      if (fallback) sourceType.value = fallback.value
    }
  } catch (err) {
    availabilityError.value = err?.message || '获取离线下载服务状态失败'
  } finally {
    checking.value = false
  }
}

async function loadRoots() {
  loadingTree.value = true
  treeError.value = ''
  roots.value = []
  try {
    const res = await listTree(0)
    roots.value = res.items || []
  } catch (err) {
    treeError.value = err?.message || '加载文件夹失败'
  } finally {
    loadingTree.value = false
  }
}

watch(
  () => props.open,
  (open) => {
    if (!open) return
    resetForm()
    loadAvailability()
    loadRoots()
  },
)

function pickSourceType(value) {
  if (!supports.value[value]) return
  sourceType.value = value
}

function chooseTorrent() {
  if (!available.value) return
  torrentInput.value?.click()
}

function onTorrentChange(event) {
  const file = event.target.files?.[0] || null
  if (file && file.size > MAX_TORRENT_BYTES) {
    toast.error('种子文件不能超过 2MB')
    torrentFile.value = null
    event.target.value = ''
    return
  }
  torrentFile.value = file
}

function clearTorrent() {
  torrentFile.value = null
  if (torrentInput.value) torrentInput.value.value = ''
}

function close() {
  if (submitting.value) return
  emit('close')
}

async function submit() {
  if (!available.value) {
    toast.error(unavailableReason.value || '离线下载服务不可用')
    return
  }
  if (!supports.value[sourceType.value]) {
    toast.error(supportsHint.value || '当前下载器不支持所选来源类型')
    return
  }
  if (sourceType.value === 'magnet') {
    const value = source.value.trim()
    if (!value) {
      toast.error('请输入磁力链接')
      return
    }
    if (!/^magnet:\?/i.test(value) || !/[?&]xt=/i.test(value)) {
      toast.error('磁力链接格式不正确，应以 magnet:? 开头并包含 xt 参数')
      return
    }
  } else if (sourceType.value === 'http') {
    const value = source.value.trim()
    if (!value) {
      toast.error('请输入 HTTP 下载地址')
      return
    }
    if (!/^https?:\/\/[^\s]+$/i.test(value)) {
      toast.error('HTTP 下载地址格式不正确，需以 http:// 或 https:// 开头')
      return
    }
  } else if (sourceType.value === 'torrent') {
    if (!torrentFile.value) {
      toast.error('请选择 .torrent 种子文件')
      return
    }
    if (torrentFile.value.size > MAX_TORRENT_BYTES) {
      toast.error('种子文件不能超过 2MB')
      return
    }
  }

  submitting.value = true
  try {
    if (sourceType.value === 'torrent') {
      const formData = new FormData()
      formData.append('source_type', 'torrent')
      formData.append('torrent', torrentFile.value)
      formData.append('parent_id', String(targetId.value || 0))
      formData.append('conflict', conflict.value)
      await uploadOfflineTorrent(formData)
    } else {
      await createOfflineTask({
        source_type: sourceType.value,
        source: source.value.trim(),
        parent_id: targetId.value || 0,
        conflict: conflict.value,
      })
    }
    toast.success('离线下载任务已创建，可在传输列表查看进度')
    transfers.openPanel('offline')
    emit('close')
  } catch (err) {
    toast.error(err?.message || '创建离线下载任务失败')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    aria-label="创建离线下载任务"
  >
    <div class="modal-box max-w-lg">
      <div class="flex items-center gap-2">
        <span
          class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary"
        >
          <Icon name="cloud-download" :size="18" />
        </span>
        <div class="min-w-0 flex-1">
          <h3 class="text-base leading-6 font-semibold">离线下载</h3>
          <p class="text-xs text-base-content/55">
            服务端通过 {{ downloaderLabel }} 下载完成后自动保存到「全部文件」
          </p>
        </div>
        <button
          type="button"
          class="inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg text-base-content/55 transition-colors hover:bg-base-200 hover:text-base-content"
          title="关闭"
          aria-label="关闭离线下载对话框"
          :disabled="submitting"
          @click="close"
        >
          <Icon name="x-mark" :size="16" />
        </button>
      </div>

      <!-- 服务不可用提示 -->
      <div
        v-if="!available && !checking"
        role="alert"
        class="alert alert-warning alert-soft mt-3 py-2 text-xs"
      >
        <Icon name="exclamation" :size="16" />
        <span>{{ unavailableReason }}</span>
      </div>

      <!-- 来源类型切换 -->
      <div class="mt-4">
        <div class="text-xs font-medium text-base-content/70">下载来源</div>
        <div
          class="mt-1.5 grid grid-cols-3 gap-1 rounded-lg bg-base-200 p-1"
          role="tablist"
          aria-label="离线下载来源类型"
        >
          <button
            v-for="opt in SOURCE_OPTIONS"
            :key="opt.value"
            type="button"
            role="tab"
            :aria-selected="sourceType === opt.value"
            :disabled="!supports[opt.value] || submitting"
            class="flex cursor-pointer items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium transition-colors select-none disabled:cursor-not-allowed disabled:opacity-40"
            :class="
              sourceType === opt.value
                ? 'bg-base-100 text-primary shadow-sm'
                : 'text-base-content/60 hover:bg-base-300/70 hover:text-base-content'
            "
            :title="!supports[opt.value] ? `${downloaderLabel} 不支持此来源类型` : ''"
            @click="pickSourceType(opt.value)"
          >
            <Icon :name="opt.icon" :size="14" />
            <span>{{ opt.label }}</span>
          </button>
        </div>
        <p v-if="supportsHint" class="mt-1.5 text-xs text-warning">{{ supportsHint }}</p>
      </div>

      <!-- 来源输入 -->
      <div class="mt-3">
        <template v-if="sourceType === 'magnet'">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">磁力链接</span>
            <textarea
              v-model="source"
              rows="2"
              class="textarea textarea-bordered w-full font-mono text-xs"
              placeholder="magnet:?xt=urn:btih:..."
              maxlength="2048"
              :disabled="!available || submitting"
            ></textarea>
            <span class="text-xs text-base-content/50"
              >支持 BTIH / BTMR 等磁力链接，由下载器解析并下载全部文件</span
            >
          </label>
        </template>

        <template v-else-if="sourceType === 'http'">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">HTTP / HTTPS 下载地址</span>
            <input
              v-model="source"
              type="url"
              class="input input-bordered w-full font-mono text-xs"
              placeholder="https://example.com/file.zip"
              maxlength="2048"
              autocomplete="off"
              :disabled="!available || submitting"
            />
            <span class="flex items-center gap-1 text-xs text-base-content/50">
              <Icon name="info" :size="13" />
              仅 aria2 下载器支持 HTTP 直链（当前：{{ downloaderLabel }}）
            </span>
          </label>
        </template>

        <template v-else>
          <div class="fieldset">
            <span class="fieldset-legend text-xs">种子文件（.torrent，最大 2MB）</span>
            <input
              ref="torrentInput"
              type="file"
              accept=".torrent,application/x-bittorrent"
              class="hidden"
              aria-hidden="true"
              @change="onTorrentChange"
            />
            <div
              class="flex items-center gap-2 rounded-box border border-dashed border-base-300 bg-base-200/30 px-3 py-2.5"
            >
              <Icon name="document" :size="17" class="text-base-content/45" />
              <div class="min-w-0 flex-1">
                <p
                  v-if="torrentFile"
                  class="truncate text-xs font-medium"
                  :title="torrentFile.name"
                >
                  {{ torrentFile.name }}
                </p>
                <p v-else class="text-xs text-base-content/45">尚未选择种子文件</p>
                <p v-if="torrentFile" class="text-[11px] text-base-content/45">
                  {{ formatBytes(torrentFile.size) }}
                </p>
              </div>
              <button
                v-if="torrentFile"
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                title="清除已选种子"
                aria-label="清除已选种子"
                :disabled="submitting"
                @click="clearTorrent"
              >
                <Icon name="x-mark" :size="14" />
              </button>
              <button
                type="button"
                class="btn btn-outline btn-xs"
                :disabled="!available || submitting"
                @click="chooseTorrent"
              >
                选择文件
              </button>
            </div>
            <span class="text-xs text-base-content/50">
              种子内包含多个文件时，会自动在目标文件夹中创建根目录并还原原始目录结构
            </span>
          </div>
        </template>
      </div>

      <!-- 保存位置 -->
      <div class="mt-3">
        <div class="text-xs font-medium text-base-content/70">保存到文件夹</div>
        <div
          class="mt-1.5 max-h-44 overflow-auto rounded-box border border-base-300 bg-base-100 p-2"
        >
          <div
            class="flex items-center gap-1.5 rounded px-2 py-1 text-sm hover:bg-base-200"
            :class="targetId === 0 ? 'bg-primary/10 text-primary' : ''"
          >
            <button
              type="button"
              class="flex flex-1 items-center gap-1.5 text-left"
              @click="targetId = 0"
            >
              <Icon name="home" :size="16" />
              全部文件（根目录）
            </button>
          </div>
          <div
            v-if="loadingTree"
            class="flex items-center gap-2 px-2 py-2 text-xs text-base-content/50"
          >
            <span class="loading loading-spinner loading-xs"></span>
            正在加载文件夹…
          </div>
          <p v-else-if="treeError" class="px-2 py-2 text-xs text-error">{{ treeError }}</p>
          <template v-else>
            <FolderTreePicker
              v-for="folder in roots"
              :key="folder.id"
              :node="folder"
              :selected-id="targetId"
              @select="targetId = $event"
            />
          </template>
        </div>
      </div>

      <!-- 冲突策略 -->
      <div class="mt-3">
        <label class="fieldset">
          <span class="fieldset-legend text-xs">同名冲突处理</span>
          <select
            v-model="conflict"
            class="select select-bordered select-sm w-full"
            :disabled="!available || submitting"
          >
            <option value="rename">重命名保存（自动追加序号，保留双方）</option>
            <option value="overwrite">覆盖同名文件 / 文件夹</option>
            <option value="skip">跳过同名文件 / 文件夹</option>
          </select>
        </label>
      </div>

      <div class="modal-action">
        <button class="btn btn-ghost btn-sm" type="button" :disabled="submitting" @click="close">
          取消
        </button>
        <button
          class="btn btn-primary btn-sm"
          type="button"
          :disabled="!available || checking || submitting"
          @click="submit"
        >
          <span v-if="submitting" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="cloud-download" :size="15" />
          {{ submitting ? '正在创建…' : '开始离线下载' }}
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="close"></div>
  </div>
</template>
