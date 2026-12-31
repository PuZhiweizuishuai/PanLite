<script setup>
import { computed, reactive, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
import { createShare, directLink, listShareTargets, shareLink, updateShare } from '@/api/shares'
import { formatBytes } from '@/utils/format'

/**
 * 分享创建 / 编辑对话框（docs/05 §4、§7）。
 * - 公开分享：随机链接 /s/:token，可选密码、有效期、下载次数、预览 / 下载开关。
 * - 内部分享：指定用户或角色目标，逐项设置只读（view）/ 可编辑（edit）权限。
 * - 直链分享（对象存储风格）：需独立权限 share:direct 且管理后台开启，仅单文件，直链直接返回原始内容。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  /** 待分享的文件 / 文件夹：{ id, name, kind, size } */
  file: { type: Object, default: null },
  /** 传入已有分享时为编辑模式（PUT /shares/:id） */
  share: { type: Object, default: null },
})

const emit = defineEmits(['close', 'created', 'updated'])
const toast = useToastStore()
const userStore = useUserStore()

const isEdit = computed(() => Boolean(props.share?.id))
const fileKind = computed(() => props.share?.file_kind || props.file?.kind || 'file')
const fileName = computed(() => props.share?.file_name || props.file?.name || '未命名')
const fileSize = computed(() => props.share?.file_size ?? props.file?.size ?? 0)
const fileId = computed(() => props.share?.file_id ?? props.file?.id ?? 0)

// 直链分享入口：需独立权限 share:direct，且仅支持单个文件。
// 拥有权限但管理员未开启总开关时，选项置灰并提示原因（便于发现功能），而非完全隐藏。
const hasDirectPermission = computed(() => userStore.hasPermission('share:direct'))
const showDirectOption = computed(() => hasDirectPermission.value && fileKind.value === 'file')
const canDirectShare = computed(() => showDirectOption.value && userStore.shareDirectEnabled)

const form = reactive({
  kind: 'public',
  password: '',
  removePassword: false,
  expireChoice: '7', // 'keep' | '1' | '7' | '30' | '90' | '0' | 'custom'
  customDays: 15,
  maxDownloads: 0,
  allowPreview: true,
  allowDownload: true,
})
const customExpire = computed(() => form.expireChoice === 'custom')

// 总开关被关闭时，若当前正选中直链则回退到公开链接，避免提交被服务端拒绝
watch(canDirectShare, (can) => {
  if (!can && form.kind === 'direct' && !isEdit.value) form.kind = 'public'
})

const targets = ref([]) // { target_type, target_id, permission }
const candidates = ref({ users: [], roles: [] })
const candidatesLoaded = ref(false)
const candidatesLoading = ref(false)
const targetTab = ref('users')
const targetSearch = ref('')

const busy = ref(false)
const error = ref('')
const result = ref(null) // 创建成功后的分享 DTO（展示链接 / 复制）
const copied = ref(false)
const resultLink = computed(() => {
  if (!result.value) return ''
  return result.value.kind === 'direct'
    ? directLink(result.value.token)
    : shareLink(result.value.token)
})

const expireOptions = [
  { value: '1', label: '1 天' },
  { value: '7', label: '7 天' },
  { value: '30', label: '30 天' },
  { value: '90', label: '90 天' },
  { value: '0', label: '永久有效' },
]

function resetState() {
  const sh = props.share
  error.value = ''
  result.value = null
  copied.value = false
  targets.value = (sh?.targets || []).map((t) => ({
    target_type: t.target_type,
    target_id: t.target_id,
    permission: t.permission || 'view',
    display_name: t.display_name || t.name || `#${t.target_id}`,
  }))
  form.kind = sh?.kind || 'public'
  form.password = ''
  form.removePassword = false
  form.expireChoice = 'keep'
  form.customDays = 15
  form.maxDownloads = sh ? (sh.max_downloads ?? 0) : 0
  form.allowPreview = sh ? Boolean(sh.allow_preview) : true
  form.allowDownload = sh ? Boolean(sh.allow_download) : true
  if (!sh) {
    form.kind = 'public'
    form.expireChoice = '7'
    targets.value = []
  }
  targetSearch.value = ''
  targetTab.value = 'users'
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      resetState()
      if (!isEdit.value) form.kind = props.file ? 'public' : 'public'
    }
  },
  { immediate: true },
)

