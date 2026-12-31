<script setup>
import { onMounted, ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import StorageFormModal from '@/components/storage/StorageFormModal.vue'
import {
  deleteAdminStorage,
  listAdminStorages,
  setAdminDefaultStorage,
  testAdminStorage,
} from '@/api/storage'
import { getAdminSettings, updateAdminSettings } from '@/api/admin'
import { useToastStore } from '@/stores/toast'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 管理后台 · 存储池（系统级存储池分配）：
 * - 全局 local / S3 / OpenList / WebDAV 存储池的 CRUD、连通测试、设为默认与删除；
 * - 本地存储池展示真实剩余可用空间（statfs / GetDiskFreeSpaceEx）与已用容量；
 * - 管理员设置系统级存储空间分配策略：默认顺序填充（一个池满后切换到下一个池）。
 */
const toast = useToastStore()
const items = ref([])
const loading = ref(false)
const error = ref('')
const formState = ref({ open: false, policy: null })
const deleteState = ref({ open: false, policy: null, busy: false })
const testingId = ref(0)
const defaultBusyId = ref(0)
const allocationStrategy = ref('fill_first')
const savingStrategy = ref(false)

const strategyOptions = [
  {
    value: 'fill_first',
    label: '顺序填充（默认）',
    desc: '按分配顺序（priority 升序）依次写入，当前存储池写满后自动切换到下一个存储池。',
  },
  {
    value: 'most_available',
    label: '剩余空间优先',
    desc: '每次选择当前剩余可用空间最多的存储池。',
  },
]

const driverMeta = {
  local: { label: '本地存储', icon: 'server', badge: 'badge-neutral' },
  s3: { label: 'S3 对象存储', icon: 'database', badge: 'badge-primary' },
  openlist: { label: 'OpenList', icon: 'link', badge: 'badge-secondary' },
  webdav: { label: 'WebDAV', icon: 'link', badge: 'badge-accent' },
}

function driverInfo(driver) {
  return driverMeta[driver] || { label: driver || '-', icon: 'database', badge: 'badge-ghost' }
}

function modeLabel(mode) {
  const map = { proxy: '服务端代理', direct: '直链预签名', redirect: '302 跳转' }
  return map[mode] || mode || '-'
}

function storageSummary(policy) {
  const cfg = policy.config || {}
  if (policy.driver === 'local') return policy.root_path || './data/storage'
  if (policy.driver === 's3') {
    const ep = cfg.endpoint || '-'
    const bucket = cfg.bucket ? `/${cfg.bucket}` : ''
    const prefix = cfg.path_prefix ? ` · 前缀 ${cfg.path_prefix}` : ''
    const region = cfg.region ? ` · ${cfg.region}` : ''
    return `${ep}${bucket}${prefix}${region}`
  }
  if (policy.driver === 'openlist') {
    const base = cfg.base_url || '-'
    const mount = cfg.mount_path ? ` · 挂载 ${cfg.mount_path}` : ''
    return `${base}${mount}`
  }
  if (policy.driver === 'webdav') {
    const base = cfg.base_url || '-'
    const mount = cfg.mount_path || policy.root_path || '/'
    return `${base} · 挂载 ${mount}`
  }
  return '-'
}

function hasCapacity(policy) {
  return Boolean(policy.capacity?.supported)
}

function capacityPercent(policy) {
  const cap = policy.capacity
  if (!cap || !cap.supported || !cap.total_bytes) return 0
  const used = Math.max(0, cap.total_bytes - cap.free_bytes)
  return Math.min(100, Math.max(0, Math.round((used / cap.total_bytes) * 100)))
}

function capacityFreeLabel(policy) {
  const cap = policy.capacity
  if (!cap?.supported) return '—'
  return formatBytes(Math.max(0, cap.free_bytes ?? 0))
}

function capacityTotalLabel(policy) {
  const cap = policy.capacity
  if (!cap?.supported) return '未配置容量上限'
  if (!cap.total_bytes) return '—'
  return formatBytes(cap.total_bytes)
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [res, settings] = await Promise.all([
      listAdminStorages(),
      getAdminSettings().catch(() => null),
    ])
    items.value = res?.items ?? []
    if (settings?.allocation_strategy) {
      allocationStrategy.value = settings.allocation_strategy
    }
  } catch (err) {
    error.value = err?.message || '加载存储策略失败'
  } finally {
    loading.value = false
  }
}

async function saveStrategy() {
  if (savingStrategy.value) return
  savingStrategy.value = true
  try {
    const settings = await updateAdminSettings({ allocation_strategy: allocationStrategy.value })
    if (settings?.allocation_strategy) {
      allocationStrategy.value = settings.allocation_strategy
    }
    toast.success('系统存储分配策略已保存')
  } catch (err) {
    toast.error(err?.message || '保存分配策略失败')
  } finally {
    savingStrategy.value = false
  }
}

function openCreate() {
  formState.value = { open: true, policy: null }
}

function openEdit(policy) {
  formState.value = { open: true, policy }
}

