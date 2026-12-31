<script setup>
import { computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { useMediaQuery } from '@vueuse/core'
import { useRoute } from 'vue-router'
import { useUIStore } from '@/stores/ui'
import { useUserStore } from '@/stores/user'
import { useTagsStore } from '@/stores/tags'
import { useStoragesStore } from '@/stores/storages'
import { useChatStore } from '@/stores/chat'
import Icon from '@/components/common/Icon.vue'
import AppHeader from '@/components/layout/AppHeader.vue'
import FolderTreeNav from '@/components/file/FolderTreeNav.vue'
import UploadManager from '@/components/upload/UploadManager.vue'
import SidebarStorage from '@/components/layout/SidebarStorage.vue'

/**
 * 主布局（对标 Nextcloud）：全局顶栏承载应用切换（全部文件 / 便签），
 * 左侧导航仅在文件应用内展示（最近使用 / 收藏 / 标签 / 共享 / 隐私空间 / 回收站）；
 * 桌面端侧栏可折叠，窄屏（<md）改为顶栏按钮触发的浮层抽屉；
 * 便签页使用自身列表侧栏，个人设置页独立展示内容区。
 */
const ui = useUIStore()
const user = useUserStore()
const tagsStore = useTagsStore()
const storages = useStoragesStore()
const chatStore = useChatStore()
const route = useRoute()

const showFilesSidebar = computed(() => route.meta?.app === 'files')

// 桌面端才折叠侧栏；窄屏始终展开为抽屉，避免图标态在手机上不可用
const isDesktop = useMediaQuery('(min-width: 768px)')
const sidebarCollapsed = computed(() => isDesktop.value && ui.sidebarCollapsed)

// 文件应用侧栏导航（按权限点控制入口）
const shareNavAvailable = computed(() => user.hasAnyPermission(['share:read', 'share:create']))
const navItems = computed(() => [
  {
    key: 'all',
    label: '全部文件',
    icon: 'folder',
    to: '/files',
    available: true,
    collapsedOnly: true,
  },
  { key: 'recent', label: '最近使用', icon: 'clock', to: '/recent', available: true },
  { key: 'starred', label: '收藏', icon: 'star', to: '/starred', available: true },
  { key: 'tags', label: '标签', icon: 'tag', to: '/tags', available: true },
  {
    key: 'shares',
    label: '共享',
    icon: 'share',
    to: '/shares',
    available: shareNavAvailable.value,
    reason: '当前账号没有共享权限',
    children: [
      { key: 'shares', label: '我分享的', to: '/shares' },
      { key: 'shared-with-me', label: '共享给我', to: '/shared-with-me' },
    ],
  },
  { key: 'privacy', label: '隐私空间', icon: 'lock', to: '/privacy', available: true },
  { key: 'trash', label: '回收站', icon: 'trash', to: '/trash', available: true },
])

const sidebarTags = computed(() => tagsStore.items.slice(0, 8))

// 挂载空间：用户个人存储中启用且支持直览的 S3 / OpenList / WebDAV 挂载，独立于「全部文件」
const mountedSpaces = computed(() =>
  storages.items.filter(
    (it) =>
      it.personal &&
      (it.driver === 's3' || it.driver === 'openlist' || it.driver === 'webdav') &&
      it.status === 'active',
  ),
)

function mountIcon(space) {
  return space.driver === 'openlist' || space.driver === 'webdav' ? 'link' : 'database'
}

function mountTitle(space) {
  const cfg = space.config || {}
  if (space.driver === 'openlist' || space.driver === 'webdav') {
    const base = cfg.base_url || ''
    const mount = cfg.mount_path || space.root_path || ''
    return [space.name, base, mount ? `挂载 ${mount}` : ''].filter(Boolean).join(' · ')
  }
  const bucket = cfg.bucket ? `/${cfg.bucket}` : ''
  const prefix = cfg.path_prefix || space.root_path || ''
  return [space.name, `${cfg.endpoint || ''}${bucket}`, prefix ? `前缀 ${prefix}` : '']
    .filter(Boolean)
    .join(' · ')
}

function isActive(item) {
  if (item.key === 'all') return route.path === '/files' && !route.query.search
  if (item.key === 'tags') return route.path === '/tags'
  if (item.key === 'shares') {
    return route.path === '/shares' || route.path === '/shared-with-me'
  }
  return route.path === item.to
}

onMounted(() => {
  if (user.isAuthenticated) {
    tagsStore.load()
    storages.load()
    // 聊天总开关开启且具备权限时：初始化会话列表与 WebSocket（全局维持，顶栏可显示未读角标）
    if (user.chatEnabled && user.hasPermission('chat:read')) {
      chatStore.loadConversations()
      chatStore.ensureConnected()
    }
  }
  window.addEventListener('keydown', onKeydown)
  // 网络恢复 / 标签页重新可见时立即恢复聊天连接（不等退避定时器）
  window.addEventListener('online', onChatResume)
  document.addEventListener('visibilitychange', onChatResume)
})

watch(
  () => route.fullPath,
  () => {
    if (user.isAuthenticated && route.meta?.app === 'files') storages.load()
  },
)
watch(
  () => user.isAuthenticated,
  (authed) => {
    if (authed) {
      storages.load()
      if (user.chatEnabled && user.hasPermission('chat:read')) {
        chatStore.loadConversations()
        chatStore.ensureConnected()
      }
    } else {
      storages.reset()
      chatStore.reset()
    }
  },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('online', onChatResume)
  document.removeEventListener('visibilitychange', onChatResume)
})

