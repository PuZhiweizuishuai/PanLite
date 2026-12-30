import { defineStore } from 'pinia'
import { ref } from 'vue'

/**
 * 全局轻提示（成功 / 失败 / 信息），由 App.vue 中的 ToastHost 渲染。
 */
export const useToastStore = defineStore('toast', () => {
  const items = ref([])
  let seq = 0

  function remove(id) {
    items.value = items.value.filter((item) => item.id !== id)
  }

  function notify(type, message, duration = 3200) {
    if (!message) return
    seq += 1
    const id = seq
    items.value.push({ id, type, message })
    if (duration > 0) {
      setTimeout(() => remove(id), duration)
    }
    return id
  }

  const success = (message) => notify('success', message)
  const error = (message) => notify('error', message, 4500)
  const info = (message) => notify('info', message)

  return { items, notify, remove, success, error, info }
})
