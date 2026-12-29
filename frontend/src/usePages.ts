import { ref, shallowRef } from 'vue'
import { explain, page } from './api'
import { useCursorPages, type PageTarget } from './useCursorPages'

export function withSearch(path: string, query: string) {
  const q = query.trim()
  return q ? path + (path.includes('?') ? '&' : '?') + new URLSearchParams({ q }) : path
}

// Clear old rows and abort stale requests before changing page or project.
export function usePages<T>(url: () => string, include: (row: T) => boolean = () => true) {
  const items = shallowRef<T[]>([])
  const history = useCursorPages()
  const loading = ref(false)
  const error = ref('')
  let controller: AbortController | undefined
  function reset() {
    controller?.abort()
    history.reset()
    error.value = ''
    items.value = []
    loading.value = false
  }
  async function load(direction: PageTarget = 'refresh') {
    if (!history.jump(direction)) return
    controller?.abort()
    controller = new AbortController()
    const { signal } = controller
    loading.value = true
    if (direction !== 'poll') {
      items.value = []
      error.value = ''
    }
    try {
      const path = url()
      while (!signal.aborted) {
        const result = await page<T>(path, history.cursor.value, signal)
        if (signal.aborted) return
        if (!history.accept(result)) continue
        error.value = ''
        items.value = result.items.filter(include)
        return
      }
    } catch (err) {
      if (!signal.aborted) {
        items.value = []
        error.value = explain(err)
      }
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }
  return {
    items,
    next: history.next,
    previous: history.previous,
    pageNumber: history.pageNumber,
    knownPages: history.knownPages,
    loading,
    error,
    load,
    reset,
  }
}
