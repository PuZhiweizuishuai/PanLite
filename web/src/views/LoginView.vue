<script setup>
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { fetchSystemInfo } from '@/api/system'
import { resetPassword, sendLoginEmailCode, sendPasswordResetCode } from '@/api/auth'
import { useUserStore } from '@/stores/user'
import { PROJECT_REPO_URL } from '@/utils/project'
import Icon from '@/components/common/Icon.vue'

/**
 * 登录 / 注册 / 找回密码页（BlankLayout，docs/05 §2 / §8）。
 * 注册模式由公开接口 /system/info 下发：open / invite / admin_only / closed。
 * 管理员开启邮箱服务（mail_enabled）后：开放「忘记密码」与「邮箱验证码」二次登录验证。
 */
const route = useRoute()
const router = useRouter()
const user = useUserStore()

const info = ref({
  site_name: 'PanLite',
  site_logo: '',
  version: '',
  register_mode: 'open',
  invite_required: false,
  password_min_length: 8,
  mail_enabled: false,
})

const activeTab = ref('login') // login | register | forgot
const loading = ref(false)
const error = ref('')
const notice = ref('')
const showPassword = ref(false)

const loginForm = reactive({ username: '', password: '', totp_code: '', email_code: '' })
const needsSecondFactor = ref(false) // 两步验证（后端返回 10004 时展开）
const secondFactorMethod = ref('totp') // totp（验证器动态码） | email（邮箱验证码）
const loginCodeMaskedEmail = ref('')
const loginCodeSent = ref(false)
const loginCodeSending = ref(false)
const loginCodeCooldown = ref(0)
let loginCodeTimer = null

const forgotForm = reactive({ identifier: '', code: '', password: '', confirm: '' })
const forgotSending = ref(false)
const forgotSubmitting = ref(false)
const forgotCodeSent = ref(false)
const forgotCooldown = ref(0)
let forgotTimer = null

const registerForm = reactive({
  username: '',
  nickname: '',
  email: '',
  password: '',
  confirm: '',
  invite_code: '',
})

const registerMode = computed(() => info.value.register_mode || 'open')
const registrationAllowed = computed(() => ['open', 'invite'].includes(registerMode.value))
const minPasswordLength = computed(() => Number(info.value.password_min_length) || 8)
const mailEnabled = computed(() => Boolean(info.value.mail_enabled))
const registerModeLabel = computed(() => {
  switch (registerMode.value) {
    case 'open':
      return '开放注册：可直接创建账号'
    case 'invite':
      return '邀请注册：需要填写管理员提供的邀请码'
    case 'admin_only':
      return '当前仅允许管理员创建账号'
    case 'closed':
    default:
      return '当前已关闭自助注册'
  }
})

function clearTimers() {
  if (loginCodeTimer) {
    clearInterval(loginCodeTimer)
    loginCodeTimer = null
  }
  if (forgotTimer) {
    clearInterval(forgotTimer)
    forgotTimer = null
  }
}

function resetSecondFactor() {
  needsSecondFactor.value = false
  secondFactorMethod.value = 'totp'
  loginForm.totp_code = ''
  loginForm.email_code = ''
  loginCodeMaskedEmail.value = ''
  loginCodeSent.value = false
  loginCodeCooldown.value = 0
  if (loginCodeTimer) {
    clearInterval(loginCodeTimer)
    loginCodeTimer = null
  }
}

function switchTab(tab) {
  if (tab === 'register' && !registrationAllowed.value) return
  activeTab.value = tab
  error.value = ''
  notice.value = ''
  if (tab !== 'login') resetSecondFactor()
}

function openForgot() {
  error.value = ''
  notice.value = ''
  forgotForm.identifier = loginForm.username.trim()
  forgotForm.code = ''
  forgotForm.password = ''
  forgotForm.confirm = ''
  forgotCodeSent.value = false
  forgotCooldown.value = 0
  activeTab.value = 'forgot'
}

function backToLogin() {
  activeTab.value = 'login'
  error.value = ''
  notice.value = ''
  if (forgotForm.identifier.trim()) loginForm.username = forgotForm.identifier.trim()
}

