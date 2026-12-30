<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useFolderTreeStore } from '@/stores/folderTree'
import { usePrivacyStore } from '@/stores/privacy'
import { useToastStore } from '@/stores/toast'
import FolderTreeItem from '@/components/file/FolderTreeItem.vue'
import UnlockPrivacyDialog from '@/components/privacy/UnlockPrivacyDialog.vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 文件应用侧栏「文件夹」区块：Windows 资源管理器风格文件夹树。
 * - 根节点「全部文件」展开显示一级文件夹，其余文件夹默认折叠、按需懒加载；
 * - 与当前路由联动：进入子目录时自动展开祖先链并高亮，搜索视图不高亮；
 * - 已锁定的隐私空间：点击直接弹出解锁对话框，解锁成功后才进入目录；
 * - 已解锁的隐私空间：节点右侧提供快捷「上锁」按钮，可随时手动上锁。
 */
const route = useRoute()
const router = useRouter()
const tree = useFolderTreeStore()
const privacy = usePrivacyStore()
const toast = useToastStore()

const rootNode = { id: 0, name: '全部文件', kind: 'dir' }

// 仅「全部文件」目录浏览视图高亮（搜索 / 其他应用视图不高亮任何节点）
const activeId = computed(() => {
  if (route.path !== '/files' || route.query.search) return -1
  return Number(route.query.parent_id) || 0
})

const refreshing = computed(() => tree.loadingIds.has(0))

const unlockState = ref({ open: false, folderId: 0, folderName: '' })

function refresh() {
  tree.refresh()
}

function onRequestUnlock(node) {
  unlockState.value = {
    open: true,
    folderId: Number(node.id) || 0,
    folderName: node.name || '',
  }
}

function onUnlocked() {
  const folderId = unlockState.value.folderId
  unlockState.value.open = false
  if (!folderId) return
  // 刷新树中隐私节点的锁定标记，再进入该目录
  tree.invalidate()
  router.push({ path: '/files', query: { parent_id: String(folderId) } })
}

async function onLockNode(node) {
  try {
    await privacy.lock(node.id)
    toast.success(`已锁定「${node.name || '隐私空间'}」`)
    tree.invalidate()
  } catch (err) {
    toast.error(err?.message || '上锁失败')
  }
}

onMounted(() => {
  // 首次加载根目录一级文件夹；再次进入文件应用时后台刷新，保持与数据一致
  if (tree.isLoaded(0)) tree.refresh()
  else tree.loadChildren(0)
})
</script>

<template>
  <section class="border-b border-base-200 px-2 pt-2 pb-1" aria-label="文件夹树">
    <div class="flex items-center justify-between px-2 pb-1">
      <span class="text-[11px] font-semibold tracking-wide text-base-content/40 uppercase">
        文件夹
      </span>
      <button
        type="button"
        class="btn btn-ghost btn-xs h-5 min-h-0 px-1 text-base-content/50"
        title="刷新文件夹树"
        aria-label="刷新文件夹树"
        :disabled="refreshing"
        @click="refresh"
      >
        <Icon name="refresh" :size="12" :class="refreshing ? 'animate-spin' : ''" />
      </button>
    </div>
    <!-- 限制树高度：文件夹较多时内部滚动，避免侧栏过高挤压下方「我的标签」等内容 -->
    <ul
      role="tree"
      aria-label="文件夹树"
      class="max-h-[40vh] space-y-0.5 overflow-y-auto overscroll-contain pr-0.5 [scrollbar-width:thin]"
    >
      <FolderTreeItem
        :node="rootNode"
        :active-id="activeId"
        @unlock="onRequestUnlock"
        @lock="onLockNode"
      />
    </ul>

    <!-- 侧栏触发的解锁对话框：传送到 body，避免被浮层抽屉的层叠上下文遮挡 -->
    <Teleport to="body">
      <UnlockPrivacyDialog
        :open="unlockState.open"
        :folder-id="unlockState.folderId"
        :folder-name="unlockState.folderName"
        @close="unlockState.open = false"
        @unlocked="onUnlocked"
      />
    </Teleport>
  </section>
</template>
