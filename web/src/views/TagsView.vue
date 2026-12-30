<script setup>
import { onMounted, reactive } from 'vue'
import { createTag, deleteTag, updateTag } from '@/api/tags'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/common/Icon.vue'
import { useTagsStore } from '@/stores/tags'
import { useToastStore } from '@/stores/toast'

/** 标签管理页 `/tags`（docs/05 §4.2）：创建 / 编辑（名称 + 颜色）/ 删除标签。 */
const tagsStore = useTagsStore()
const toast = useToastStore()

const PALETTE = [
  '#0082c9',
  '#16a34a',
  '#dc2626',
  '#d97706',
  '#7c3aed',
  '#0891b2',
  '#db2777',
  '#64748b',
]

const dialog = reactive({
  open: false,
  mode: 'create',
  id: 0,
  name: '',
  color: PALETTE[0],
  saving: false,
  error: '',
})
const removeState = reactive({ open: false, tag: null, loading: false })

onMounted(() => tagsStore.load(true))

function openCreate() {
  Object.assign(dialog, {
    open: true,
    mode: 'create',
    id: 0,
    name: '',
    color: PALETTE[0],
    saving: false,
    error: '',
  })
}

function openEdit(tag) {
  Object.assign(dialog, {
    open: true,
    mode: 'edit',
    id: tag.id,
    name: tag.name,
    color: tag.color || PALETTE[0],
    saving: false,
    error: '',
  })
}

async function submit() {
  if (dialog.saving) return
  const name = dialog.name.trim()
  if (!name) {
    dialog.error = '请输入标签名称'
    return
  }
  dialog.saving = true
  dialog.error = ''
  try {
    if (dialog.mode === 'create') {
      await createTag({ name, color: dialog.color })
      toast.success('标签已创建')
    } else {
      await updateTag(dialog.id, { name, color: dialog.color })
      toast.success('标签已更新')
    }
    dialog.open = false
    await tagsStore.load(true)
  } catch (err) {
    dialog.error = err?.message || '保存失败'
  } finally {
    dialog.saving = false
  }
}

function askDelete(tag) {
  removeState.tag = tag
  removeState.open = true
}

async function confirmDelete() {
  if (!removeState.tag || removeState.loading) return
  removeState.loading = true
  try {
    await deleteTag(removeState.tag.id)
    toast.success(`已删除标签「${removeState.tag.name}」`)
    removeState.open = false
    await tagsStore.load(true)
  } catch (err) {
    toast.error(err?.message || '删除失败')
  } finally {
    removeState.loading = false
  }
}
</script>