function startLoginCodeCooldown() {
  loginCodeCooldown.value = 60
  if (loginCodeTimer) clearInterval(loginCodeTimer)
  loginCodeTimer = setInterval(() => {
    loginCodeCooldown.value = Math.max(0, loginCodeCooldown.value - 1)
    if (loginCodeCooldown.value === 0) {
      clearInterval(loginCodeTimer)
      loginCodeTimer = null
    }
  }, 1000)
}

function startForgotCooldown() {
  forgotCooldown.value = 60
  if (forgotTimer) clearInterval(forgotTimer)
  forgotTimer = setInterval(() => {
    forgotCooldown.value = Math.max(0, forgotCooldown.value - 1)
    if (forgotCooldown.value === 0) {
      clearInterval(forgotTimer)
      forgotTimer = null
    }
  }, 1000)
}

async function afterAuth() {
  const rawRedirect = route.query.redirect
  const redirect =
    typeof rawRedirect === 'string' && rawRedirect.startsWith('/') && !rawRedirect.startsWith('//')
      ? rawRedirect
      : null

  if (user.mustChangePassword) {
    await router.replace({ path: '/settings/security', query: { force: '1' } })
    return
  }
  await router.replace(redirect || '/files')
}

async function handleLogin() {
  error.value = ''
  notice.value = ''
  if (!loginForm.username.trim() || !loginForm.password) {
    error.value = '请输入用户名或邮箱和密码'
    return
  }
  const totpCode = loginForm.totp_code.trim()
  const emailCode = loginForm.email_code.trim()
  if (needsSecondFactor.value) {
    if (secondFactorMethod.value === 'totp') {
      if (!/^\d{6}$/.test(totpCode)) {
        error.value = '请输入验证器 App 显示的 6 位动态验证码'
        return
      }
    } else if (!/^\d{6}$/.test(emailCode)) {
      error.value = '请输入邮箱收到的 6 位验证码'
      return
    }
  }
  loading.value = true
  try {
    await user.login({
      username: loginForm.username.trim(),
      password: loginForm.password,
      totp_code:
        needsSecondFactor.value && secondFactorMethod.value === 'totp' ? totpCode : undefined,
      email_code:
        needsSecondFactor.value && secondFactorMethod.value === 'email' ? emailCode : undefined,
    })
    await afterAuth()
  } catch (err) {
    if (err?.code === 10004) {
      // 需要两步验证：展开动态码 / 邮箱验证码输入
      needsSecondFactor.value = true
      error.value = err?.message || '该账号已开启两步验证，请输入验证码'
    } else if (err?.code === 10009 && needsSecondFactor.value) {
      error.value = err?.message || '验证码错误或已过期'
    } else {
      error.value = err?.message || '登录失败，请稍后重试'
    }
  } finally {
    loading.value = false
  }
}

async function handleSendLoginEmailCode() {
  error.value = ''
  notice.value = ''
  if (!loginForm.username.trim() || !loginForm.password) {
    error.value = '请先填写用户名或邮箱和密码'
    return
  }
  loginCodeSending.value = true
  try {
    const res = await sendLoginEmailCode({
      username: loginForm.username.trim(),
      password: loginForm.password,
    })
    loginCodeSent.value = true
    loginCodeMaskedEmail.value = res?.masked_email || ''
    startLoginCodeCooldown()
    notice.value = `验证码已发送至 ${loginCodeMaskedEmail.value || '账号绑定邮箱'}，10 分钟内有效`
  } catch (err) {
    error.value = err?.message || '验证码发送失败，请稍后重试'
  } finally {
    loginCodeSending.value = false
  }
}

async function handleSendForgotCode() {
  error.value = ''
  notice.value = ''
  const identifier = forgotForm.identifier.trim()
  if (!identifier) {
    error.value = '请输入用户名或绑定的邮箱'
    return
  }
  forgotSending.value = true
  try {
    await sendPasswordResetCode(identifier)
    forgotCodeSent.value = true
    startForgotCooldown()
    notice.value = '如果该账号已绑定邮箱，验证码已发送至邮箱，10 分钟内有效'
  } catch (err) {
    error.value = err?.message || '验证码发送失败，请稍后重试'
  } finally {
    forgotSending.value = false
  }
}