async function loadCandidates() {
  if (candidatesLoaded.value || candidatesLoading.value) return
  candidatesLoading.value = true
  try {
    const res = await listShareTargets()
    candidates.value = { users: res?.users ?? [], roles: res?.roles ?? [] }
    candidatesLoaded.value = true
  } catch (err) {
    error.value = err?.message || '加载共享目标失败'
  } finally {
    candidatesLoading.value = false
  }
}

watch(
  () => form.kind,
  (kind) => {
    if (kind === 'internal' && props.open) loadCandidates()
  },
  { immediate: true },
)

const filteredCandidates = computed(() => {
  const kw = targetSearch.value.trim().toLowerCase()
  const list = candidates.value[targetTab.value] ?? []
  if (!kw) return list
  return list.filter((c) => `${c.display_name || ''} ${c.name || ''}`.toLowerCase().includes(kw))
})

function isTargetSelected(type, id) {
  return targets.value.some((t) => t.target_type === type && t.target_id === id)
}

function toggleTarget(candidate, type) {
  const idx = targets.value.findIndex(
    (t) => t.target_type === type && t.target_id === candidate.target_id,
  )
  if (idx >= 0) {
    targets.value.splice(idx, 1)
  } else {
    targets.value.push({
      target_type: type,
      target_id: candidate.target_id,
      permission: 'view',
      display_name: candidate.display_name || candidate.name,
    })
  }
}

function removeTarget(t) {
  targets.value = targets.value.filter(
    (x) => !(x.target_type === t.target_type && x.target_id === t.target_id),
  )
}

const resolvedExpireDays = computed(() => {
  if (form.expireChoice === 'keep') return undefined
  if (form.expireChoice === '0') return 0
  if (form.expireChoice === 'custom') return Number(form.customDays)
  return Number(form.expireChoice)
})

function validate() {
  if (!isEdit.value && !fileId.value) return '未指定要分享的文件'
  if (form.kind === 'direct' && fileKind.value !== 'file')
    return '直链分享仅支持单个文件，不支持文件夹'
  if (form.kind !== 'direct' && form.password.length > 64) return '密码不能超过 64 个字符'
  if (form.kind !== 'direct' && form.removePassword && form.password)
    return '不能同时设置新密码和移除密码'
  if (form.kind === 'internal' && targets.value.length === 0)
    return '内部分享至少选择一个用户或角色'
  if (form.expireChoice !== 'keep') {
    const d = resolvedExpireDays.value
    if (!Number.isInteger(d) || d < 0 || d > 3650) return '有效期需为 0~3650 的整数（0 表示永久）'
  }
  if (form.kind !== 'direct') {
    if (!Number.isInteger(Number(form.maxDownloads)) || Number(form.maxDownloads) < 0) {
      return '最大下载次数需为不小于 0 的整数'
    }
  }
  return ''
}

async function submit() {
  if (busy.value) return
  const msg = validate()
  if (msg) {
    error.value = msg
    return
  }
  busy.value = true
  error.value = ''
  try {
    const maxDownloads = Number(form.maxDownloads) || 0
    const targetPayload =
      form.kind === 'internal'
        ? targets.value.map((t) => ({
            target_type: t.target_type,
            target_id: t.target_id,
            permission: t.permission,
          }))
        : undefined

    if (isEdit.value) {
      const payload = {}
      if (resolvedExpireDays.value !== undefined) payload.expire_days = resolvedExpireDays.value
      if (form.kind !== 'direct') {
        payload.max_downloads = maxDownloads
        payload.allow_preview = form.allowPreview
        payload.allow_download = form.allowDownload
        if (form.password) payload.password = form.password
        if (form.removePassword) payload.password = ''
        if (form.kind === 'internal') payload.targets = targetPayload
      }
      const dto = await updateShare(props.share.id, payload)
      toast.success('分享设置已更新')
      emit('updated', dto)
      close()
      return
    }

    let payload
    if (form.kind === 'direct') {
      // 直链分享：不支持密码 / 下载次数限制 / 访问开关，仅提交文件、类型与有效期
      payload = {
        file_id: fileId.value,
        kind: 'direct',
        expire_days: resolvedExpireDays.value,
      }
    } else {
      payload = {
        file_id: fileId.value,
        kind: form.kind,
        expire_days: resolvedExpireDays.value,
        max_downloads: maxDownloads,
        allow_preview: form.allowPreview,
        allow_download: form.allowDownload,
      }
      if (form.password) payload.password = form.password
      if (form.kind === 'internal') payload.targets = targetPayload
    }
    const dto = await createShare(payload)
    result.value = dto
    emit('created', dto)
    if (dto.kind === 'public' || dto.kind === 'direct') {
      await copyLink(true)
    }
  } catch (err) {
    error.value = err?.message || '保存分享失败'
  } finally {
    busy.value = false
  }
}

