<script setup>
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  deleteSession,
  disable2FA,
  disableEmail2FA,
  enable2FA,
  enableEmail2FA,
  fetchLoginHistory,
  fetchSessions,
  sendEmail2FACode,
  setup2FA,
} from '@/api/user'
import { fetchSystemInfo } from '@/api/system'
import { useUserStore } from '@/stores/user'
import { useToastStore } from '@/stores/toast'
import { formatDateTime } from '@/utils/format'
import QRCode from 'qrcode'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import AppPagination from '@/components/common/AppPagination.vue'

/**
 * 账号安全 Tab：修改密码（强制首登改密）、两步验证（TOTP）与活跃会话管理。
 */
const route = useRoute()
const router = useRouter()
const user = useUserStore()
const toast = useToastStore()

const passwordForm = reactive({ old_password: '', new_password: '', confirm: '' })
const changing = ref(false)
const passwordError = ref('')
const passwordSuccess = ref('')
const minLength = ref(8)
const showPassword = ref(false)

const sessions = ref([])
const sessionsLoading = ref(false)
const sessionsError = ref('')
const revokeTarget = ref(null)
const revoking = ref(false)

// ---------- 登录历史 ----------
const loginHistory = ref([])
const loginHistoryTotal = ref(0)
const loginHistoryPage = ref(1)
const loginHistoryPageSize = ref(20)
const loginHistoryFilter = ref('all') // all | success | failed
const loginHistoryLoading = ref(false)
const loginHistoryError = ref('')

const LOGIN_REASON_LABELS = {
  wrong_password: '密码错误',
  locked: '账号或 IP 已临时锁定',
  disabled: '账号已停用',
  '2fa_invalid': '二次验证码错误',
  user_not_found: '用户名不存在',
}

// ---------- 两步验证（TOTP） ----------
const twoFAEnabled = computed(() => Boolean(user.user?.totp_enabled))
const setup = ref(null) // { secret, otpauth_url, account_name, issuer }
const setupLoading = ref(false)
const twoFAError = ref('')
const twoFACode = ref('')
const enabling = ref(false)
const disablePassword = ref('')
const disabling = ref(false)
const disableError = ref('')
const copied = ref(false)
const qrDataUrl = ref('')

async function renderQr(url) {
  try {
    qrDataUrl.value = await QRCode.toDataURL(url, {
      width: 180,
      margin: 1,
      errorCorrectionLevel: 'M',
    })
  } catch {
    qrDataUrl.value = ''
  }
}

function startSetup() {
  twoFAError.value = ''
  setupLoading.value = true
  setup2FA()
    .then(async (data) => {
      setup.value = data
      twoFACode.value = ''
      await renderQr(data.otpauth_url)
    })
    .catch((err) => {
      twoFAError.value = err?.message || '获取两步验证密钥失败'
    })
    .finally(() => {
      setupLoading.value = false
    })
}

async function confirmEnable() {
  twoFAError.value = ''
  const code = twoFACode.value.trim()
  if (!/^\d{6}$/.test(code)) {
    twoFAError.value = '请输入验证器 App 显示的 6 位数字验证码'
    return
  }
  enabling.value = true
  try {
    await enable2FA(code)
    setup.value = null
    twoFACode.value = ''
    toast.success('两步验证已开启，下次登录需要输入动态验证码')
    await user.fetchProfile()
  } catch (err) {
    twoFAError.value = err?.message || '开启两步验证失败'
  } finally {
    enabling.value = false
  }
}

async function confirmDisable() {
  disableError.value = ''
  if (!disablePassword.value) {
    disableError.value = '请输入账号密码以确认关闭'
    return
  }
  disabling.value = true
  try {
    await disable2FA(disablePassword.value)
    disablePassword.value = ''
    toast.success('两步验证已关闭')
    await user.fetchProfile()
  } catch (err) {
    disableError.value = err?.message || '关闭两步验证失败'
  } finally {
    disabling.value = false
  }
}

async function copySecret() {
  if (!setup.value?.secret) return
  try {
    await navigator.clipboard.writeText(setup.value.secret)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1500)
  } catch {
    twoFAError.value = '复制失败，请手动录入密钥'
  }
}

