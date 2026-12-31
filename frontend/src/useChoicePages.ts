import { computed, onBeforeUnmount, reactive, ref, shallowRef, watch } from 'vue'
import { explain, page } from './api'
import { withSearch } from './usePages'

export interface RemoteOptions {
  query: string
  active: boolean
  loading: boolean
  error: string
  more: boolean
  hidden?: string
  search: (text: string) => void
  load: () => Promise<void>
}

// Keep the current selection in the native select while the popup displays
// another result set. Only an explicit choice changes the form value.
export function useChoicePages<T extends { id?: string }>(
  path: () => string,
  include: (item: T) => boolean = () => true,
  key: (item: T) => string | undefined = (item) => item.id,
  onError?: (err: unknown) => void,
) {
  const selection = ref('')
  const pinned = shallowRef<T>()
  const results = shallowRef<T[]>([])
  const query = ref('')
  const cursor = ref('')
  const loading = ref(false)
  const error = ref('')
  const visited = new Set<string>()
  let controller: AbortController | undefined
  let timer: number | undefined

  watch(
    selection,
    (value) => {
      pinned.value = value ? results.value.find((item) => key(item) === value) : undefined
    },
    { flush: 'sync' },
  )
  const hidden = computed(() =>
    pinned.value && !results.value.some((row) => key(row) === selection.value)
      ? selection.value
      : undefined,
  )
  const items = computed(() =>
    hidden.value && pinned.value ? [pinned.value, ...results.value] : results.value,
  )

  let revision = 0
  function clear() {
    revision++
    window.clearTimeout(timer)
    controller?.abort()
    visited.clear()
    cursor.value = error.value = ''
    results.value = []
    loading.value = false
  }
  function reset() {
    clear()
    remote.active = false
    selection.value = query.value = ''
  }

  async function load() {
    if (loading.value) return
    controller = new AbortController()
    const { signal } = controller
    loading.value = true
    error.value = ''
    try {
      const url = withSearch(path(), query.value)
      const known = new Set(results.value.map(key))
      do {
        const data = await page<T>(url, cursor.value, signal)
        if (signal.aborted) return
        visited.add(cursor.value)
        cursor.value = visited.has(data.next_cursor) ? '' : data.next_cursor
        const added = data.items.filter((row) => {
          const id = key(row)
          if (!id || known.has(id) || !include(row)) return false
          known.add(id)
          return true
        })
        if (added.length) {
          results.value = results.value.concat(added)
          return
        }
      } while (cursor.value)
    } catch (err) {
      if (!signal.aborted) {
        error.value = explain(err)
        onError?.(err)
      }
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }
  const remote: RemoteOptions = reactive({
    query,
    active: false,
    loading,
    error,
    more: computed(() => !!cursor.value),
    hidden,
    load,
    search(text: string) {
      clear()
      remote.active = true
      query.value = text
      loading.value = true
      timer = window.setTimeout(() => {
        loading.value = false
        void load()
      }, 220)
    },
  })
  // Reopen a draft only with a choice that is still eligible, even if it
  // originally came from a search beyond the initial page.
  async function restore(value: string, search: string) {
    reset()
    let active = revision
    await load()
    const found = () => results.value.some((row) => key(row) === value)
    if (active === revision && search && !found() && cursor.value && !error.value) {
      clear()
      active = revision
      remote.active = true
      query.value = search
      // Permit searches are fuzzy. #51 can match #510 before reaching #51.
      do {
        await load()
      } while (active === revision && !found() && cursor.value && !error.value)
    }
    if (active === revision && found()) selection.value = value
  }
  onBeforeUnmount(reset)
  return { items, loading, error, load, restore, remote, selection, reset }
}