async function copyLink(silent = false) {
  const dto = result.value
  if (!dto) return
  const link = resultLink.value
  try {
    await navigator.clipboard.writeText(link)
    copied.value = true
    if (!silent) toast.success(dto.kind === 'direct' ? '直链地址已复制' : '分享链接已复制')
    setTimeout(() => {
      copied.value = false
    }, 2400)
  } catch {
    if (!silent) toast.error('复制失败，请手动复制链接')
  }
}

function close() {
  if (busy.value) return
  emit('close')
}
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    :aria-label="isEdit ? '编辑分享' : '创建分享'"
  >
    <div class="modal-box max-h-[90vh] max-w-2xl overflow-y-auto">
      <div class="flex items-start justify-between gap-2">
        <div class="min-w-0">
          <h3 class="text-lg font-semibold">{{ isEdit ? '编辑分享设置' : '创建分享' }}</h3>
          <p class="mt-1 flex items-center gap-1.5 text-sm text-base-content/60">
            <Icon :name="fileKind === 'dir' ? 'folder' : 'file'" :size="15" />
            <span class="truncate">{{ fileName }}</span>
            <span v-if="fileSize" class="shrink-0 text-xs text-base-content/45">
              · {{ formatBytes(fileSize) }}
            </span>
          </p>
        </div>
        <button
          class="btn btn-ghost btn-xs btn-square"
          type="button"
          aria-label="关闭"
          :disabled="busy"
          @click="close"
        >
          <Icon name="x-mark" :size="16" />
        </button>
      </div>

      <!-- 创建成功：展示链接 -->
      <div v-if="result" class="mt-4 space-y-3">
        <div class="alert alert-success py-2 text-sm">
          <Icon name="check-circle" :size="18" />
          <span>
            {{
              result.kind === 'public'
                ? '公开分享已创建，链接已复制到剪贴板'
                : result.kind === 'direct'
                  ? '直链分享已创建，直链地址已复制到剪贴板'
                  : '内部分享已创建'
            }}
          </span>
        </div>
        <div v-if="result.kind === 'public' || result.kind === 'direct'" class="space-y-1.5">
          <label class="text-xs font-medium text-base-content/60" for="share-result-link">
            {{
              result.kind === 'direct'
                ? '直链地址（对象存储风格，直接返回文件内容）'
                : '分享链接（任何人可凭链接访问）'
            }}
          </label>
          <div class="flex items-center gap-1.5">
            <input
              id="share-result-link"
              class="input input-bordered input-sm min-w-0 flex-1 font-mono text-xs"
              readonly
              :value="resultLink"
              @focus="$event.target.select()"
            />
            <button class="btn btn-primary btn-sm gap-1" type="button" @click="copyLink(false)">
              <Icon :name="copied ? 'check' : 'copy'" :size="15" />
              {{ copied ? '已复制' : '复制' }}
            </button>
          </div>
          <p v-if="result.kind === 'direct'" class="text-xs text-base-content/50">
            可直接嵌入 &lt;img&gt; / &lt;video&gt; / Markdown 或第三方调用；追加 ?download=1
            可强制按附件下载。取消分享或管理员关闭直链开关后立即失效。
          </p>
          <p v-if="result.has_password" class="text-xs text-base-content/50">
            已设置访问密码，请通过其它渠道告知访问者
          </p>
        </div>
        <div v-else class="rounded-box border border-base-300 bg-base-200 p-3 text-sm">
          <p class="font-medium">已共享给 {{ result.targets?.length || 0 }} 个目标</p>
          <div class="mt-1.5 flex flex-wrap gap-1.5">
            <span
              v-for="t in result.targets"
              :key="`${t.target_type}-${t.target_id}`"
              class="badge badge-outline badge-sm"
            >
              {{ t.target_type === 'role' ? '角色' : '用户' }}：{{ t.display_name || t.name }} （{{
                t.permission === 'edit' ? '可编辑' : '只读'
              }}）
            </span>
          </div>
          <p class="mt-2 text-xs text-base-content/50">
            目标用户可登录后在「共享给我」中查看该分享。
          </p>
        </div>
        <div class="modal-action">
          <button class="btn btn-primary btn-sm" type="button" @click="close">完成</button>
        </div>
      </div>

      <!-- 表单 -->
      <form v-else class="mt-4 space-y-4" @submit.prevent="submit">
        <!-- 分享类型（仅创建时可选） -->
        <fieldset v-if="!isEdit" class="fieldset">
          <legend class="fieldset-legend text-sm">分享方式</legend>
          <div class="grid gap-2" :class="showDirectOption ? 'sm:grid-cols-3' : 'sm:grid-cols-2'">
            <label
              class="flex cursor-pointer items-start gap-2 rounded-box border p-3 transition"
              :class="
                form.kind === 'public'
                  ? 'border-primary bg-primary/5'
                  : 'border-base-300 hover:border-base-content/30'
              "
            >
              <input
                v-model="form.kind"
                class="radio radio-primary radio-sm mt-0.5"
                type="radio"
                value="public"
              />
              <span class="min-w-0">
                <span class="block text-sm font-medium">公开链接</span>
                <span class="mt-0.5 block text-xs text-base-content/55">
                  凭随机链接访问，可选密码保护
                </span>
              </span>
            </label>
            <label
              class="flex cursor-pointer items-start gap-2 rounded-box border p-3 transition"
              :class="
                form.kind === 'internal'
                  ? 'border-primary bg-primary/5'
                  : 'border-base-300 hover:border-base-content/30'
              "
            >
              <input
                v-model="form.kind"
                class="radio radio-primary radio-sm mt-0.5"
                type="radio"
                value="internal"
              />
              <span class="min-w-0">
                <span class="block text-sm font-medium">站内共享</span>
                <span class="mt-0.5 block text-xs text-base-content/55">
                  指定用户或角色，在「共享给我」中访问
                </span>
              </span>
            </label>
            <label
              v-if="showDirectOption"
              class="flex items-start gap-2 rounded-box border p-3 transition"
              :class="[
                form.kind === 'direct'
                  ? 'border-primary bg-primary/5'
                  : 'border-base-300 hover:border-base-content/30',
                canDirectShare ? 'cursor-pointer' : 'cursor-not-allowed opacity-60',
              ]"
              :title="canDirectShare ? '' : '管理员未开启直链分享功能，请在管理后台「系统设置 → 文件直链分享」中开启'"
            >
              <input
                v-model="form.kind"
                class="radio radio-primary radio-sm mt-0.5"
                type="radio"
                value="direct"
                :disabled="!canDirectShare"
              />
              <span class="min-w-0">
                <span class="block text-sm font-medium">直链分享</span>
                <span class="mt-0.5 block text-xs text-base-content/55">
                  {{
                    canDirectShare
                      ? '对象存储风格，链接直接返回文件内容'
                      : '管理员未开启直链分享功能'
                  }}
                </span>
              </span>
            </label>
          </div>
        </fieldset>

        <!-- 密码 / 有效期 -->
        <div
          v-if="form.kind === 'public' || form.kind === 'direct' || isEdit"
          class="grid gap-3 sm:grid-cols-2"
        >
          <fieldset v-if="form.kind !== 'direct'" class="fieldset">
            <legend class="fieldset-legend text-sm">
              {{ isEdit ? '访问密码（留空不修改）' : '访问密码（可选）' }}
            </legend>
            <div class="join w-full">
              <input
                v-model="form.password"
                type="text"
                class="input input-bordered input-sm join-item w-full"
                maxlength="64"
                autocomplete="new-password"
                :disabled="form.removePassword"
                :placeholder="isEdit && share?.has_password ? '已设置密码' : '不设置则免密码访问'"
              />
              <button
                v-if="isEdit && share?.has_password"
                type="button"
                class="btn join-item btn-sm"
                :class="form.removePassword ? 'btn-warning' : 'btn-ghost'"
                :disabled="Boolean(form.password)"
                @click="form.removePassword = !form.removePassword"
              >
                {{ form.removePassword ? '将移除密码' : '移除密码' }}
              </button>
            </div>
            <p class="text-xs text-base-content/45">
              最长 64 个字符；公开分享凭密码解锁，解锁有效期 2 小时
            </p>
          </fieldset>

          <fieldset class="fieldset">
            <legend class="fieldset-legend text-sm">有效期</legend>
            <div class="flex flex-wrap items-center gap-1.5">
              <select
                v-if="isEdit"
                v-model="form.expireChoice"
                class="select select-bordered select-sm"
                aria-label="有效期"
              >
                <option value="keep">保持不变</option>
                <option v-for="opt in expireOptions" :key="opt.value" :value="opt.value">
                  {{ opt.value === '0' ? '改为永久有效' : `重新计算：${opt.label}` }}
                </option>
                <option value="custom">自定义天数…</option>
              </select>
              <select
                v-else
                v-model="form.expireChoice"
                class="select select-bordered select-sm"
                aria-label="有效期"
              >
                <option v-for="opt in expireOptions" :key="opt.value" :value="opt.value">
                  {{ opt.value === '0' ? '永久有效' : opt.label }}
                </option>
                <option value="custom">自定义天数…</option>
              </select>
              <input
                v-if="customExpire"
                v-model.number="form.customDays"
                type="number"
                min="1"
                max="3650"
                class="input input-bordered input-sm w-24"
                aria-label="自定义有效天数"
              />
              <span v-if="customExpire" class="text-xs text-base-content/50">天</span>
            </div>
            <p class="text-xs text-base-content/45">
              {{
                isEdit && share?.expires_at
                  ? `当前到期：${new Date(share.expires_at).toLocaleString()}`
                  : '到期后链接自动失效'
              }}
            </p>
          </fieldset>
        </div>

        <!-- 直链分享说明 -->
        <div
          v-if="form.kind === 'direct'"
          class="rounded-box border border-primary/30 bg-primary/5 px-3 py-2 text-xs text-base-content/70"
        >
          <p class="font-medium text-base-content/85">对象存储风格直链</p>
          <p class="mt-1">
            直链地址直接返回文件原始内容（无落地页）：图片 / 音视频 / PDF 等安全类型内联展示并支持
            Range 断点续传，其他类型强制按附件下载；追加 ?download=1
            可强制下载。直链不支持访问密码与下载次数限制；取消分享、到期或管理员关闭直链开关后立即失效。
          </p>
        </div>

        <!-- 内部分享目标 -->
        <fieldset v-if="form.kind === 'internal'" class="fieldset">
          <legend class="fieldset-legend text-sm">共享目标（必选）</legend>
          <div v-if="targets.length" class="mb-2 flex flex-wrap gap-1.5">
            <div
              v-for="t in targets"
              :key="`${t.target_type}-${t.target_id}`"
              class="flex items-center gap-1 rounded-box border border-primary/40 bg-primary/5 py-1 pr-1 pl-2 text-xs"
            >
              <span class="font-medium">
                {{ t.target_type === 'role' ? '角色' : '用户' }}·{{ t.display_name }}
              </span>
              <select
                v-model="t.permission"
                class="select select-ghost select-xs w-18"
                aria-label="共享权限"
              >
                <option value="view">只读</option>
                <option value="edit">可编辑</option>
              </select>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                :aria-label="`移除 ${t.display_name}`"
                @click="removeTarget(t)"
              >
                <Icon name="x-mark" :size="12" />
              </button>
            </div>
          </div>
          <div class="rounded-box border border-base-300">
            <div class="flex flex-wrap items-center gap-1 border-b border-base-200 p-2">
              <div class="tabs tabs-box tabs-xs">
                <button
                  type="button"
                  class="tab"
                  :class="{ 'tab-active': targetTab === 'users' }"
                  @click="targetTab = 'users'"
                >
                  用户 ({{ candidates.users.length }})
                </button>
                <button
                  type="button"
                  class="tab"
                  :class="{ 'tab-active': targetTab === 'roles' }"
                  @click="targetTab = 'roles'"
                >
                  角色 ({{ candidates.roles.length }})
                </button>
              </div>
              <label class="input input-bordered input-xs ml-auto flex w-40 items-center gap-1">
                <Icon name="search" :size="12" class="text-base-content/50" />
                <input v-model="targetSearch" type="search" class="grow" placeholder="筛选目标" />
              </label>
            </div>
            <div class="max-h-44 overflow-y-auto p-1">
              <p v-if="candidatesLoading" class="p-3 text-center text-xs text-base-content/50">
                正在加载候选目标…
              </p>
              <p
                v-else-if="!filteredCandidates.length"
                class="p-3 text-center text-xs text-base-content/50"
              >
                没有可选目标
              </p>
              <label
                v-for="c in filteredCandidates"
                :key="`${targetTab}-${c.target_id}`"
                class="flex cursor-pointer items-center gap-2 rounded-field px-2 py-1.5 text-sm hover:bg-base-200"
              >
                <input
                  type="checkbox"
                  class="checkbox checkbox-primary checkbox-xs"
                  :checked="isTargetSelected(c.target_type || targetTab.slice(0, -1), c.target_id)"
                  @change="toggleTarget(c, targetTab === 'users' ? 'user' : 'role')"
                />
                <span class="min-w-0 flex-1 truncate">{{ c.display_name || c.name }}</span>
                <span class="shrink-0 font-mono text-xs text-base-content/40">{{ c.name }}</span>
              </label>
            </div>
          </div>
          <p class="text-xs text-base-content/45">
            「可编辑」当前仅记录并展示，访问权限与只读一致（协同写后续版本开放）
          </p>
        </fieldset>

        <!-- 权限与限制 -->
        <fieldset v-if="form.kind !== 'direct'" class="fieldset">
          <legend class="fieldset-legend text-sm">访问限制</legend>
          <div class="grid gap-2 sm:grid-cols-2">
            <label
              class="flex items-center justify-between gap-2 rounded-box bg-base-200/60 px-3 py-2"
            >
              <span class="text-sm">允许在线预览</span>
              <input
                v-model="form.allowPreview"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
              />
            </label>
            <label
              class="flex items-center justify-between gap-2 rounded-box bg-base-200/60 px-3 py-2"
            >
              <span class="text-sm">允许下载</span>
              <input
                v-model="form.allowDownload"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
              />
            </label>
          </div>
          <div class="mt-2 flex flex-wrap items-center gap-2">
            <label class="text-sm text-base-content/70" for="share-max-downloads">
              最大下载次数
            </label>
            <input
              id="share-max-downloads"
              v-model.number="form.maxDownloads"
              type="number"
              min="0"
              class="input input-bordered input-sm w-28"
            />
            <span class="text-xs text-base-content/50">0 表示不限制</span>
          </div>
        </fieldset>

        <div
          v-if="error"
          class="flex items-start gap-1.5 rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm text-error"
        >
          <Icon name="exclamation" :size="16" class="mt-0.5 shrink-0" />
          <span>{{ error }}</span>
        </div>

        <div class="modal-action">
          <button class="btn btn-ghost btn-sm" type="button" :disabled="busy" @click="close">
            取消
          </button>
          <button class="btn btn-primary btn-sm gap-1" type="submit" :disabled="busy">
            <span v-if="busy" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="share" :size="15" />
            {{ isEdit ? '保存修改' : '创建分享' }}
          </button>
        </div>
      </form>
    </div>
    <div class="modal-backdrop" @click="close"></div>
  </div>
</template>