async function handleResetPassword() {
  error.value = ''
  notice.value = ''
  const identifier = forgotForm.identifier.trim()
  const code = forgotForm.code.trim()
  if (!identifier) {
    error.value = '请输入用户名或绑定的邮箱'
    return
  }
  if (!/^\d{6}$/.test(code)) {
    error.value = '请输入邮箱收到的 6 位验证码'
    return
  }
  if (forgotForm.password.length < minPasswordLength.value) {
    error.value = `密码长度至少 ${minPasswordLength.value} 位`
    return
  }
  if (forgotForm.password !== forgotForm.confirm) {
    error.value = '两次输入的密码不一致'
    return
  }
  forgotSubmitting.value = true
  try {
    await resetPassword({
      identifier,
      code,
      new_password: forgotForm.password,
    })
    await switchTab('login')
    loginForm.username = identifier
    loginForm.password = ''
    resetSecondFactor()
    notice.value = '密码已重置，请使用新密码登录'
  } catch (err) {
    error.value = err?.message || '重置密码失败，请稍后重试'
  } finally {
    forgotSubmitting.value = false
  }
}

async function handleRegister() {
  error.value = ''
  notice.value = ''
  const username = registerForm.username.trim()
  if (!username) {
    error.value = '请输入用户名'
    return
  }
  if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$/.test(username)) {
    error.value = '用户名需为 3-32 位字母、数字或 _ . -，且以字母或数字开头'
    return
  }
  if (registerForm.password.length < minPasswordLength.value) {
    error.value = `密码长度至少 ${minPasswordLength.value} 位`
    return
  }
  if (registerForm.password !== registerForm.confirm) {
    error.value = '两次输入的密码不一致'
    return
  }
  if (registerMode.value === 'invite' && !registerForm.invite_code.trim()) {
    error.value = '请输入邀请码'
    return
  }
  loading.value = true
  try {
    await user.register({
      username,
      password: registerForm.password,
      nickname: registerForm.nickname.trim(),
      email: registerForm.email.trim(),
      invite_code: registerMode.value === 'invite' ? registerForm.invite_code.trim() : '',
    })
    await afterAuth()
  } catch (err) {
    error.value = err?.message || '注册失败，请稍后重试'
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  try {
    const data = await fetchSystemInfo()
    if (data) info.value = { ...info.value, ...data }
  } catch {
    // 系统信息获取失败不阻塞登录；沿用默认值
  }
  if (route.query.tab === 'register') {
    activeTab.value = registrationAllowed.value ? 'register' : 'login'
  }
})

onBeforeUnmount(clearTimers)
</script>

