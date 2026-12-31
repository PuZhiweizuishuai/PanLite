import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import * as authApi from '@/api/auth'
import * as userApi from '@/api/user'
import { setAccessToken } from '@/api/http'
import { resetPrivacySession } from '@/api/privacyToken'

/**
 * 当前用户会话与资料（docs/05 §3）。
 * - access token 只保存在内存（不持久化）；refresh token 由后端 httpOnly Cookie 持有。
 * - profile 包含资料、角色与权限点；页面按 hasPermission 控制入口与操作。
 */
export const useUserStore = defineStore('user', () => {
  const profile = ref(null)
  const token = ref('')
  const initialized = ref(false)
  const bootstrapping = ref(false)

  const user = computed(() => profile.value)
  const roles = computed(() => profile.value?.roles ?? [])
  const permissions = computed(() => profile.value?.permissions ?? [])
  const isAuthenticated = computed(() => Boolean(token.value && profile.value))
  const mustChangePassword = computed(() => Boolean(profile.value?.must_change_password))
  const displayName = computed(() => profile.value?.nickname || profile.value?.username || '')
  const homePath = computed(() => (mustChangePassword.value ? '/settings/security' : '/files'))
  const isAdmin = computed(() => hasPermission('user:manage') || hasPermission('role:manage'))
  // 即时聊天功能总开关（由超级管理员在管理后台控制，随个人资料下发）
  const chatEnabled = computed(() => Boolean(profile.value?.chat_enabled))
  // 直链分享功能总开关（管理员在管理后台开启后随个人资料下发；仍需具备 share:direct 独立权限）
  const shareDirectEnabled = computed(() => Boolean(profile.value?.share_direct_enabled))
  // 离线下载功能总开关（管理员在管理后台开启后随个人资料下发；仍需具备 offline:use 独立权限）
  const offlineEnabled = computed(() => Boolean(profile.value?.offline_enabled))
  const isSuperAdmin = computed(() => roles.value.some((role) => role?.name === 'super_admin'))

  function hasPermission(key) {
    return permissions.value.includes(key)
  }

  function hasAnyPermission(keys = []) {
    return keys.some((key) => hasPermission(key))
  }

  function setAuth(result) {
    token.value = result?.access_token || ''
    setAccessToken(token.value)
    profile.value = result?.user ?? null
  }

  function clearAuth() {
    token.value = ''
    setAccessToken('')
    profile.value = null
    resetPrivacySession()
  }

  function setProfile(next) {
    profile.value = next ?? null
  }

  /** 登录并写入会话（返回 AuthResult）。 */
  async function login(credentials) {
    const result = await authApi.login(credentials)
    setAuth(result)
    initialized.value = true
    return result
  }

  /** 注册并按注册模式自动登录（返回 AuthResult）。 */
  async function register(payload) {
    const result = await authApi.register(payload)
    setAuth(result)
    initialized.value = true
    return result
  }

  /** 使用 httpOnly Cookie 刷新会话（refresh 轮换）。 */
  async function refreshSession() {
    const result = await authApi.refresh()
    setAuth(result)
    initialized.value = true
    return result
  }

  /**
   * 应用启动 / 路由守卫调用：尝试用 refresh Cookie 恢复会话。
   * 无有效会话时清空状态并标记已初始化，不抛出异常。
   */
  async function bootstrap() {
    if (initialized.value) return isAuthenticated.value
    if (bootstrapping.value) {
      // 极少见：并发守卫同时触发，等待当前刷新结束后直接读取状态
      while (bootstrapping.value) {
        await new Promise((resolve) => setTimeout(resolve, 20))
      }
      return isAuthenticated.value
    }
    bootstrapping.value = true
    try {
      await refreshSession()
      return true
    } catch {
      clearAuth()
      initialized.value = true
      return false
    } finally {
      bootstrapping.value = false
    }
  }

  /** 退出登录：吊销服务端会话并清理本地状态。 */
  async function logout() {
    if (token.value) {
      try {
        await authApi.logout()
      } catch {
        // 网络异常或令牌已失效时仍清理本地会话，refresh Cookie 失效由服务端/后续登录兜底
      }
    }
    clearAuth()
    initialized.value = true
  }

  /** 重新拉取当前用户资料（含角色与权限点）。 */
  async function fetchProfile() {
    const next = await userApi.fetchMe()
    profile.value = next
    return next
  }

  async function updateProfile(payload) {
    const next = await userApi.updateMe(payload)
    profile.value = next
    return next
  }

  async function updatePreferences(payload) {
    const next = await userApi.updatePreferences(payload)
    profile.value = next
    return next
  }

  async function uploadAvatar(file) {
    const next = await userApi.uploadAvatar(file)
    profile.value = next
    return next
  }

  async function changePassword(payload) {
    await userApi.changePassword(payload)
    return fetchProfile()
  }

  return {
    profile,
    token,
    initialized,
    bootstrapping,
    user,
    roles,
    permissions,
    isAuthenticated,
    mustChangePassword,
    displayName,
    homePath,
    isAdmin,
    chatEnabled,
    shareDirectEnabled,
    offlineEnabled,
    isSuperAdmin,
    hasPermission,
    hasAnyPermission,
    setAuth,
    clearAuth,
    setProfile,
    login,
    register,
    refreshSession,
    bootstrap,
    logout,
    fetchProfile,
    updateProfile,
    updatePreferences,
    uploadAvatar,
    changePassword,
  }
})
