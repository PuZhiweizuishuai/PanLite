import { createApp } from 'vue'
import { createPinia } from 'pinia'
import piniaPluginPersistedstate from 'pinia-plugin-persistedstate'

import App from './App.vue'
import router from './router'
import { setAuthExpiredHandler } from './api/http'
import { tooltip } from './directives/tooltip'
import { useUIStore } from './stores/ui'
import { useUserStore } from './stores/user'
import './styles/main.css'

const pinia = createPinia()
pinia.use(piniaPluginPersistedstate)

const app = createApp(App)
app.use(pinia)
app.use(router)
app.directive('tooltip', tooltip)

// 挂载前恢复主题，避免首屏闪烁
useUIStore(pinia).applyTheme()

// 刷新失败 / 会话失效：清空内存 token 并回到登录页（保留当前地址用于登录后跳回）
setAuthExpiredHandler(() => {
  const userStore = useUserStore(pinia)
  userStore.clearAuth()
  const current = router.currentRoute.value
  if (current.name !== 'login') {
    router.replace({ name: 'login', query: { redirect: current.fullPath } })
  }
})

app.mount('#app')
