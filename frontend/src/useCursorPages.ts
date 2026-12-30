import { useListState } from './useListState'
import { computed, onMounted, ref } from 'vue'

export type PageTarget = number | 'next' | 'previous' | 'refresh' | 'poll'

// One cursor per reachable page. The last entry can be the next unvisited page.
// A changed continuation invalidates later positions, never invent a final page.
export function useCursorPages(key?: string) {
  const cursors = ref([''])
  const current = ref(1)
  let restoring = false
  if (key) {
    const stored = useListState(key, () => ({
      current: current.value,
      cursors: [...cursors.value],
    }))
    if (stored) {
      current.value = stored.current
      cursors.value = stored.cursors
      restoring = true
      // Ignore only the synchronous reset performed by initial filter watchers.
      onMounted(() => {
        restoring = false
      })
    }
  }
  const pageNumber = computed(() => current.value)
  const knownPages = computed(() => cursors.value.length)
  const cursor = computed(() => cursors.value[current.value - 1])
  const previous = computed(() => current.value > 1)
  const next = computed(() => cursors.value[current.value] || '')
  function reset() {
    if (restoring) return
    current.value = 1
    cursors.value = ['']
  }
  function jump(target: PageTarget) {
    if (target === 'refresh' || target === 'poll') return true
    const page = typeof target === 'number' ? target : current.value + (target === 'next' ? 1 : -1)
    if (!Number.isInteger(page) || page < 1 || page > knownPages.value || current.value === page)
      return false
    current.value = page
    return true
  }
  // Return false to reload the preceding page when its successor just disappeared.
  function accept(result: { items: readonly unknown[]; next_cursor?: string }) {
    const n = current.value
    const token = result.next_cursor || ''
    if (!result.items.length && !token && n > 1) {
      current.value--
      cursors.value.length = n - 1
      return false
    }
    if (!token || token !== next.value) {
      cursors.value.length = n
      if (token && !cursors.value.includes(token)) cursors.value.push(token)
    }
    return true
  }
  return { pageNumber, knownPages, cursor, previous, next, jump, accept, reset }
}