<template>
  <div class="card w-full max-w-md border border-base-300 bg-base-100 shadow-sm">
    <div class="card-body gap-5">
      <div class="flex items-center gap-3">
        <span
          class="inline-flex h-10 w-10 items-center justify-center rounded-xl bg-primary text-primary-content"
        >
          <img
            v-if="info.site_logo"
            :src="info.site_logo"
            alt="站点 Logo"
            class="h-full w-full rounded-xl object-cover"
          />
          <Icon v-else name="folder" :size="22" />
        </span>
        <div class="min-w-0">
          <h1 class="truncate text-xl font-bold">{{ info.site_name || 'PanLite' }}</h1>
          <p class="text-xs text-base-content/60">
            {{ activeTab === 'forgot' ? '通过邮箱验证码找回密码' : '请登录以继续使用' }}
            <span v-if="activeTab !== 'forgot' && info.version" class="ml-1"
              >v{{ info.version }}</span
            >
          </p>
        </div>
      </div>

      <div v-if="activeTab !== 'forgot'" role="tablist" class="tabs tabs-box">
        <button
          role="tab"
          class="tab flex-1"
          :class="{ 'tab-active': activeTab === 'login' }"
          type="button"
          @click="switchTab('login')"
        >
          登录
        </button>
        <button
          role="tab"
          class="tab flex-1"
          :class="{ 'tab-active': activeTab === 'register' }"
          type="button"
          :disabled="!registrationAllowed"
          :title="registrationAllowed ? '注册新账号' : registerModeLabel"
          @click="switchTab('register')"
        >
          注册
        </button>
      </div>

      <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
        <Icon name="exclamation" :size="16" />
        <span>{{ error }}</span>
      </div>
      <div v-if="notice" role="status" class="alert alert-success alert-soft py-2 text-sm">
        <Icon name="check-circle" :size="16" />
        <span>{{ notice }}</span>
      </div>

      <!-- 登录 -->
      <form v-if="activeTab === 'login'" class="flex flex-col gap-3" @submit.prevent="handleLogin">
        <label class="fieldset">
          <span class="fieldset-legend text-xs">用户名或邮箱</span>
          <span class="input input-bordered flex w-full items-center gap-2">
            <Icon name="user" :size="16" class="opacity-60" />
            <input
              v-model="loginForm.username"
              type="text"
              class="grow"
              placeholder="输入用户名或邮箱"
              autocomplete="username"
              :disabled="loading"
            />
          </span>
        </label>

        <div class="fieldset">
          <span class="fieldset-legend flex w-full items-center justify-between text-xs">
            <span>密码</span>
            <button
              v-if="mailEnabled"
              type="button"
              class="link link-primary text-xs"
              @click="openForgot"
            >
              忘记密码？
            </button>
          </span>
          <span class="input input-bordered flex w-full items-center gap-2">
            <Icon name="lock" :size="16" class="opacity-60" />
            <input
              v-model="loginForm.password"
              :type="showPassword ? 'text' : 'password'"
              class="grow"
              placeholder="输入密码"
              autocomplete="current-password"
              :disabled="loading"
            />
            <button
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              :aria-label="showPassword ? '隐藏密码' : '显示密码'"
              @click="showPassword = !showPassword"
            >
              <Icon :name="showPassword ? 'eye-off' : 'eye'" :size="16" />
            </button>
          </span>
        </div>

        <div
          v-if="needsSecondFactor"
          class="flex flex-col gap-2 rounded-lg border border-base-300 bg-base-200/50 p-3"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="flex items-center gap-1 text-xs font-medium">
              <Icon name="shield" :size="14" />
              两步验证
            </span>
            <div v-if="mailEnabled" class="tabs tabs-box tabs-xs">
              <button
                type="button"
                class="tab"
                :class="{ 'tab-active': secondFactorMethod === 'totp' }"
                @click="secondFactorMethod = 'totp'"
              >
                验证器动态码
              </button>
              <button
                type="button"
                class="tab"
                :class="{ 'tab-active': secondFactorMethod === 'email' }"
                @click="secondFactorMethod = 'email'"
              >
                邮箱验证码
              </button>
            </div>
          </div>

          <template v-if="secondFactorMethod === 'totp'">
            <span class="input input-bordered flex w-full items-center gap-2">
              <Icon name="key" :size="16" class="opacity-60" />
              <input
                v-model="loginForm.totp_code"
                type="text"
                inputmode="numeric"
                maxlength="6"
                class="grow font-mono tracking-widest"
                placeholder="验证器 6 位动态码"
                autocomplete="one-time-code"
                :disabled="loading"
              />
            </span>
            <p class="text-xs text-base-content/60">
              打开验证器 App 获取 6 位动态验证码；若已开启邮箱二次验证，也可切换到「邮箱验证码」。
            </p>
          </template>
          <template v-else>
            <div class="flex gap-2">
              <span class="input input-bordered flex grow items-center gap-2">
                <Icon name="key" :size="16" class="opacity-60" />
                <input
                  v-model="loginForm.email_code"
                  type="text"
                  inputmode="numeric"
                  maxlength="6"
                  class="grow font-mono tracking-widest"
                  placeholder="6 位邮箱验证码"
                  autocomplete="one-time-code"
                  :disabled="loading"
                />
              </span>
              <button
                type="button"
                class="btn btn-outline shrink-0"
                :disabled="loginCodeSending || loginCodeCooldown > 0 || loading"
                @click="handleSendLoginEmailCode"
              >
                <span v-if="loginCodeSending" class="loading loading-spinner loading-xs"></span>
                {{
                  loginCodeCooldown > 0
                    ? `${loginCodeCooldown}s`
                    : loginCodeSent
                      ? '重新发送'
                      : '发送验证码'
                }}
              </button>
            </div>
            <p class="text-xs text-base-content/60">
              {{
                loginCodeMaskedEmail
                  ? `验证码已发送至 ${loginCodeMaskedEmail}，10 分钟内有效`
                  : '点击「发送验证码」，向账号绑定的邮箱接收 6 位验证码'
              }}
            </p>
          </template>
        </div>

        <button class="btn btn-primary mt-1 w-full" type="submit" :disabled="loading">
          <span v-if="loading" class="loading loading-spinner loading-xs"></span>
          {{ needsSecondFactor ? '验证并登录' : '登录' }}
        </button>
      </form>

      <!-- 找回密码（邮箱验证码） -->
      <form
        v-else-if="activeTab === 'forgot'"
        class="flex flex-col gap-3"
        @submit.prevent="handleResetPassword"
      >
        <p class="text-xs text-base-content/60">
          输入账号的用户名或绑定邮箱，通过邮箱验证码重置登录密码。
        </p>

        <label class="fieldset">
          <span class="fieldset-legend text-xs">用户名或邮箱</span>
          <span class="input input-bordered flex w-full items-center gap-2">
            <Icon name="user" :size="16" class="opacity-60" />
            <input
              v-model="forgotForm.identifier"
              type="text"
              class="grow"
              placeholder="输入用户名或绑定邮箱"
              autocomplete="username"
              :disabled="forgotSubmitting"
            />
          </span>
        </label>

        <div class="fieldset">
          <span class="fieldset-legend text-xs">邮箱验证码</span>
          <div class="flex gap-2">
            <span class="input input-bordered flex grow items-center gap-2">
              <Icon name="key" :size="16" class="opacity-60" />
              <input
                v-model="forgotForm.code"
                type="text"
                inputmode="numeric"
                maxlength="6"
                class="grow font-mono tracking-widest"
                placeholder="6 位验证码"
                autocomplete="one-time-code"
                :disabled="forgotSubmitting"
              />
            </span>
            <button
              type="button"
              class="btn btn-outline shrink-0"
              :disabled="forgotSending || forgotCooldown > 0 || forgotSubmitting"
              @click="handleSendForgotCode"
            >
              <span v-if="forgotSending" class="loading loading-spinner loading-xs"></span>
              {{
                forgotCooldown > 0
                  ? `${forgotCooldown}s`
                  : forgotCodeSent
                    ? '重新发送'
                    : '发送验证码'
              }}
            </button>
          </div>
        </div>

        <label class="fieldset">
          <span class="fieldset-legend text-xs">新密码（至少 {{ minPasswordLength }} 位）</span>
          <span class="input input-bordered flex w-full items-center gap-2">
            <Icon name="lock" :size="16" class="opacity-60" />
            <input
              v-model="forgotForm.password"
              :type="showPassword ? 'text' : 'password'"
              class="grow"
              placeholder="设置新密码"
              autocomplete="new-password"
              :disabled="forgotSubmitting"
            />
            <button
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              :aria-label="showPassword ? '隐藏密码' : '显示密码'"
              @click="showPassword = !showPassword"
            >
              <Icon :name="showPassword ? 'eye-off' : 'eye'" :size="16" />
            </button>
          </span>
        </label>

        <label class="fieldset">
          <span class="fieldset-legend text-xs">确认新密码</span>
          <span class="input input-bordered flex w-full items-center gap-2">
            <Icon name="shield" :size="16" class="opacity-60" />
            <input
              v-model="forgotForm.confirm"
              :type="showPassword ? 'text' : 'password'"
              class="grow"
              placeholder="再次输入新密码"
              autocomplete="new-password"
              :disabled="forgotSubmitting"
            />
          </span>
        </label>

        <button class="btn btn-primary mt-1 w-full" type="submit" :disabled="forgotSubmitting">
          <span v-if="forgotSubmitting" class="loading loading-spinner loading-xs"></span>
          重置密码
        </button>
        <button type="button" class="btn btn-ghost btn-sm w-full" @click="backToLogin">
          返回登录
        </button>
      </form>

      <!-- 注册 -->
      <template v-else>
        <div class="alert alert-info alert-soft py-2 text-xs">
          <Icon name="info" :size="16" />
          <span>{{ registerModeLabel }}</span>
        </div>
        <form class="flex flex-col gap-3" @submit.prevent="handleRegister">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">用户名</span>
            <span class="input input-bordered flex w-full items-center gap-2">
              <Icon name="user" :size="16" class="opacity-60" />
              <input
                v-model="registerForm.username"
                type="text"
                class="grow"
                placeholder="3-32 位字母、数字或 _ . -"
                autocomplete="username"
                :disabled="loading"
              />
            </span>
          </label>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">昵称（可选）</span>
              <input
                v-model="registerForm.nickname"
                type="text"
                class="input input-bordered w-full"
                placeholder="显示名称"
                :disabled="loading"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">邮箱（可选，用于找回密码）</span>
              <input
                v-model="registerForm.email"
                type="email"
                class="input input-bordered w-full"
                placeholder="name@example.com"
                autocomplete="email"
                :disabled="loading"
              />
            </label>
          </div>

          <label class="fieldset">
            <span class="fieldset-legend text-xs">密码（至少 {{ minPasswordLength }} 位）</span>
            <span class="input input-bordered flex w-full items-center gap-2">
              <Icon name="lock" :size="16" class="opacity-60" />
              <input
                v-model="registerForm.password"
                :type="showPassword ? 'text' : 'password'"
                class="grow"
                placeholder="设置密码"
                autocomplete="new-password"
                :disabled="loading"
              />
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                :aria-label="showPassword ? '隐藏密码' : '显示密码'"
                @click="showPassword = !showPassword"
              >
                <Icon :name="showPassword ? 'eye-off' : 'eye'" :size="16" />
              </button>
            </span>
          </label>

          <label class="fieldset">
            <span class="fieldset-legend text-xs">确认密码</span>
            <span class="input input-bordered flex w-full items-center gap-2">
              <Icon name="shield" :size="16" class="opacity-60" />
              <input
                v-model="registerForm.confirm"
                :type="showPassword ? 'text' : 'password'"
                class="grow"
                placeholder="再次输入密码"
                autocomplete="new-password"
                :disabled="loading"
              />
            </span>
          </label>

          <label v-if="registerMode === 'invite'" class="fieldset">
            <span class="fieldset-legend text-xs">邀请码</span>
            <span class="input input-bordered flex w-full items-center gap-2">
              <Icon name="key" :size="16" class="opacity-60" />
              <input
                v-model="registerForm.invite_code"
                type="text"
                class="grow"
                placeholder="输入邀请码"
                autocomplete="off"
                :disabled="loading"
              />
            </span>
          </label>

          <button class="btn btn-primary mt-1 w-full" type="submit" :disabled="loading">
            <span v-if="loading" class="loading loading-spinner loading-xs"></span>
            注册并登录
          </button>
        </form>
      </template>

      <p class="text-center text-xs text-base-content/50">
        {{ registrationAllowed ? '登录即表示你同意遵守站点使用规范' : registerModeLabel }}
      </p>

      <div
        class="flex flex-wrap items-center justify-center gap-x-4 gap-y-1 border-t border-base-200 pt-3 text-xs text-base-content/60"
      >
        <RouterLink to="/about" class="link link-hover inline-flex items-center gap-1">
          <Icon name="info" :size="14" />
          关于我们
        </RouterLink>
        <a
          :href="PROJECT_REPO_URL"
          target="_blank"
          rel="noopener noreferrer"
          class="link link-hover inline-flex items-center gap-1"
        >
          <Icon name="code" :size="14" />
          开源项目
          <Icon name="external" :size="12" />
        </a>
      </div>
    </div>
  </div>
</template>