async function handleTest(policy) {
  if (testingId.value) return
  testingId.value = policy.id
  try {
    const res = await testAdminStorage(policy.id)
    toast.success(res?.message || '连接成功')
  } catch (err) {
    toast.error(err?.message || '连接测试失败')
  } finally {
    testingId.value = 0
  }
}

async function handleSetDefault(policy) {
  if (defaultBusyId.value) return
  defaultBusyId.value = policy.id
  try {
    await setAdminDefaultStorage(policy.id)
    toast.success(`全局默认存储已切换为「${policy.name}」`)
    await load()
  } catch (err) {
    toast.error(err?.message || '设置默认失败')
  } finally {
    defaultBusyId.value = 0
  }
}

function askDelete(policy) {
  deleteState.value = { open: true, policy, busy: false }
}

async function confirmDelete() {
  const policy = deleteState.value.policy
  if (!policy || deleteState.value.busy) return
  deleteState.value.busy = true
  try {
    await deleteAdminStorage(policy.id)
    toast.success('存储策略已删除')
    deleteState.value.open = false
    await load()
  } catch (err) {
    toast.error(err?.message || '删除失败')
  } finally {
    deleteState.value.busy = false
  }
}

onMounted(load)
</script>

<template>
  <div class="flex flex-col gap-4">
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div>
        <h2 class="flex items-center gap-2 text-base font-semibold">
          <Icon name="database" :size="17" class="text-primary" />
          系统存储池
        </h2>
        <p class="mt-1 text-sm text-base-content/60">
          配置系统级存储池（本地 / S3 / OpenList / WebDAV）的分配顺序与容量上限；本地存储池实时展示磁盘剩余可用空间，
          普通用户只能看到系统分配的可用空间与自己的个人存储，不能查看这里的存储池详情。
        </p>
      </div>
      <div class="flex gap-2">
        <button class="btn btn-ghost btn-sm gap-1" type="button" :disabled="loading" @click="load">
          <Icon name="refresh" :size="15" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button class="btn btn-primary btn-sm gap-1" type="button" @click="openCreate">
          <Icon name="plus" :size="15" />
          新建存储池
        </button>
      </div>
    </div>

    <!-- 系统级存储分配策略 -->
    <div class="rounded-box border border-base-300 bg-base-100 p-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="flex items-center gap-2 text-sm font-semibold">
            <Icon name="server" :size="15" class="text-primary" />
            系统级存储空间分配策略
          </h3>
          <p class="mt-1 text-xs text-base-content/60">
            未单独设置个人默认存储的用户，新上传文件按此策略从启用的系统存储池中自动分配；
            分配顺序按下方存储池的“顺序”编号（数字越小越优先）。
          </p>
        </div>
        <button
          class="btn btn-primary btn-sm gap-1"
          type="button"
          :disabled="savingStrategy || loading"
          @click="saveStrategy"
        >
          <span v-if="savingStrategy" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="check" :size="14" />
          保存策略
        </button>
      </div>
      <div class="mt-3 grid gap-2 sm:grid-cols-2">
        <label
          v-for="opt in strategyOptions"
          :key="opt.value"
          class="flex cursor-pointer items-start gap-2 rounded-box border p-3 transition"
          :class="
            allocationStrategy === opt.value
              ? 'border-primary bg-primary/5'
              : 'border-base-300 hover:border-base-content/20'
          "
        >
          <input
            v-model="allocationStrategy"
            type="radio"
            class="radio radio-sm radio-primary mt-0.5"
            :value="opt.value"
            :disabled="savingStrategy"
          />
          <span class="min-w-0">
            <span class="block text-sm font-medium">{{ opt.label }}</span>
            <span class="mt-0.5 block text-xs text-base-content/60">{{ opt.desc }}</span>
          </span>
        </label>
      </div>
    </div>

    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
      <button class="btn btn-ghost btn-xs" type="button" @click="load">重试</button>
    </div>

    <div
      v-if="!items.length && !loading && !error"
      class="rounded-box border border-dashed border-base-300 p-8 text-center text-sm text-base-content/55"
    >
      暂无系统存储池，点击右上角「新建存储池」开始配置。
    </div>

    <div class="overflow-x-auto rounded-box border border-base-300 bg-base-100">
      <table v-if="items.length" class="table table-sm">
        <thead>
          <tr>
            <th>顺序</th>
            <th>存储池</th>
            <th>驱动</th>
            <th>连接信息</th>
            <th>容量 / 剩余可用</th>
            <th>文件数</th>
            <th>状态</th>
            <th class="text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="policy in items" :key="policy.id" class="hover">
            <td>
              <span class="badge badge-outline badge-sm" :title="`分配顺序 priority=${policy.priority}`">
                #{{ policy.priority }}
              </span>
            </td>
            <td>
              <div class="flex items-center gap-1.5">
                <span class="font-medium">{{ policy.name }}</span>
                <span v-if="policy.is_default" class="badge badge-success badge-xs">默认</span>
              </div>
              <div class="text-xs text-base-content/45">
                #{{ policy.id }} · 更新于 {{ formatDateTime(policy.updated_at, 'YYYY-MM-DD') }}
              </div>
            </td>
            <td>
              <span class="badge badge-sm gap-1" :class="driverInfo(policy.driver).badge">
                <Icon :name="driverInfo(policy.driver).icon" :size="12" />
                {{ driverInfo(policy.driver).label }}
              </span>
            </td>
            <td class="max-w-xs">
              <div class="truncate font-mono text-xs" :title="storageSummary(policy)">
                {{ storageSummary(policy) }}
              </div>
              <div class="text-xs text-base-content/45">
                {{ modeLabel(policy.transfer_mode) }}
                <template v-if="policy.has_secret"> · 密钥已配置（脱敏）</template>
              </div>
            </td>
            <td class="min-w-44">
              <template v-if="hasCapacity(policy)">
                <div class="flex items-baseline justify-between gap-2 text-xs">
                  <span class="font-medium">剩余 {{ capacityFreeLabel(policy) }}</span>
                  <span class="text-base-content/50">共 {{ capacityTotalLabel(policy) }}</span>
                </div>
                <progress
                  class="progress progress-primary mt-1 h-1.5 w-full"
                  :value="capacityPercent(policy)"
                  max="100"
                ></progress>
                <div class="mt-0.5 text-[11px] text-base-content/50">
                  已用 {{ formatBytes(policy.used_bytes ?? 0) }}
                  <template v-if="policy.capacity?.limit_bytes">
                    · 上限 {{ formatBytes(policy.capacity.limit_bytes) }}
                  </template>
                  <template v-if="policy.driver === 'local'">
                    · 本地磁盘可用 {{ formatBytes(policy.capacity?.disk_free_bytes ?? 0) }}
                  </template>
                </div>
                <div v-if="policy.capacity?.error" class="mt-0.5 text-[11px] text-error">
                  {{ policy.capacity.error }}
                </div>
              </template>
              <span v-else class="text-xs text-base-content/45">
                未配置容量上限
                <span class="block">已用 {{ formatBytes(policy.used_bytes ?? 0) }}</span>
              </span>
            </td>
            <td class="text-xs">{{ policy.file_count }}</td>
            <td>
              <span
                class="badge badge-sm"
                :class="policy.status === 'active' ? 'badge-success' : 'badge-error'"
              >
                {{ policy.status === 'active' ? '启用' : '停用' }}
              </span>
            </td>
            <td>
              <div class="flex justify-end gap-1">
                <button
                  class="btn btn-ghost btn-xs gap-1"
                  type="button"
                  :disabled="testingId === policy.id"
                  @click="handleTest(policy)"
                >
                  <span
                    v-if="testingId === policy.id"
                    class="loading loading-spinner loading-xs"
                  ></span>
                  <Icon v-else name="link" :size="12" />
                  测试
                </button>
                <button
                  v-if="!policy.is_default && policy.status === 'active'"
                  class="btn btn-ghost btn-xs gap-1"
                  type="button"
                  :disabled="defaultBusyId === policy.id"
                  @click="handleSetDefault(policy)"
                >
                  <Icon name="star" :size="12" />
                  设为默认
                </button>
                <button class="btn btn-ghost btn-xs gap-1" type="button" @click="openEdit(policy)">
                  <Icon name="edit" :size="12" />
                  编辑
                </button>
                <button
                  class="btn btn-ghost btn-xs gap-1 text-error"
                  type="button"
                  :disabled="policy.is_default"
                  :title="policy.is_default ? '默认策略不能删除' : '删除'"
                  @click="askDelete(policy)"
                >
                  <Icon name="trash" :size="12" />
                  删除
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div
      role="note"
      class="rounded-box border border-info/30 bg-info/10 p-3 text-xs leading-relaxed text-base-content/70"
    >
      <p class="font-medium text-base-content/80">说明</p>
      <ul class="mt-1 list-inside list-disc space-y-0.5">
        <li>
          系统级存储分配由管理员设置：默认「顺序填充」，按“顺序”编号从小到大写入，当前存储池写满（本地磁盘剩余空间不足或达到容量上限）
          后自动切换到下一个启用的存储池；所有池均满时上传会返回空间不足。
        </li>
        <li>
          本地存储池的剩余可用空间来自磁盘真实值；可在编辑存储池时为任意驱动设置容量上限（GB，0 = 不限）以提前触发切换。
        </li>
        <li>
          普通用户在存储设置中只能看到系统分配的总可用空间（配额与已用）以及自己的个人存储，不会暴露这里的存储池名称、路径或配置。
        </li>
        <li>已有文件引用的策略不能删除；默认策略不能停用或删除，需先切换其它默认策略。</li>
      </ul>
    </div>

    <StorageFormModal
      :open="formState.open"
      scope="global"
      :policy="formState.policy"
      @close="formState.open = false"
      @saved="load"
    />

    <ConfirmDialog
      :open="deleteState.open"
      title="删除存储策略"
      :message="`确定删除系统存储池「${deleteState.policy?.name || ''}」？仍有关联文件时会被拒绝。`"
      confirm-text="删除"
      danger
      :loading="deleteState.busy"
      @cancel="deleteState.open = false"
      @confirm="confirmDelete"
    />
  </div>
</template>