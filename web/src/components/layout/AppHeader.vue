<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useMediaQuery } from '@vueuse/core'
import { useRoute, useRouter } from 'vue-router'
import { useUIStore } from '@/stores/ui'
import { useUserStore } from '@/stores/user'
import { useTagsStore } from '@/stores/tags'
import { useFolderTreeStore } from '@/stores/folderTree'
import { useUploadStore } from '@/stores/upload'
import { useTransfersStore } from '@/stores/transfers'
import { useChatStore } from '@/stores/chat'
import { filterAdminSections } from '@/utils/adminSections'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import TransferPanel from '@/components/transfer/TransferPanel.vue'

/**
 * 全局顶栏（对标 Nextcloud 顶栏布局）：品牌 / 应用切换（全部文件、便签）/ 全局搜索 /
 * 传输列表（对标百度网盘右上角入口）/ 主题 / 账号菜单。
 * 导航与操作项只保留图标，功能说明通过 `v-tooltip` 悬浮提示呈现；管理后台等独立页面复用同一顶栏。
 */
const props = defineProps({
  /** 是否显示文件应用侧栏开关（仅文件应用页面需要；桌面端折叠侧栏，窄屏展开导航抽屉） */
  sidebarToggle: { type: Boolean, default: false },
})

const ui = useUIStore()
const user = useUserStore()
const tagsStore = useTagsStore()
const folderTree = useFolderTreeStore()
const upload = useUploadStore()
const transfers = useTransfersStore()
const chatStore = useChatStore()
const route = useRoute()
const router = useRouter()

// 传输列表角标：本地上传（进行中 + 排队）+ 服务端导入 / 导出进行中任务
const transferBadge = computed(
  () => upload.activeCount + upload.pendingCount + transfers.activeCount,
)

// 登录后恢复后台传输任务状态（刷新页面后仍能看到进行中任务与角标）
onMounted(() => {
  if (user.isAuthenticated) transfers.refresh()
})
watch(
  () => user.isAuthenticated,
  (authed) => {
    if (authed) transfers.refresh()
    else transfers.reset()
  },
)

const loggingOut = ref(false)
const searchKeyword = ref('')

// 侧栏开关：桌面端折叠侧栏，窄屏（<md）展开导航抽屉
const isDesktop = useMediaQuery('(min-width: 768px)')
const sidebarToggleLabel = computed(() => {
  if (!isDesktop.value) return ui.mobileSidebarOpen ? '收起导航菜单' : '打开导航菜单'
  return ui.sidebarCollapsed ? '展开侧栏' : '折叠侧栏'
})

function toggleSidebar() {
  if (isDesktop.value) ui.toggleSidebar()
  else ui.toggleMobileSidebar()
}

// 顶栏应用入口的激活态由路由 meta.app 决定（文件应用包含全部文件 / 最近 / 收藏 / 标签 / 共享 / 隐私空间 / 回收站）
const isFilesApp = computed(() => route.meta?.app === 'files')
const isNotesApp = computed(() => route.meta?.app === 'notes')
const noteAvailable = computed(() => user.hasPermission('note:read'))
// 聊天入口位于便签之后：需超级管理员开启聊天总开关（chat_enabled）且具备 chat:read 权限
const isChatApp = computed(() => route.meta?.app === 'chat')
const chatAvailable = computed(() => user.chatEnabled && user.hasPermission('chat:read'))

const adminPath = computed(() => {
  const first = filterAdminSections((permission) => user.hasPermission(permission))[0]
  return first ? `/admin/${first.key}` : ''
})

// 顶栏全局搜索关键字与路由同步（/files?search=xxx）
watch(
  () => route.query.search,
  (value) => {
    searchKeyword.value = value ? String(value) : ''
  },
  { immediate: true },
)

function appEntryClass(active) {
  return active
    ? 'bg-white/10 text-primary-content'
    : 'text-primary-content/80 hover:bg-white/10 hover:text-primary-content'
}

