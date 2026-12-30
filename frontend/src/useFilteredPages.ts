import { computed, onBeforeUnmount, watch } from 'vue'
import { usePages } from './usePages'

// Bind the cursor history to the exact filters that produced it.
export function useFilteredPages<T>(base: string, filters: () => Record<string, string>) {
  const url = computed(() => {
    const params = new URLSearchParams()
    for (const [key, value] of Object.entries(filters())) {
      if (value.trim()) params.set(key, value.trim())
    }
    return params.size ? base + '?' + params : base
  })
  const pages = usePages<T>(() => url.value, undefined, base)
  let timer: number | undefined
  function refresh() {
    window.clearTimeout(timer)
    pages.reset()
    return pages.load()
  }
  watch(
    url,
    (_, prev) => {
      window.clearTimeout(timer)
      pages.reset()
      if (!prev) void pages.load()
      else {
        pages.loading.value = true
        timer = window.setTimeout(() => void pages.load(), 220)
      }
    },
    { immediate: true },
  )
  onBeforeUnmount(() => {
    window.clearTimeout(timer)
    pages.reset()
  })
  return { ...pages, refresh, filtered: computed(() => url.value !== base) }
}
