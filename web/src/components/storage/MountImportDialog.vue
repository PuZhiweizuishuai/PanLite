<script setup>
import { ref, watch } from 'vue'
import { listTree } from '@/api/files'
import FolderTreePicker from '@/components/file/FolderTreePicker.vue'
import Icon from '@/components/common/Icon.vue'
import { formatBytes } from '@/utils/format'

/**
 * 「保存到我的文件」对话框：把挂载空间远端文件 / 文件夹导入「全部文件」VFS。
 * 选择目标文件夹（懒加载树，可选根目录）+ 同名冲突策略（重命名 / 覆盖 / 跳过；文件夹按递归规则处理）。
 * 点击保存后入队服务端后台传输任务立即返回，进度在右上角「传输列表」查看，无需停留在页面等待。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  /** 当前选中的远端条目 { name, path, size } */
  entry: { type: Object, default: null },
  loading: { type: Boolean, default: false },
})

const emit = defineEmits(['confirm', 'cancel'])

const roots = ref([])
const loadingTree = ref(false)
const loadError = ref('')
const targetId = ref(0)
const conflict = ref('rename')

async function loadRoots() {
  loadingTree.value = true
  loadError.value = ''
  targetId.value = 0
  conflict.value = 'rename'
  try {
    const res = await listTree(0)
    roots.value = res.items || []
  } catch (err) {
    loadError.value = err?.message || '加载文件夹失败'
    roots.value = []
  } finally {
    loadingTree.value = false
  }
}

watch(
  () => props.open,
  (open) => {
    if (open) loadRoots()
  },
)

function onConfirm() {
  if (props.loading) return
  emit('confirm', { parent_id: targetId.value, conflict: conflict.value })
}
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    aria-label="保存到我的文件"
  >
    <div class="modal-box max-w-lg">
      <h3 class="flex items-center gap-2 text-lg font-semibold">
        <Icon name="save" :size="18" class="text-primary" />
        保存到我的文件
      </h3>
      <p class="mt-1 text-xs leading-relaxed text-base-content/60">
        <template v-if="entry?.kind === 'dir'">
          将远端文件夹
          <span class="font-medium text-base-content/80">{{ entry?.name }}</span>
          及其全部内容（保留目录结构，含子文件夹）递归下载并保存到你的 PanLite
          服务器「全部文件」；逐个文件占用存储配额（相同内容自动去重），
          单个文件失败不会中断整个文件夹，完成后汇报成功 / 跳过 / 失败数量。
        </template>
        <template v-else>
          将远端文件
          <span class="font-medium text-base-content/80">{{ entry?.name }}</span>
          （{{ formatBytes(entry?.size || 0) }}）下载并保存到你的 PanLite
          服务器「全部文件」，占用你的存储配额（相同内容自动去重）。
        </template>
      </p>

      <div class="mt-3">
        <div class="mb-1 text-xs font-medium text-base-content/70">保存到文件夹</div>
        <div class="max-h-64 overflow-auto rounded-box border border-base-300 bg-base-100 p-2">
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
            class="flex items-center gap-2 px-2 py-3 text-xs text-base-content/50"
          >
            <span class="loading loading-spinner loading-xs"></span>
            正在加载文件夹…
          </div>
          <p v-else-if="loadError" class="px-2 py-3 text-xs text-error">{{ loadError }}</p>
          <template v-else>
            <FolderTreePicker
              v-for="folder in roots"
              :key="folder.id"
              :node="folder"
              :selected-id="targetId"
              :disabled-id="0"
              @select="targetId = $event"
            />
            <p v-if="!roots.length" class="px-2 py-2 text-xs text-base-content/40">暂无子文件夹</p>
          </template>
        </div>
      </div>

      <div class="mt-3">
        <div class="mb-1 text-xs font-medium text-base-content/70">同名处理（对文件夹及内部条目生效）</div>
        <div class="flex flex-col gap-1.5 text-sm">
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="conflict" type="radio" class="radio radio-sm" value="rename" />
            <span>自动重命名（推荐）：同名时新建带序号文件夹 / 文件，保留两者</span>
          </label>
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="conflict" type="radio" class="radio radio-sm" value="overwrite" />
            <span>覆盖：同名文件移入回收站（同名文件夹合并，内部文件按覆盖处理）</span>
          </label>
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="conflict" type="radio" class="radio radio-sm" value="skip" />
            <span>跳过：已存在的同名文件不再下载（同名文件夹合并，仅导入新增文件）</span>
          </label>
        </div>
      </div>

      <p class="mt-3 flex items-start gap-1.5 rounded-box bg-info/10 px-2.5 py-2 text-xs leading-relaxed text-base-content/70">
        <Icon name="transfer" :size="14" class="mt-0.5 shrink-0 text-info" />
        <span>
          点击保存后将在后台传输，大文件也无需等待：可随时在右上角「传输列表」查看进度、取消或重试，完成后自动通知。
        </span>
      </p>

      <div class="modal-action">
        <button
          class="btn btn-ghost btn-sm"
          type="button"
          :disabled="loading"
          @click="emit('cancel')"
        >
          取消
        </button>
        <button
          class="btn btn-primary btn-sm gap-1"
          type="button"
          :disabled="loading || loadingTree"
          @click="onConfirm"
        >
          <span v-if="loading" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="download" :size="14" />
          {{ loading ? '正在加入…' : '后台保存到此文件夹' }}
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!loading && emit('cancel')"></div>
  </div>
</template>