// ---------- 邮箱二次验证（邮箱验证码登录） ----------
const mailAvailable = ref(false)
const email2FAEnabled = computed(() => Boolean(user.user?.email_2fa_enabled))
const boundEmail = computed(() => user.user?.email || '')
const emailCode = ref('')
const emailMasked = ref('')
const emailCodeSent = ref(false)
const emailCodeSending = ref(false)
const emailCodeCooldown = ref(0)
let emailCodeTimer = null
const emailEnabling = ref(false)
const emailError = ref('')
const emailDisablePassword = ref('')
const emailDisabling = ref(false)

function startEmailCodeCooldown() {
  emailCodeCooldown.value = 60
  if (emailCodeTimer) clearInterval(emailCodeTimer)
  emailCodeTimer = setInterval(() => {
    emailCodeCooldown.value = Math.max(0, emailCodeCooldown.value - 1)
    if (emailCodeCooldown.value === 0) {
      clearInterval(emailCodeTimer)
      emailCodeTimer = null
    }
  }, 1000)
}

async function handleSendEmail2FACode() {
  emailError.value = ''
  emailCodeSending.value = true
  try {
    const res = await sendEmail2FACode()
    emailMasked.value = res?.masked_email || boundEmail.value
    emailCodeSent.value = true
    startEmailCodeCooldown()
    toast.success(`验证码已发送至 ${emailMasked.value}`)
  } catch (err) {
    emailError.value = err?.message || '验证码发送失败，请稍后重试'
  } finally {
    emailCodeSending.value = false
  }
}

async function confirmEnableEmail2FA() {
  emailError.value = ''
  const code = emailCode.value.trim()
  if (!/^\d{6}$/.test(code)) {
    emailError.value = '请输入邮箱收到的 6 位数字验证码'
    return
  }
  emailEnabling.value = true
  try {
    await enableEmail2FA(code)
    emailCode.value = ''
    emailCodeSent.value = false
    emailMasked.value = ''
    toast.success('邮箱二次验证已开启，下次登录可通过邮箱验证码完成验证')
    await user.fetchProfile()
  } catch (err) {
    emailError.value = err?.message || '开启邮箱二次验证失败'
  } finally {
    emailEnabling.value = false
  }
}

async function confirmDisableEmail2FA() {
  emailError.value = ''
  if (!emailDisablePassword.value) {
    emailError.value = '请输入账号密码以确认关闭'
    return
  }
  emailDisabling.value = true
  try {
    await disableEmail2FA(emailDisablePassword.value)
    emailDisablePassword.value = ''
    toast.success('邮箱二次验证已关闭')
    await user.fetchProfile()
  } catch (err) {
    emailError.value = err?.message || '关闭邮箱二次验证失败'
  } finally {
    emailDisabling.value = false
  }
}

const forceChange = computed(() => user.mustChangePassword || route.query.force === '1')

function describeUserAgent(ua) {
  if (!ua) return '未知设备'
  const browser = /Edg\//i.test(ua)
    ? 'Edge'
    : /OPR\//i.test(ua)
      ? 'Opera'
      : /Firefox\//i.test(ua)
        ? 'Firefox'
        : /Chrome\//i.test(ua)
          ? 'Chrome'
          : /Safari\//i.test(ua)
            ? 'Safari'
            : '浏览器'
  const os = /Windows/i.test(ua)
    ? 'Windows'
    : /Android/i.test(ua)
      ? 'Android'
      : /iPhone|iPad|iOS/i.test(ua)
        ? 'iOS'
        : /Mac OS X|Macintosh/i.test(ua)
          ? 'macOS'
          : /Linux/i.test(ua)
            ? 'Linux'
            : ''
  return os ? `${browser} · ${os}` : browser
}

function loginResultText(item) {
  if (item.success) return '登录成功'
  return LOGIN_REASON_LABELS[item.reason] || item.reason || '登录失败'
}

async function loadLoginHistory(page = loginHistoryPage.value) {
  loginHistoryLoading.value = true
  loginHistoryError.value = ''
  try {
    const params = { page, page_size: loginHistoryPageSize.value }
    if (loginHistoryFilter.value === 'success') params.success = true
    else if (loginHistoryFilter.value === 'failed') params.success = false
    const data = await fetchLoginHistory(params)
    loginHistory.value = data?.items ?? []
    loginHistoryTotal.value = Number(data?.total ?? 0)
    loginHistoryPage.value = Number(data?.page ?? page)
    if (data?.page_size) loginHistoryPageSize.value = Number(data.page_size)
  } catch (err) {
    loginHistoryError.value = err?.message || '加载登录历史失败'
  } finally {
    loginHistoryLoading.value = false
  }
}

