import { defineStore } from 'pinia'
import { ref } from 'vue'

/**
 * UI 偏好：主题、侧栏折叠（docs/05 §3）。
 * 仅持久化 UI 偏好；access token 不入库（见 docs/07 §2.2）。
 */
export const useUIStore = defineStore(
  'ui',
  () => {
    /** @type {import('vue').Ref<'panlite' | 'dark'>} */
    const theme = ref('panlite')
    const sidebarCollapsed = ref(false)
    /** 窄屏（<md）文件应用导航抽屉开关，仅运行期状态，不持久化 */
    const mobileSidebarOpen = ref(false)

    function applyTheme() {
      document.documentElement.setAttribute('data-theme', theme.value)
    }

    function setTheme(next) {
      theme.value = next === 'dark' ? 'dark' : 'panlite'
      applyTheme()
    }

    function toggleTheme() {
      setTheme(theme.value === 'panlite' ? 'dark' : 'panlite')
    }

    function toggleSidebar() {
      sidebarCollapsed.value = !sidebarCollapsed.value
    }

    function toggleMobileSidebar() {
      mobileSidebarOpen.value = !mobileSidebarOpen.value
    }

    function closeMobileSidebar() {
      mobileSidebarOpen.value = false
    }

    return {
      theme,
      sidebarCollapsed,
      mobileSidebarOpen,
      applyTheme,
      setTheme,
      toggleTheme,
      toggleSidebar,
      toggleMobileSidebar,
      closeMobileSidebar,
    }
  },
  {
    persist: {
      key: 'panlite-ui',
      pick: ['theme', 'sidebarCollapsed'],
    },
  },
)
