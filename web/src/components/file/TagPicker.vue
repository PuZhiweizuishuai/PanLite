<script setup>
import { computed, ref } from 'vue'
import { createTag } from '@/api/tags'
import TagBadge from '@/components/file/TagBadge.vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 标签选择器：勾选 / 取消已选标签，支持内联「新建标签」（名称 + 8 色预设）。
 */
const props = defineProps({
  modelValue: { type: Array, default: () => [] },
  tags: { type: Array, default: () => [] },
  disabled: { type: Boolean, default: false },
})

const emit = defineEmits(['update:modelValue', 'created'])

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

const showCreate = ref(false)
const newName = ref('')
const newColor = ref(PALETTE[0])
const creating = ref(false)
const error = ref('')

const selectedSet = computed(() => new Set(props.modelValue))

function toggle(tag) {
  if (props.disabled) return
  const next = new Set(selectedSet.value)
  if (next.has(tag.id)) next.delete(tag.id)
  else next.add(tag.id)
  emit('update:modelValue', Array.from(next))
}

async function submitCreate() {
  if (creating.value) return
  const name = newName.value.trim()
  if (!name) {
    error.value = '请输入标签名称'
    return
  }
  creating.value = true
  error.value = ''
  try {
    const tag = await createTag({ name, color: newColor.value })
    emit('created', tag)
    emit('update:modelValue', [...props.modelValue, tag.id])
    newName.value = ''
    showCreate.value = false
  } catch (err) {
    error.value = err?.message || '创建标签失败'
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <div class="space-y-2">
    <div class="flex flex-wrap gap-1.5">
      <button
        v-for="tag in tags"
        :key="tag.id"
        type="button"
        class="rounded-full focus:outline-none disabled:opacity-50"
        :disabled="disabled"
        :aria-pressed="selectedSet.has(tag.id)"
        @click="toggle(tag)"
      >
        <TagBadge :tag="tag" :active="selectedSet.has(tag.id)" />
      </button>
      <span v-if="!tags.length" class="text-xs text-base-content/50">暂无标签</span>
    </div>

    <div v-if="!disabled">
      <button
        v-if="!showCreate"
        type="button"
        class="btn btn-ghost btn-xs gap-1 text-primary"
        @click="showCreate = true"
      >
        <Icon name="plus" :size="13" />
        新建标签
      </button>
      <div v-else class="space-y-2 rounded-box border border-base-300 p-2">
        <input
          v-model="newName"
          class="input input-bordered input-xs w-full"
          maxlength="32"
          placeholder="标签名称"
          aria-label="新标签名称"
          @keyup.enter="submitCreate"
        />
        <div class="flex flex-wrap gap-1">
          <button
            v-for="color in PALETTE"
            :key="color"
            type="button"
            class="h-5 w-5 rounded-full border-2"
            :class="newColor === color ? 'border-base-content' : 'border-transparent'"
            :style="{ backgroundColor: color }"
            :aria-label="`选择颜色 ${color}`"
            @click="newColor = color"
          ></button>
        </div>
        <p v-if="error" class="text-xs text-error">{{ error }}</p>
        <div class="flex justify-end gap-1">
          <button
            type="button"
            class="btn btn-ghost btn-xs"
            :disabled="creating"
            @click="showCreate = false"
          >
            取消
          </button>
          <button
            type="button"
            class="btn btn-primary btn-xs"
            :disabled="creating"
            @click="submitCreate"
          >
            <span v-if="creating" class="loading loading-spinner loading-xs"></span>
            创建
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
