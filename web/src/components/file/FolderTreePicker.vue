<script setup>
import { ref } from 'vue'
import { listTree } from '@/api/files'
import Icon from '@/components/common/Icon.vue'

/**
 * 移动 / 复制目标文件夹树节点：懒加载子文件夹（GET /files/tree?parent_id=）。
 */
defineOptions({ name: 'FolderTreePicker' })

const props = defineProps({
  node: { type: Object, required: true },
  selectedId: { type: Number, default: 0 },
  disabledId: { type: Number, default: 0 },
})

const emit = defineEmits(['select'])

const expanded = ref(false)
const loaded = ref(false)
const loading = ref(false)
const children = ref([])

async function toggle() {
  if (!expanded.value && !loaded.value) {
    loading.value = true
    try {
      const res = await listTree(props.node.id)
      children.value = res.items || []
      loaded.value = true
    } catch {
      children.value = []
    } finally {
      loading.value = false
    }
  }
  expanded.value = !expanded.value
}
</script>

<template>
  <div>
    <div
      class="flex items-center gap-1 rounded px-1 py-0.5 hover:bg-base-200"
      :class="selectedId === node.id ? 'bg-primary/10 text-primary' : ''"
    >
      <button
        type="button"
        class="btn btn-ghost btn-xs btn-square"
        :aria-label="expanded ? '折叠' : '展开'"
        @click.stop="toggle"
      >
        <span v-if="loading" class="loading loading-spinner loading-xs"></span>
        <Icon v-else :name="expanded ? 'chevron-down' : 'chevron-right'" :size="13" />
      </button>
      <button
        type="button"
        class="flex min-w-0 flex-1 items-center gap-1.5 truncate py-0.5 text-left text-sm"
        :disabled="node.id === disabledId"
        @click="emit('select', node.id)"
      >
        <Icon name="folder" :size="16" class="text-warning" />
        <span class="truncate">{{ node.name }}</span>
      </button>
    </div>
    <div v-if="expanded" class="ml-4 border-l border-base-200 pl-1">
      <FolderTreePicker
        v-for="child in children"
        :key="child.id"
        :node="child"
        :selected-id="selectedId"
        :disabled-id="disabledId"
        @select="emit('select', $event)"
      />
      <p v-if="loaded && !children.length" class="px-2 py-1 text-xs text-base-content/40">
        无子文件夹
      </p>
    </div>
  </div>
</template>
