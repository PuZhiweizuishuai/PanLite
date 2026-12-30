<script setup>
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useFolderTreeStore } from '@/stores/folderTree'
import { useUIStore } from '@/stores/ui'
import Icon from '@/components/common/Icon.vue'

/**
 * 侧栏文件夹树节点（递归）：Windows 资源管理器风格。
 * 点击箭头展开 / 折叠（懒加载子文件夹），点击名称进入目录；隐私空间节点显示锁标记：
 * - 已锁定：不展开子级，点击名称直接请求弹出解锁对话框（不解锁不进入）；
 * - 已解锁：显示快捷「上锁」按钮，可随时手动上锁。
 */
defineOptions({ name: 'FolderTreeItem' })

const props = defineProps({
  node: { type: Object, required: true },
  activeId: { type: Number, default: -1 },
})

const emit = defineEmits(['unlock', 'lock'])

const router = useRouter()
const tree = useFolderTreeStore()
const ui = useUIStore()

const nodeId = computed(() => Number(props.node.id) || 0)
const isRoot = computed(() => nodeId.value === 0)
const locked = computed(() => Boolean(props.node.privacy_locked))
const isPrivacy = computed(() => Boolean(props.node.is_privacy))

const children = computed(() => tree.childrenOf(nodeId.value))
const expanded = computed(() => tree.expandedIds.has(nodeId.value))
const loaded = computed(() => tree.loadedIds.has(nodeId.value))
const loading = computed(() => tree.loadingIds.has(nodeId.value))
const error = computed(() => tree.errors[nodeId.value] || '')
const isActive = computed(() => props.activeId === nodeId.value)

// 树内部滚动时，确保当前高亮节点处于可视区域内（不滚动整个页面）
const itemEl = ref(null)
function scrollActiveIntoView() {
  nextTick(() => {
    const el = itemEl.value
    if (!el || !isActive.value || !el.offsetParent) return
    el.scrollIntoView({ block: 'nearest' })
  })
}
watch(isActive, (active) => {
  if (active) scrollActiveIntoView()
})
onMounted(() => {
  if (isActive.value) scrollActiveIntoView()
})

// 未加载前无法确定是否有子文件夹，先保留箭头；已加载且为空则隐藏箭头（根节点保留）
const showToggle = computed(
  () => !locked.value && (isRoot.value || !loaded.value || children.value.length > 0),
)
const showChildren = computed(
  () =>
    expanded.value && !locked.value && (isRoot.value || !loaded.value || children.value.length > 0),
)

function toggle() {
  tree.toggle(nodeId.value)
}

function retry() {
  tree.loadChildren(nodeId.value, { force: true })
}

function openFolder() {
  ui.closeMobileSidebar()
  // 已锁定的隐私空间：不跳转，直接弹出解锁对话框；解锁成功后再进入目录
  if (locked.value) {
    emit('unlock', props.node)
    return
  }
  if (isActive.value) return
  const query = isRoot.value ? {} : { parent_id: String(nodeId.value) }
  router.push({ path: '/files', query })
}

function lockFolder() {
  emit('lock', props.node)
}
</script>

<template>
  <li
    ref="itemEl"
    role="treeitem"
    :aria-expanded="showToggle ? expanded : undefined"
    :aria-selected="isActive"
  >
    <div
      class="flex items-center gap-0.5 rounded-lg pr-1.5 text-sm transition-colors"
      :class="isActive ? 'bg-primary/10 font-medium text-primary' : 'hover:bg-base-200'"
    >
      <button
        v-if="showToggle"
        type="button"
        class="flex h-6 w-5 shrink-0 items-center justify-center rounded text-base-content/50 hover:bg-base-300/60 hover:text-base-content"
        :aria-label="expanded ? `折叠 ${node.name}` : `展开 ${node.name}`"
        :title="expanded ? '折叠' : '展开'"
        @click.stop="toggle"
      >
        <span v-if="loading" class="loading loading-spinner loading-xs"></span>
        <Icon v-else :name="expanded ? 'chevron-down' : 'chevron-right'" :size="13" />
      </button>
      <span v-else class="h-6 w-5 shrink-0" aria-hidden="true"></span>

      <button
        type="button"
        class="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 py-1 text-left"
        :title="locked ? `${node.name}（隐私空间已锁定）` : node.name"
        @click="openFolder"
      >
        <Icon v-if="locked" name="lock" :size="15" class="text-warning" />
        <Icon v-else-if="isPrivacy" name="unlock" :size="15" class="text-warning" />
        <Icon
          v-else
          :name="isRoot ? 'home' : 'folder'"
          :size="15"
          :class="isRoot ? '' : 'text-warning'"
        />
        <span class="truncate">{{ node.name }}</span>
        <span v-if="locked" class="ml-auto shrink-0 text-[11px] text-base-content/40">已锁定</span>
      </button>
      <!-- 已解锁的隐私空间：快捷手动上锁 -->
      <button
        v-if="isPrivacy && !locked"
        type="button"
        class="flex h-6 w-5 shrink-0 items-center justify-center rounded text-base-content/40 hover:bg-base-300/60 hover:text-warning"
        title="手动上锁"
        :aria-label="`上锁 ${node.name}`"
        @click.stop="lockFolder"
      >
        <Icon name="lock" :size="13" />
      </button>
    </div>

    <ul v-if="showChildren" role="group" class="ml-3 space-y-0.5 border-l border-base-200 pl-1">
      <template v-if="loaded">
        <FolderTreeItem
          v-for="child in children"
          :key="child.id"
          :node="child"
          :active-id="activeId"
          @unlock="emit('unlock', $event)"
          @lock="emit('lock', $event)"
        />
        <li v-if="isRoot && !children.length" class="px-2 py-1 text-xs text-base-content/40">
          暂无文件夹
        </li>
      </template>
      <li v-else-if="loading" class="px-2 py-1 text-xs text-base-content/40">加载中…</li>
      <li v-else-if="error" class="flex items-center gap-1 px-2 py-1 text-xs text-error">
        <span class="min-w-0 flex-1 truncate" :title="error">{{ error }}</span>
        <button type="button" class="link link-primary shrink-0 text-xs" @click.stop="retry">
          重试
        </button>
      </li>
    </ul>
  </li>
</template>