function submitSearch() {
  const kw = searchKeyword.value.trim()
  if (!kw) return
  router.push({ path: '/files', query: { search: kw } })
}

function clearSearch() {
  searchKeyword.value = ''
  if (route.query.search) {
    router.push({ path: '/files' })
  }
}

async function handleLogout() {
  if (loggingOut.value) return
  loggingOut.value = true
  try {
    await user.logout()
    tagsStore.reset()
    folderTree.reset()
    upload.reset()
    transfers.reset()
    chatStore.reset()
    await router.replace('/login')
  } finally {
    loggingOut.value = false
  }
}
</script>

<template>
  <header
    class="navbar h-14 min-h-14 shrink-0 gap-1 border-b border-black/10 bg-primary px-2 py-0 text-primary-content sm:gap-2 sm:px-3"
  >
    <!-- 顶栏左侧：侧栏开关 + 品牌 + 应用入口（图标 + 悬浮提示） -->
    <div class="flex min-w-0 flex-1 items-center gap-0.5 sm:gap-1.5">
      <button
        v-if="props.sidebarToggle"
        v-tooltip="sidebarToggleLabel"
        class="inline-flex h-9 w-9 shrink-0 cursor-pointer items-center justify-center rounded-lg transition-colors hover:bg-white/15 active:bg-white/20"
        type="button"
        :aria-label="sidebarToggleLabel"
        @click="toggleSidebar"
      >
        <Icon name="menu" />
      </button>
      <RouterLink
        to="/files"
        class="flex shrink-0 items-center gap-2 rounded-lg px-1 py-1 transition-colors hover:bg-white/10"
        aria-label="PanLite 首页"
      >
        <!-- <span class="inline-flex h-7 w-7 items-center justify-center rounded-lg bg-white/20">
          <Icon name="folder" :size="18" />
        </span> -->
        <span class="hidden text-lg font-bold tracking-tight sm:inline">PanLite</span>
      </RouterLink>

      <nav class="ml-1 flex h-14 items-stretch gap-0.5" aria-label="应用导航">
        <RouterLink
          to="/files"
          v-tooltip="'全部文件'"
          class="relative flex h-full w-11 items-center justify-center transition-colors"
          :class="appEntryClass(isFilesApp)"
          aria-label="全部文件"
          :aria-current="isFilesApp ? 'page' : undefined"
        >
          <Icon name="folder" :size="20" />
          <span
            v-if="isFilesApp"
            class="absolute inset-x-2 bottom-0 h-[3px] rounded-t-sm bg-primary-content"
          ></span>
        </RouterLink>
        <RouterLink
          v-if="noteAvailable"
          to="/notes"
          v-tooltip="'便签'"
          class="relative flex h-full w-11 items-center justify-center transition-colors"
          :class="appEntryClass(isNotesApp)"
          aria-label="便签"
          :aria-current="isNotesApp ? 'page' : undefined"
        >
          <Icon name="note" :size="20" />
          <span
            v-if="isNotesApp"
            class="absolute inset-x-2 bottom-0 h-[3px] rounded-t-sm bg-primary-content"
          ></span>
        </RouterLink>
        <RouterLink
          v-if="chatAvailable"
          to="/chat"
          v-tooltip="'聊天'"
          class="relative flex h-full w-11 items-center justify-center transition-colors"
          :class="appEntryClass(isChatApp)"
          aria-label="聊天"
          :aria-current="isChatApp ? 'page' : undefined"
        >
          <span class="relative inline-flex">
            <Icon name="chat" :size="20" />
            <span
              v-if="chatStore.unreadTotal > 0"
              class="absolute -top-1.5 -right-2 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-error px-1 text-[10px] leading-none font-semibold text-error-content"
            >
              {{ chatStore.unreadTotal > 99 ? '99+' : chatStore.unreadTotal }}
            </span>
          </span>
          <span
            v-if="isChatApp"
            class="absolute inset-x-2 bottom-0 h-[3px] rounded-t-sm bg-primary-content"
          ></span>
        </RouterLink>
      </nav>
    </div>

    <!-- 顶栏中部：全局搜索 -->
    <div class="hidden min-w-0 max-w-md flex-1 md:flex">
      <form class="w-full" role="search" @submit.prevent="submitSearch">
        <label
          class="input input-sm flex w-full items-center gap-2 rounded-full border-0 bg-base-100 text-base-content shadow-sm"
        >
          <Icon name="search" :size="16" class="text-base-content/50" />
          <input
            v-model="searchKeyword"
            type="search"
            class="grow bg-transparent"
            placeholder="搜索文件名 / 备注 / 标签，回车搜索"
            aria-label="全局搜索"
          />
          <button
            v-if="searchKeyword"
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            aria-label="清除搜索"
            @click="clearSearch"
          >
            <Icon name="x-mark" :size="13" />
          </button>
        </label>
      </form>
    </div>

    <!-- 顶栏右侧：传输列表 + 主题切换 + 用户菜单（图标 + 悬浮提示） -->
    <div class="flex flex-1 items-center justify-end gap-0.5 sm:gap-1">
      <button
        v-if="user.isAuthenticated"
        data-transfer-toggle
        v-tooltip="'传输列表'"
        class="relative inline-flex h-9 w-9 shrink-0 cursor-pointer items-center justify-center rounded-lg text-primary-content transition-colors hover:bg-white/15 active:bg-white/20"
        type="button"
        aria-label="传输列表"
        @click="transfers.togglePanel()"
      >
        <Icon name="transfer" />
        <span
          v-if="transferBadge > 0"
          class="absolute -top-0.5 -right-0.5 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-error px-1 text-[10px] leading-none font-semibold text-error-content"
        >
          {{ transferBadge > 99 ? '99+' : transferBadge }}
        </span>
      </button>
      <button
        v-tooltip="ui.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题'"
        class="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-primary-content transition-colors hover:bg-white/15 active:bg-white/20"
        type="button"
        :aria-label="ui.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题'"
        @click="ui.toggleTheme()"
      >
        <Icon :name="ui.theme === 'dark' ? 'sun' : 'moon'" />
      </button>

      <div v-if="user.isAuthenticated" class="dropdown dropdown-end">
        <div
          v-tooltip="user.displayName ? `账号菜单 · ${user.displayName}` : '账号菜单'"
          tabindex="0"
          role="button"
          class="flex h-9 w-9 cursor-pointer items-center justify-center rounded-full transition-colors hover:bg-white/15"
          aria-label="用户菜单"
        >
          <span class="inline-flex rounded-full ring-2 ring-primary-content/70">
            <UserAvatar :user="user.user" :size="28" />
          </span>
        </div>
        <ul
          tabindex="0"
          class="dropdown-content menu z-50 mt-2 w-56 rounded-box border border-base-300 bg-base-100 p-2 text-base-content shadow-lg"
        >
          <li class="menu-title">
            <span class="truncate">{{ user.user?.username }}</span>
          </li>
          <li>
            <RouterLink to="/settings/profile">
              <Icon name="user" :size="16" />
              个人设置
            </RouterLink>
          </li>
          <li v-if="adminPath">
            <RouterLink :to="adminPath">
              <Icon name="settings" :size="16" />
              管理后台
            </RouterLink>
          </li>
          <li>
            <button type="button" :disabled="loggingOut" @click="handleLogout">
              <span v-if="loggingOut" class="loading loading-spinner loading-xs"></span>
              <Icon v-else name="logout" :size="16" />
              退出登录
            </button>
          </li>
        </ul>
      </div>
    </div>

    <!-- 传输列表弹框（fixed 定位于顶栏下方右侧，随顶栏在所有布局可用） -->
    <TransferPanel v-if="user.isAuthenticated" />
  </header>
</template>