function changeLoginHistoryFilter(value) {
  if (loginHistoryFilter.value === value) return
  loginHistoryFilter.value = value
  loadLoginHistory(1)
}

function onLoginHistoryPageChange({ page, pageSize }) {
  if (pageSize && pageSize !== loginHistoryPageSize.value) {
    loginHistoryPageSize.value = pageSize
    loadLoginHistory(1)
    return
  }
  loadLoginHistory(page)
}

async function loadSessions() {
  sessionsLoading.value = true
  sessionsError.value = ''
  try {
    const data = await fetchSessions()
    sessions.value = data?.items ?? []
  } catch (err) {
    sessionsError.value = err?.message || '加载会话失败'
  } finally {
    sessionsLoading.value = false
  }
}

async function changePassword() {
  passwordError.value = ''
  passwordSuccess.value = ''
  if (!passwordForm.old_password) {
    passwordError.value = '请输入当前密码'
    return
  }
  if (passwordForm.new_password.length < minLength.value) {
    passwordError.value = `新密码长度至少 ${minLength.value} 位`
    return
  }
  if (passwordForm.new_password !== passwordForm.confirm) {
    passwordError.value = '两次输入的新密码不一致'
    return
  }
  if (passwordForm.new_password === passwordForm.old_password) {
    passwordError.value = '新密码不能与当前密码相同'
    return
  }
  changing.value = true
  try {
    await user.changePassword({
      old_password: passwordForm.old_password,
      new_password: passwordForm.new_password,
    })
    passwordForm.old_password = ''
    passwordForm.new_password = ''
    passwordForm.confirm = ''
    passwordSuccess.value = '密码已修改，其他设备上的会话已失效'
    if (route.query.force) {
      await router.replace({ name: 'settings', params: { tab: 'security' } })
    }
    await loadSessions()
  } catch (err) {
    passwordError.value = err?.message || '修改密码失败，请稍后重试'
  } finally {
    changing.value = false
  }
}

function askRevoke(session) {
  revokeTarget.value = session
}

async function confirmRevoke() {
  if (!revokeTarget.value) return
  revoking.value = true
  try {
    await deleteSession(revokeTarget.value.id)
    revokeTarget.value = null
    await loadSessions()
  } catch (err) {
    sessionsError.value = err?.message || '下线会话失败'
  } finally {
    revoking.value = false
  }
}

onMounted(async () => {
  loadSessions()
  loadLoginHistory()
  try {
    const info = await fetchSystemInfo()
    if (info?.password_min_length) minLength.value = Number(info.password_min_length) || 8
    mailAvailable.value = Boolean(info?.mail_enabled)
  } catch {
    // 保持默认最小长度
  }
})

onBeforeUnmount(() => {
  if (emailCodeTimer) {
    clearInterval(emailCodeTimer)
    emailCodeTimer = null
  }
})
</script>

