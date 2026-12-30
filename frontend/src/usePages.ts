import { ref, shallowRef } from 'vue'
import { ApiError, explain, page } from './api'
import { useCursorPages, type PageTarget } from './useCursorPages'

export function transientReadError(err: unknown) {
  if (err instanceof ApiError) return err.status === 429 || err.status >= 500
  return err instanceof TypeError || (err instanceof DOMException && err.name === 'TimeoutError')
}

export function withSearch(path: string, query: string) {
  const q = query.trim()
  return q ? path + (path.includes('?') ? '&' : '?') + new URLSearchParams({ q }) : path
}

// Clear old rows and abort stale requests before changing page or project.
export function usePages<T>(
  url: () => string,
  include: (row: T) => boolean = () => true,
  key?: string,
) {
  const items = shallowRef<T[]>([])
  const history = useCursorPages(key)
  const loading = ref(false)
  const error = ref('')
  const stale = ref(false)
  let controller: AbortController | undefined
  function reset() {
    controller?.abort()
    history.reset()
    stale.value = false
    error.value = ''
    items.value = []
    loading.value = false
  }
  async function load(direction: PageTarget = 'refresh', keepOnFailure = false) {
    if (!history.jump(direction)) return
    controller?.abort()
    controller = new AbortController()
    const { signal } = controller
    loading.value = true
    if (direction !== 'poll') {
      stale.value = false
      items.value = []
      error.value = ''
    }
    try {
      const path = url()
      while (!signal.aborted) {
        const result = await page<T>(path, history.cursor.value, signal)
        if (signal.aborted) return
        if (!history.accept(result)) continue
        stale.value = false
        error.value = ''
        items.value = result.items.filter(include)
        return
      }
    } catch (err) {
      if (!signal.aborted) {
        stale.value =
          keepOnFailure && direction === 'poll' && !!items.value.length && transientReadError(err)
        if (!stale.value) items.value = []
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
    stale,
    poll: () => load('poll', true),
    error,
    load,
    reset,
  }
}
