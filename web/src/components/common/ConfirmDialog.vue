<script setup>
/**
 * 二次确认对话框（危险操作确认，docs/05 §8）。
 */
defineProps({
  open: { type: Boolean, default: false },
  title: { type: String, default: '请确认' },
  message: { type: String, default: '' },
  confirmText: { type: String, default: '确认' },
  cancelText: { type: String, default: '取消' },
  danger: { type: Boolean, default: false },
  loading: { type: Boolean, default: false },
})

defineEmits(['confirm', 'cancel'])
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true" :aria-label="title">
    <div class="modal-box max-w-md">
      <h3 class="text-lg font-semibold">{{ title }}</h3>
      <p v-if="message" class="mt-2 text-sm whitespace-pre-line text-base-content/70">
        {{ message }}
      </p>
      <div class="modal-action">
        <button
          class="btn btn-ghost btn-sm"
          type="button"
          :disabled="loading"
          @click="$emit('cancel')"
        >
          {{ cancelText }}
        </button>
        <button
          class="btn btn-sm"
          :class="danger ? 'btn-error' : 'btn-primary'"
          type="button"
          :disabled="loading"
          @click="$emit('confirm')"
        >
          <span v-if="loading" class="loading loading-spinner loading-xs"></span>
          {{ confirmText }}
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!loading && $emit('cancel')"></div>
  </div>
</template>