<template>
  <div class="flex flex-col gap-5">
    <div v-if="forceChange" role="alert" class="alert alert-warning alert-soft">
      <Icon name="exclamation" />
      <span>首次登录或密码已被管理员重置，请先修改密码后再继续使用。</span>
    </div>

    <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4">
          <div class="flex items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="key" :size="18" />
              修改密码
            </h2>
            <span class="text-xs text-base-content/50">至少 {{ minLength }} 位</span>
          </div>

          <div v-if="passwordError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
            <Icon name="exclamation" :size="16" />
            <span>{{ passwordError }}</span>
          </div>
          <div
            v-if="passwordSuccess"
            role="status"
            class="alert alert-success alert-soft py-2 text-sm"
          >
            <Icon name="check-circle" :size="16" />
            <span>{{ passwordSuccess }}</span>
          </div>

          <form class="flex flex-col gap-3" @submit.prevent="changePassword">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">当前密码</span>
              <span class="input input-bordered flex w-full items-center gap-2">
                <Icon name="lock" :size="16" class="opacity-60" />
                <input
                  v-model="passwordForm.old_password"
                  :type="showPassword ? 'text' : 'password'"
                  class="grow"
                  autocomplete="current-password"
                  :disabled="changing"
                />
              </span>
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">新密码</span>
              <span class="input input-bordered flex w-full items-center gap-2">
                <Icon name="key" :size="16" class="opacity-60" />
                <input
                  v-model="passwordForm.new_password"
                  :type="showPassword ? 'text' : 'password'"
                  class="grow"
                  autocomplete="new-password"
                  :disabled="changing"
                />
              </span>
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">确认新密码</span>
              <span class="input input-bordered flex w-full items-center gap-2">
                <Icon name="shield" :size="16" class="opacity-60" />
                <input
                  v-model="passwordForm.confirm"
                  :type="showPassword ? 'text' : 'password'"
                  class="grow"
                  autocomplete="new-password"
                  :disabled="changing"
                />
              </span>
            </label>

            <div class="flex items-center justify-between gap-2">
              <label class="label cursor-pointer gap-2 p-0 text-xs text-base-content/60">
                <input v-model="showPassword" type="checkbox" class="checkbox checkbox-xs" />
                显示密码
              </label>
              <button class="btn btn-primary btn-sm" type="submit" :disabled="changing">
                <span v-if="changing" class="loading loading-spinner loading-xs"></span>
                修改密码
              </button>
            </div>
          </form>
        </div>
      </div>

      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4">
          <h2 class="card-title text-base">
            <Icon name="shield" :size="18" />
            安全选项
          </h2>
          <p class="text-sm text-base-content/70">
            修改密码会保留当前会话，并立即吊销其他设备上的 refresh
            token；已禁用或下线的设备需要重新登录。
          </p>
          <div class="rounded-box bg-base-200 p-3 text-xs text-base-content/70">
            <div class="flex items-center gap-1.5">
              <Icon name="clock" :size="14" />
              最近登录：{{ formatDateTime(user.user?.last_login_at) }}
            </div>
            <div v-if="user.user?.last_login_ip" class="mt-1">
              登录 IP：{{ user.user?.last_login_ip }}
              <span v-if="user.user?.last_login_ip_location" class="text-base-content/50">
                （{{ user.user.last_login_ip_location }}）
              </span>
            </div>
          </div>
        </div>
      </div>

      <!-- 两步验证（TOTP） -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4">
          <div class="flex items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="key" :size="18" />
              两步验证（TOTP）
            </h2>
            <span class="badge badge-sm" :class="twoFAEnabled ? 'badge-success' : 'badge-ghost'">
              {{ twoFAEnabled ? '已开启' : '未开启' }}
            </span>
          </div>

          <div v-if="twoFAError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
            <Icon name="exclamation" :size="16" />
            <span>{{ twoFAError }}</span>
          </div>

          <!-- 未开启：引导开启 -->
          <template v-if="!twoFAEnabled">
            <p class="text-sm text-base-content/70">
              使用验证器 App（Google Authenticator、Microsoft Authenticator、1Password
              等）扫描二维码，或手动录入密钥。开启后登录需要输入 6 位动态验证码。
            </p>

            <template v-if="!setup">
              <button
                class="btn btn-primary btn-sm self-start"
                type="button"
                :disabled="setupLoading"
                @click="startSetup"
              >
                <span v-if="setupLoading" class="loading loading-spinner loading-xs"></span>
                开始配置
              </button>
            </template>

            <template v-else>
              <div class="flex flex-col items-center gap-2 self-start rounded-box bg-base-200 p-3">
                <span class="text-xs text-base-content/60">
                  请用验证器 App 扫描二维码（或复制密钥手动录入）
                </span>
                <img
                  v-if="qrDataUrl"
                  :src="qrDataUrl"
                  alt="TOTP 二维码"
                  width="180"
                  height="180"
                  class="rounded bg-white p-1"
                />
                <span
                  v-else
                  class="flex h-[180px] w-[180px] items-center justify-center rounded bg-white p-1 text-center text-xs text-base-content/60"
                >
                  二维码生成失败，请复制下方链接或密钥手动录入
                </span>
                <button class="btn btn-ghost btn-xs" type="button" @click="copySecret">
                  <Icon :name="copied ? 'check' : 'copy'" :size="14" />
                  {{ copied ? '已复制' : '复制密钥' }}
                </button>
              </div>
              <p class="break-all rounded-box bg-base-200 p-2 font-mono text-xs">
                {{ setup.otpauth_url }}
              </p>
              <form class="flex items-end gap-2" @submit.prevent="confirmEnable">
                <label class="fieldset grow-0">
                  <span class="fieldset-legend text-xs">6 位验证码</span>
                  <input
                    v-model="twoFACode"
                    type="text"
                    inputmode="numeric"
                    maxlength="6"
                    class="input input-bordered w-36 font-mono tracking-widest"
                    placeholder="000000"
                    autocomplete="one-time-code"
                  />
                </label>
                <button class="btn btn-primary btn-sm" type="submit" :disabled="enabling">
                  <span v-if="enabling" class="loading loading-spinner loading-xs"></span>
                  确认开启
                </button>
                <button class="btn btn-ghost btn-sm" type="button" @click="setup = null">
                  取消
                </button>
              </form>
            </template>
          </template>

          <!-- 已开启：关闭入口 -->
          <template v-else>
            <p class="text-sm text-base-content/70">
              两步验证已开启。关闭后登录将不再需要动态验证码；建议仅在更换验证器设备时关闭。
            </p>
            <form class="flex items-end gap-2" @submit.prevent="confirmDisable">
              <label class="fieldset grow-0">
                <span class="fieldset-legend text-xs">账号密码（确认操作）</span>
                <input
                  v-model="disablePassword"
                  type="password"
                  class="input input-bordered w-56"
                  autocomplete="current-password"
                />
              </label>
              <button class="btn btn-error btn-sm" type="submit" :disabled="disabling">
                <span v-if="disabling" class="loading loading-spinner loading-xs"></span>
                关闭两步验证
              </button>
            </form>
            <div v-if="disableError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
              <Icon name="exclamation" :size="16" />
              <span>{{ disableError }}</span>
            </div>
          </template>
        </div>
      </div>

      <!-- 邮箱二次验证（邮箱验证码登录） -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4">
          <div class="flex items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="mail" :size="18" />
              邮箱二次验证
            </h2>
            <span
              class="badge badge-sm"
              :class="
                email2FAEnabled ? 'badge-success' : mailAvailable ? 'badge-ghost' : 'badge-warning'
              "
            >
              {{ email2FAEnabled ? '已开启' : mailAvailable ? '未开启' : '未开放' }}
            </span>
          </div>

          <div v-if="emailError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
            <Icon name="exclamation" :size="16" />
            <span>{{ emailError }}</span>
          </div>

          <template v-if="email2FAEnabled">
            <p class="text-sm text-base-content/70">
              邮箱二次验证已开启（{{
                boundEmail || '已绑定邮箱'
              }}）。登录时除密码外，还需输入发送至该邮箱的 6 位验证码（若同时开启
              TOTP，两者任一通过即可）。更换或清空绑定邮箱会自动关闭此功能。
            </p>
            <div
              v-if="!mailAvailable"
              role="alert"
              class="alert alert-warning alert-soft py-2 text-xs"
            >
              <Icon name="exclamation" :size="16" />
              <span>管理员当前已关闭邮箱服务，登录时将暂不要求邮箱验证码。</span>
            </div>
            <form class="flex items-end gap-2" @submit.prevent="confirmDisableEmail2FA">
              <label class="fieldset grow-0">
                <span class="fieldset-legend text-xs">账号密码（确认操作）</span>
                <input
                  v-model="emailDisablePassword"
                  type="password"
                  class="input input-bordered w-56"
                  autocomplete="current-password"
                />
              </label>
              <button class="btn btn-error btn-sm" type="submit" :disabled="emailDisabling">
                <span v-if="emailDisabling" class="loading loading-spinner loading-xs"></span>
                关闭邮箱二次验证
              </button>
            </form>
          </template>

          <template v-else-if="!mailAvailable">
            <p class="text-sm text-base-content/70">
              管理员尚未开启站点邮箱服务（SMTP），暂时无法使用邮箱验证码登录与邮箱找回密码。如需使用，请联系管理员在后台「系统设置
              → 邮箱服务」中配置并开启。
            </p>
          </template>

          <template v-else-if="!boundEmail">
            <div role="alert" class="alert alert-warning alert-soft py-2 text-sm">
              <Icon name="exclamation" :size="16" />
              <span>当前账号未绑定邮箱，请先到「个人资料」中填写邮箱并保存。</span>
            </div>
          </template>

          <template v-else>
            <p class="text-sm text-base-content/70">
              开启后，登录时除密码外还需输入发送至绑定邮箱（{{ boundEmail }}）的 6
              位验证码；忘记密码时同样可通过该邮箱验证码重置密码。
            </p>
            <div class="flex flex-wrap items-end gap-2">
              <label class="fieldset grow-0">
                <span class="fieldset-legend text-xs">邮箱验证码</span>
                <input
                  v-model="emailCode"
                  type="text"
                  inputmode="numeric"
                  maxlength="6"
                  class="input input-bordered w-36 font-mono tracking-widest"
                  placeholder="000000"
                  autocomplete="one-time-code"
                  :disabled="emailEnabling"
                />
              </label>
              <button
                type="button"
                class="btn btn-outline btn-sm"
                :disabled="emailCodeSending || emailCodeCooldown > 0 || emailEnabling"
                @click="handleSendEmail2FACode"
              >
                <span v-if="emailCodeSending" class="loading loading-spinner loading-xs"></span>
                {{
                  emailCodeCooldown > 0
                    ? `${emailCodeCooldown}s`
                    : emailCodeSent
                      ? '重新发送'
                      : '发送验证码'
                }}
              </button>
              <button
                type="button"
                class="btn btn-primary btn-sm"
                :disabled="emailEnabling || !emailCodeSent"
                @click="confirmEnableEmail2FA"
              >
                <span v-if="emailEnabling" class="loading loading-spinner loading-xs"></span>
                确认开启
              </button>
            </div>
            <p v-if="emailCodeSent" class="text-xs text-base-content/60">
              验证码已发送至 {{ emailMasked || boundEmail }}，10 分钟内有效。
            </p>
          </template>
        </div>
      </div>
    </div>

    <!-- 登录历史 -->
    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body gap-4">
        <div class="flex flex-wrap items-start justify-between gap-2">
          <div>
            <h2 class="card-title text-base">
              <Icon name="clock" :size="18" />
              登录历史
            </h2>
            <p class="mt-1 text-xs text-base-content/60">
              记录每次登录尝试的时间、IP
              地址、位置与设备。如发现非本人操作，请立即修改密码并下线可疑会话。
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <div class="join" role="group" aria-label="按登录结果筛选">
              <button
                class="btn btn-xs join-item"
                :class="loginHistoryFilter === 'all' ? 'btn-primary' : 'btn-ghost'"
                type="button"
                :disabled="loginHistoryLoading"
                @click="changeLoginHistoryFilter('all')"
              >
                全部
              </button>
              <button
                class="btn btn-xs join-item"
                :class="loginHistoryFilter === 'success' ? 'btn-primary' : 'btn-ghost'"
                type="button"
                :disabled="loginHistoryLoading"
                @click="changeLoginHistoryFilter('success')"
              >
                成功
              </button>
              <button
                class="btn btn-xs join-item"
                :class="loginHistoryFilter === 'failed' ? 'btn-primary' : 'btn-ghost'"
                type="button"
                :disabled="loginHistoryLoading"
                @click="changeLoginHistoryFilter('failed')"
              >
                失败
              </button>
            </div>
            <button
              class="btn btn-ghost btn-sm"
              type="button"
              :disabled="loginHistoryLoading"
              @click="loadLoginHistory()"
            >
              <span v-if="loginHistoryLoading" class="loading loading-spinner loading-xs"></span>
              <Icon v-else name="refresh" :size="16" />
              刷新
            </button>
          </div>
        </div>

        <div
          v-if="loginHistoryError"
          role="alert"
          class="alert alert-error alert-soft py-2 text-sm"
        >
          <Icon name="exclamation" :size="16" />
          <span>{{ loginHistoryError }}</span>
        </div>

        <div
          v-if="loginHistoryLoading && !loginHistory.length"
          class="py-6 text-center text-sm opacity-60"
        >
          <span class="loading loading-dots loading-sm"></span>
          正在加载登录历史…
        </div>
        <div
          v-else-if="!loginHistory.length"
          class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
        >
          {{ loginHistoryFilter === 'all' ? '暂无登录历史' : '暂无符合条件的登录记录' }}
        </div>
        <div v-else class="overflow-x-auto">
          <table class="table table-zebra">
            <thead>
              <tr>
                <th>登录时间</th>
                <th>结果</th>
                <th>IP / 位置</th>
                <th>设备 / 浏览器</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in loginHistory" :key="item.id">
                <td class="whitespace-nowrap text-xs">{{ formatDateTime(item.created_at) }}</td>
                <td>
                  <span
                    class="badge badge-sm"
                    :class="item.success ? 'badge-success' : 'badge-error'"
                  >
                    {{ item.success ? '成功' : '失败' }}
                  </span>
                  <div
                    class="mt-1 text-xs"
                    :class="item.success ? 'text-base-content/60' : 'text-error'"
                  >
                    {{ loginResultText(item) }}
                  </div>
                </td>
                <td>
                  <div class="font-mono text-xs">{{ item.ip || '-' }}</div>
                  <div v-if="item.ip_location" class="text-xs text-base-content/50">
                    {{ item.ip_location }}
                  </div>
                </td>
                <td>
                  <div class="text-sm font-medium">{{ describeUserAgent(item.ua) }}</div>
                  <div
                    v-if="item.ua"
                    class="max-w-md truncate text-xs text-base-content/50"
                    :title="item.ua"
                  >
                    {{ item.ua }}
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <AppPagination
          :page="loginHistoryPage"
          :page-size="loginHistoryPageSize"
          :total="loginHistoryTotal"
          :page-size-options="[10, 20, 50]"
          :disabled="loginHistoryLoading"
          show-total
          @change="onLoginHistoryPageChange"
        />
      </div>
    </div>

    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body gap-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="card-title text-base">
            <Icon name="server" :size="18" />
            活跃会话
          </h2>
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="sessionsLoading"
            @click="loadSessions"
          >
            <span v-if="sessionsLoading" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="refresh" :size="16" />
            刷新
          </button>
        </div>

        <div v-if="sessionsError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ sessionsError }}</span>
        </div>

        <div v-if="sessionsLoading && !sessions.length" class="py-6 text-center text-sm opacity-60">
          <span class="loading loading-dots loading-sm"></span>
          正在加载会话…
        </div>
        <div
          v-else-if="!sessions.length"
          class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
        >
          暂无活跃会话
        </div>
        <div v-else class="overflow-x-auto">
          <table class="table table-zebra">
            <thead>
              <tr>
                <th>设备 / 浏览器</th>
                <th>IP</th>
                <th>登录时间</th>
                <th>最近使用</th>
                <th>过期时间</th>
                <th class="text-right">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="session in sessions" :key="session.id">
                <td>
                  <div class="flex items-center gap-2">
                    <span class="font-medium">{{ describeUserAgent(session.user_agent) }}</span>
                    <span v-if="session.current" class="badge badge-primary badge-sm"
                      >当前会话</span
                    >
                  </div>
                  <div
                    v-if="session.user_agent"
                    class="max-w-md truncate text-xs text-base-content/50"
                    :title="session.user_agent"
                  >
                    {{ session.user_agent }}
                  </div>
                </td>
                <td>
                  <div class="font-mono text-xs">{{ session.ip || '-' }}</div>
                  <div v-if="session.ip_location" class="text-xs text-base-content/50">
                    {{ session.ip_location }}
                  </div>
                </td>
                <td class="text-xs">{{ formatDateTime(session.created_at) }}</td>
                <td class="text-xs">{{ formatDateTime(session.last_used_at) }}</td>
                <td class="text-xs">{{ formatDateTime(session.expires_at) }}</td>
                <td class="text-right">
                  <button
                    v-if="!session.current"
                    class="btn btn-ghost btn-xs text-error"
                    type="button"
                    @click="askRevoke(session)"
                  >
                    <Icon name="logout" :size="14" />
                    下线
                  </button>
                  <span v-else class="text-xs text-base-content/50">当前设备</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <ConfirmDialog
      :open="Boolean(revokeTarget)"
      title="下线该会话"
      :message="
        revokeTarget
          ? `确认下线「${describeUserAgent(revokeTarget.user_agent)}」的会话？该设备需要重新登录。`
          : ''
      "
      confirm-text="确认下线"
      :danger="true"
      :loading="revoking"
      @cancel="revokeTarget = null"
      @confirm="confirmRevoke"
    />
  </div>
</template>