// 窄屏抽屉：切换路由、回到桌面宽度或按 Esc 时自动收起
watch(
  () => route.fullPath,
  () => ui.closeMobileSidebar(),
)
watch(isDesktop, (desktop) => {
  if (desktop) ui.closeMobileSidebar()
})

function onKeydown(e) {
  if (e.key === 'Escape' && ui.mobileSidebarOpen) ui.closeMobileSidebar()
}

function onChatResume() {
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
  if (user.isAuthenticated && user.chatEnabled && user.hasPermission('chat:read')) {
    chatStore.resume()
  }
}
</script>

<template>
  <div class="flex h-full flex-col bg-base-200 text-base-content">
    <AppHeader :sidebar-toggle="showFilesSidebar" />

    <div class="flex min-h-0 flex-1">
      <!-- 窄屏抽屉遮罩（顶栏以下区域） -->
      <div
        v-if="showFilesSidebar && ui.mobileSidebarOpen"
        class="fixed inset-x-0 top-14 bottom-0 z-30 bg-black/30 md:hidden"
        @click="ui.closeMobileSidebar()"
      ></div>

      <!-- 文件应用导航：桌面端 w-64 / 折叠 w-16；窄屏为顶栏按钮触发的浮层抽屉 -->
      <aside
        v-if="showFilesSidebar"
        class="shrink-0 flex-col border-r border-base-300 bg-base-100 transition-[width] duration-200"
        :class="[
          ui.mobileSidebarOpen
            ? 'fixed top-14 bottom-0 left-0 z-40 flex w-64 max-w-[80vw] shadow-xl md:static md:max-w-none md:shadow-none'
            : 'hidden md:flex',
          sidebarCollapsed ? 'md:w-16' : 'md:w-64',
        ]"
      >
        <nav class="min-h-0 flex-1 overflow-y-auto" aria-label="文件应用导航">
          <!-- 文件夹树（Windows 资源管理器风格，位于导航顶部；仅展开态侧栏显示） -->
          <FolderTreeNav v-if="!sidebarCollapsed" />

          <ul class="menu w-full gap-0.5 p-2">
            <template v-for="item in navItems" :key="item.key">
              <li v-if="!item.collapsedOnly || sidebarCollapsed">
                <template v-if="item.available">
                  <RouterLink
                    :to="item.to"
                    v-tooltip:right="sidebarCollapsed ? item.label : ''"
                    :class="[
                      sidebarCollapsed ? 'justify-center px-0' : '',
                      { 'menu-active': isActive(item) && !item.children },
                    ]"
                    :aria-label="item.label"
                  >
                    <Icon :name="item.icon" />
                    <span v-if="!sidebarCollapsed">{{ item.label }}</span>
                  </RouterLink>
                  <!-- 子导航：共享 → 我分享的 / 共享给我 -->
                  <ul
                    v-if="item.children && !sidebarCollapsed"
                    class="mt-0.5 ml-5 space-y-0.5 border-l border-base-300 pl-1.5"
                  >
                    <li v-for="child in item.children" :key="child.key">
                      <RouterLink
                        :to="child.to"
                        class="py-1.5 text-sm"
                        :class="{ 'menu-active': route.path === child.to }"
                        :title="child.label"
                      >
                        <span class="text-[13px]">{{ child.label }}</span>
                      </RouterLink>
                    </li>
                  </ul>
                </template>
                <a
                  v-else
                  v-tooltip:right="`${item.label}（${item.reason || '暂不可用'}）`"
                  class="menu-disabled"
                  :class="sidebarCollapsed ? 'justify-center px-0' : ''"
                  aria-disabled="true"
                >
                  <Icon :name="item.icon" />
                  <span v-if="!sidebarCollapsed">{{ item.label }}</span>
                </a>
              </li>
            </template>
          </ul>

          <!-- 挂载空间：个人 S3 / OpenList 远端既有内容直览（与全部文件区分） -->
          <div v-if="!sidebarCollapsed" class="mt-1 border-t border-base-200 px-2 pt-2">
            <div class="flex items-center justify-between px-2 pb-1">
              <span class="text-[11px] font-semibold tracking-wide text-base-content/40 uppercase">
                挂载空间
              </span>
              <RouterLink to="/settings/storage" class="link-hover text-[11px] text-primary">
                管理
              </RouterLink>
            </div>
            <ul v-if="mountedSpaces.length" class="menu w-full gap-0.5 p-0">
              <li v-for="space in mountedSpaces" :key="space.id">
                <RouterLink
                  :to="`/mounts/${space.id}`"
                  class="py-1.5"
                  :class="{ 'menu-active': route.path === `/mounts/${space.id}` }"
                  :title="mountTitle(space)"
                >
                  <Icon :name="mountIcon(space)" :size="16" class="text-primary" />
                  <span class="min-w-0 flex-1 truncate text-sm">{{ space.name }}</span>
                </RouterLink>
              </li>
            </ul>
            <p v-else class="px-3 py-1.5 text-xs text-base-content/40">
              {{ storages.loading && !storages.loaded ? '加载中…' : '暂无挂载空间' }}
            </p>
          </div>

          <!-- 折叠态侧栏：仅显示挂载空间图标入口 -->
          <div
            v-if="sidebarCollapsed && mountedSpaces.length"
            class="mt-1 border-t border-base-200 px-2 pt-2"
          >
            <ul class="menu w-full gap-0.5 p-0">
              <li v-for="space in mountedSpaces" :key="`collapsed-${space.id}`">
                <RouterLink
                  :to="`/mounts/${space.id}`"
                  v-tooltip:right="mountTitle(space)"
                  class="justify-center px-0"
                  :class="{ 'menu-active': route.path === `/mounts/${space.id}` }"
                  :aria-label="`挂载空间 ${space.name}`"
                >
                  <Icon :name="mountIcon(space)" :size="18" />
                </RouterLink>
              </li>
            </ul>
          </div>

          <!-- 标签快捷入口 -->
          <div v-if="!sidebarCollapsed" class="mt-1 border-t border-base-200 px-2 pt-2">
            <div class="flex items-center justify-between px-2 pb-1">
              <span class="text-[11px] font-semibold tracking-wide text-base-content/40 uppercase">
                我的标签
              </span>
              <RouterLink to="/tags" class="link-hover text-[11px] text-primary">管理</RouterLink>
            </div>
            <ul v-if="sidebarTags.length" class="menu w-full gap-0.5 p-0">
              <li v-for="tag in sidebarTags" :key="tag.id">
                <RouterLink
                  :to="`/tags/${tag.id}`"
                  class="py-1.5"
                  :class="{ 'menu-active': route.path === `/tags/${tag.id}` }"
                  :title="`${tag.name}（${tag.file_count}）`"
                >
                  <span
                    class="inline-block h-2.5 w-2.5 shrink-0 rounded-full"
                    :style="{ backgroundColor: tag.color || '#0082c9' }"
                  ></span>
                  <span class="min-w-0 flex-1 truncate text-sm">{{ tag.name }}</span>
                  <span class="text-[11px] text-base-content/45">{{ tag.file_count }}</span>
                </RouterLink>
              </li>
            </ul>
            <p v-else class="px-3 py-1.5 text-xs text-base-content/40">暂无标签</p>
          </div>
        </nav>

        <!-- 底部存储空间使用进度（对标 Nextcloud） -->
        <SidebarStorage v-if="!sidebarCollapsed" />
      </aside>

      <!-- 中央内容区 -->
      <main class="min-w-0 flex-1 overflow-auto">
        <RouterView />
      </main>
    </div>

    <UploadManager />
  </div>
</template>
