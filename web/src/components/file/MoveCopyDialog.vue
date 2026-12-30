<script setup>
import { ref, watch } from 'vue'
import { listTree } from '@/api/files'
import FolderTreePicker from '@/components/file/FolderTreePicker.vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 移动 / 复制目标选择对话框（docs/05 §5.3）：懒加载文件夹树，可选根目录。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  mode: { type: String, default: 'move' },
  loading: { type: Boolean, default: false },
  disabledId: { type: Number, default: 0 },
})

const emit = defineEmits(['confirm', 'cancel'])

const roots = ref([])
const loadingTree = ref(false)
const loadError = ref('')
const targetId = ref(0)

async function loadRoots() {
  loadingTree.value = true
  loadError.value = ''
  targetId.value = 0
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
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    :aria-label="mode === 'move' ? '移动到' : '复制到'"
  >
    <div class="modal-box max-w-md">
      <h3 class="text-lg font-semibold">{{ mode === 'move' ? '移动到…' : '复制到…' }}</h3>
      <p class="mt-1 text-xs text-base-content/60">
        选择目标文件夹（{{
          mode === 'move'
            ? '移动为纯元数据操作，不搬移物理文件'
            : '复制复用同一物理对象，不重复占盘'
        }}）
      </p>

      <div class="mt-3 max-h-72 overflow-auto rounded-box border border-base-300 bg-base-100 p-2">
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
            :disabled-id="disabledId"
            @select="targetId = $event"
          />
          <p v-if="!roots.length" class="px-2 py-2 text-xs text-base-content/40">暂无子文件夹</p>
        </template>
      </div>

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
          class="btn btn-primary btn-sm"
          type="button"
          :disabled="loading || loadingTree"
          @click="emit('confirm', targetId)"
        >
          <span v-if="loading" class="loading loading-spinner loading-xs"></span>
          {{ mode === 'move' ? '移动到此处' : '复制到此处' }}
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!loading && emit('cancel')"></div>
  </div>
</template>
