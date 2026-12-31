<script setup>
import { computed, ref, watch } from 'vue'
import { extractArchive, listTree } from '@/api/files'
import FolderTreePicker from '@/components/file/FolderTreePicker.vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 压缩包在线解压对话框：
 * - 选择目标文件夹（懒加载文件夹树，可选根目录）；
 * - 自定义新建文件夹名称（默认与压缩包同名，同名时后端自动追加序号，不覆盖既有内容）；
 * - 压缩包顶层只有一个非空文件夹时后端会自动去除该层，避免重复嵌套。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  file: { type: Object, default: null },
  /** 可选：当前压缩包统计（用于展示文件数与解压后大小）。 */
  info: { type: Object, default: null },
})

const emit = defineEmits(['cancel', 'done'])

const roots = ref([])
const loadingTree = ref(false)
const loadError = ref('')
const targetId = ref(0)
const targetName = ref('')
const submitting = ref(false)
const submitError = ref('')

const summaryText = computed(() => {
  const info = props.info
  if (!info) return ''
  const files = Number(info.total_entries || 0)
  return `共 ${files} 个文件`
})

function defaultFolderName(name = '') {
  const lower = String(name).toLowerCase()
  for (const suffix of ['.tar.gz', '.tgz', '.tar', '.zip']) {
    if (lower.endsWith(suffix) && name.length > suffix.length) {
      return name.slice(0, -suffix.length)
    }
  }
  return '解压文件'
}

async function loadRoots() {
  loadingTree.value = true
  loadError.value = ''
  roots.value = []
  try {
    const res = await listTree(0)
    roots.value = res.items || []
  } catch (err) {
    loadError.value = err?.message || '加载文件夹失败'
  } finally {
    loadingTree.value = false
  }
}

watch(
  () => props.open,
  (open) => {
    if (!open) return
    targetId.value = Number(props.file?.parent_id) || 0
    targetName.value = defaultFolderName(props.file?.name || '')
    submitError.value = ''
    submitting.value = false
    loadRoots()
  },
)

async function submit() {
  if (submitting.value || !props.file?.id) return
  const name = targetName.value.trim()
  if (!name) {
    submitError.value = '请输入解压后的文件夹名称'
    return
  }
  submitting.value = true
  submitError.value = ''
  try {
    const res = await extractArchive(props.file.id, {
      target_parent_id: targetId.value,
      target_name: name,
    })
    emit('done', res)
  } catch (err) {
    submitError.value = err?.message || '解压失败，请稍后重试'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true" aria-label="解压压缩包">
    <div class="modal-box max-w-md">
      <h3 class="flex items-center gap-2 text-lg font-semibold">
        <Icon name="archive" :size="20" class="text-warning" />
        解压到网盘
      </h3>
      <p class="mt-1 truncate text-xs text-base-content/60" :title="file?.name">
        {{ file?.name }}<span v-if="summaryText"> · {{ summaryText }}</span>
      </p>

      <div class="mt-3">
        <div class="mb-1.5 text-xs font-medium text-base-content/70">目标位置</div>
        <div class="max-h-56 overflow-auto rounded-box border border-base-300 bg-base-100 p-2">
          <div
            class="flex items-center gap-1.5 rounded px-2 py-1 text-sm hover:bg-base-200"
            :class="targetId === 0 ? 'bg-primary/10 text-primary' : ''"
          >
            <button
              type="button"
              class="flex flex-1 items-center gap-1.5 text-left"
              :disabled="submitting"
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
        <label
          class="mb-1.5 block text-xs font-medium text-base-content/70"
          for="extract-folder-name"
        >
          新建文件夹名称
        </label>
        <input
          id="extract-folder-name"
          v-model="targetName"
          type="text"
          class="input input-bordered input-sm w-full"
          maxlength="255"
          placeholder="请输入文件夹名称"
          :disabled="submitting"
          @keyup.enter="submit"
        />
        <p class="mt-1.5 text-xs leading-relaxed text-base-content/50">
          将在目标位置新建该文件夹；若同名会自动追加序号，不覆盖已有内容。压缩包顶层只有一个文件夹时会自动去除该层，避免重复嵌套。
        </p>
      </div>

      <p
        v-if="submitError"
        class="mt-2 rounded-box bg-error/10 px-3 py-2 text-xs text-error"
        role="alert"
      >
        {{ submitError }}
      </p>

      <div class="modal-action">
        <button
          class="btn btn-ghost btn-sm"
          type="button"
          :disabled="submitting"
          @click="emit('cancel')"
        >
          取消
        </button>
        <button
          class="btn btn-primary btn-sm gap-1"
          type="button"
          :disabled="submitting || loadingTree"
          @click="submit"
        >
          <span v-if="submitting" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="archive" :size="15" />
          开始解压
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!submitting && emit('cancel')"></div>
  </div>
</template>
