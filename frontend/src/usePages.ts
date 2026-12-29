import { computed, ref, shallowRef } from 'vue'
import { explain, page } from './api'

// Clear old rows and abort stale requests before changing page or project.
export function usePages<T>(url: () => string, include: (row: T) => boolean = () => true) {
  const items = shallowRef<T[]>([])
  const cursors = ref([''])
  const next = ref('')
  const loading = ref(false)
  const error = ref('')
  let controller: AbortController | undefined
  function reset() {
    controller?.abort()
    cursors.value = ['']
    next.value = error.value = ''
    items.value = []
    loading.value = false
  }
  async function load(direction: 'next' | 'previous' | 'refresh' | 'poll' = 'refresh') {
    controller?.abort()
    controller = new AbortController()
    const { signal } = controller
    if (direction === 'next' && next.value) cursors.value.push(next.value)
    if (direction === 'previous' && cursors.value.length > 1) cursors.value.pop()
    loading.value = true
    if (direction !== 'poll') {
      items.value = []
      error.value = next.value = ''
    }
    try {
      const result = await page<T>(url(), cursors.value.at(-1), signal)
      if (signal.aborted) return
      // The last row may disappear while this page is open.
      if (!result.items.length && !result.next_cursor && cursors.value.length > 1) {
        await load('previous')
        return
      }
      error.value = ''
      items.value = result.items.filter(include)
      next.value = result.next_cursor
    } catch (err) {
      if (!signal.aborted) {
        items.value = []
        next.value = ''
        error.value = explain(err)
      }
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }
  return {
    items,
    next,
    pageNumber: computed(() => cursors.value.length),
    previous: computed(() => cursors.value.length > 1),
    loading,
    error,
    load,
    reset,
  }
}