<template>
  <div class="mx-auto max-w-5xl p-4 sm:p-6">
    <div class="mb-4 flex flex-wrap items-end justify-between gap-2">
      <div>
        <h1 class="text-xl font-semibold">标签管理</h1>
        <p class="mt-1 text-sm text-base-content/60">
          为文件与文件夹打标签，按标签跨目录筛选；标签删除后不会删除文件本身。
        </p>
      </div>
      <button class="btn btn-primary btn-sm gap-1" type="button" @click="openCreate">
        <Icon name="plus" :size="16" />
        新建标签
      </button>
    </div>

    <div class="mb-4 flex items-center gap-1 text-xs text-base-content/50">
      <span>提示：在文件详情侧栏可直接勾选 / 新建标签，也可在标签页的批量操作中管理文件。</span>
    </div>

    <div
      v-if="tagsStore.loading && !tagsStore.items.length"
      class="flex items-center gap-2 py-10 text-sm text-base-content/50"
    >
      <span class="loading loading-spinner loading-sm"></span>
      正在加载标签…
    </div>

    <div
      v-else-if="!tagsStore.items.length"
      class="flex flex-col items-center gap-3 rounded-box border border-dashed border-base-300 bg-base-100 px-6 py-14 text-center"
    >
      <Icon name="tag" :size="40" class="text-base-content/30" />
      <p class="text-sm text-base-content/60">还没有创建标签</p>
      <button class="btn btn-primary btn-sm gap-1" type="button" @click="openCreate">
        <Icon name="plus" :size="15" />
        创建第一个标签
      </button>
    </div>

    <div v-else class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
      <div
        v-for="tag in tagsStore.items"
        :key="tag.id"
        class="flex flex-col overflow-hidden rounded-box border border-base-300 bg-base-100 transition-shadow hover:shadow-md"
      >
        <div class="h-1.5 w-full" :style="{ backgroundColor: tag.color || '#0082c9' }"></div>
        <div class="flex flex-1 flex-col gap-3 p-3">
          <div class="flex items-start gap-2">
            <span
              class="mt-0.5 inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg"
              :style="{
                backgroundColor: `${tag.color || '#0082c9'}1f`,
                color: tag.color || '#0082c9',
              }"
            >
              <Icon name="tag" :size="18" />
            </span>
            <div class="min-w-0 flex-1">
              <h2 class="truncate font-medium" :title="tag.name">{{ tag.name }}</h2>
              <p class="text-xs text-base-content/50">{{ tag.file_count }} 个文件 / 文件夹</p>
            </div>
            <div class="flex items-center gap-0.5">
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                title="编辑标签"
                aria-label="编辑标签"
                @click="openEdit(tag)"
              >
                <Icon name="edit" :size="15" />
              </button>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square text-error"
                title="删除标签"
                aria-label="删除标签"
                @click="askDelete(tag)"
              >
                <Icon name="trash" :size="15" />
              </button>
            </div>
          </div>
          <div class="mt-auto flex items-center justify-between gap-2">
            <span class="font-mono text-[11px] text-base-content/40">{{
              tag.color || '默认颜色'
            }}</span>
            <RouterLink :to="`/tags/${tag.id}`" class="btn btn-outline btn-xs gap-1">
              查看文件
              <Icon name="chevron-right" :size="12" />
            </RouterLink>
          </div>
        </div>
      </div>
    </div>

    <!-- 创建 / 编辑标签弹窗 -->
    <div
      v-if="dialog.open"
      class="modal modal-open"
      role="dialog"
      aria-modal="true"
      :aria-label="dialog.mode === 'create' ? '新建标签' : '编辑标签'"
    >
      <div class="modal-box max-w-md">
        <h3 class="text-lg font-semibold">
          {{ dialog.mode === 'create' ? '新建标签' : '编辑标签' }}
        </h3>
        <div class="mt-3 space-y-3">
          <div>
            <label class="label py-1 text-xs text-base-content/60" for="tag-name">标签名称</label>
            <input
              id="tag-name"
              v-model="dialog.name"
              class="input input-bordered w-full"
              maxlength="32"
              placeholder="例如：工作 / 发票 / 照片"
              @keyup.enter="submit"
            />
          </div>
          <div>
            <span class="label py-1 text-xs text-base-content/60">标签颜色</span>
            <div class="flex flex-wrap gap-2">
              <button
                v-for="color in PALETTE"
                :key="color"
                type="button"
                class="h-7 w-7 rounded-full border-2 transition-transform hover:scale-110"
                :class="dialog.color === color ? 'border-base-content' : 'border-transparent'"
                :style="{ backgroundColor: color }"
                :aria-label="`选择颜色 ${color}`"
                :aria-pressed="dialog.color === color"
                @click="dialog.color = color"
              ></button>
            </div>
            <p class="mt-1.5 text-xs text-base-content/45">已选颜色：{{ dialog.color }}</p>
          </div>
          <p v-if="dialog.error" class="text-sm text-error">{{ dialog.error }}</p>
        </div>
        <div class="modal-action">
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="dialog.saving"
            @click="dialog.open = false"
          >
            取消
          </button>
          <button
            class="btn btn-primary btn-sm"
            type="button"
            :disabled="dialog.saving"
            @click="submit"
          >
            <span v-if="dialog.saving" class="loading loading-spinner loading-xs"></span>
            {{ dialog.mode === 'create' ? '创建' : '保存' }}
          </button>
        </div>
      </div>
      <div class="modal-backdrop" @click="!dialog.saving && (dialog.open = false)"></div>
    </div>

    <ConfirmDialog
      :open="removeState.open"
      :title="`删除标签「${removeState.tag?.name || ''}」？`"
      message="删除标签会解除全部文件与该标签的绑定，文件本身不受影响。"
      confirm-text="删除标签"
      danger
      :loading="removeState.loading"
      @confirm="confirmDelete"
      @cancel="removeState.open = false"
    />
  </div>
</template>
