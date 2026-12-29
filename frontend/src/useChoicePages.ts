import { onBeforeUnmount, reactive, ref } from 'vue'
import { usePages, withSearch } from './usePages'

export interface RemoteOptions {
  query: string
  active: boolean
  loading: boolean
  error: string
  search: (text: string) => void
}

// A server-backed select keeps the popup mounted while the result set changes.
// Query, selection and pagination history always refer to the same filter.
export function useChoicePages<T>(path: () => string, include: (item: T) => boolean) {
  const selection = ref('')
  const query = ref('')
  const pages = usePages<T>(() => withSearch(path(), query.value), include)
  let timer: number | undefined
  const remote: RemoteOptions = reactive({
    query,
    active: false,
    loading: pages.loading,
    error: pages.error,
    search(text: string) {
      window.clearTimeout(timer)
      pages.reset()
      selection.value = ''
      remote.active = true
      query.value = text
      pages.loading.value = true
      timer = window.setTimeout(() => void pages.load(), 220)
    },
  })
  function reset() {
    window.clearTimeout(timer)
    pages.reset()
    remote.active = false
    selection.value = query.value = ''
  }
  onBeforeUnmount(reset)
  return { ...pages, remote, selection, reset }
}
