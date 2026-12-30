import { useListValue } from './useListState'
import { computed, ref, watch, type WatchSource } from 'vue'

// For bounded collections fetched in full. API cursors stay with usePages.
export function useLocalPages<T>(
  source: () => readonly T[],
  filters: WatchSource[] = [],
  pageSize = 20,
  key?: string,
) {
  const size = Number.isSafeInteger(pageSize) && pageSize > 0 ? pageSize : 20
  const items = computed(source)
  const current = key ? useListValue<number>(key, 1) : ref(1)
  const pageCount = computed(() => Math.max(1, Math.ceil(items.value.length / size)))
  const pageNumber = computed({
    get: () => Math.min(current.value, pageCount.value),
    set: (n: number) => {
      current.value = Number.isInteger(n) ? Math.max(1, Math.min(n, pageCount.value)) : 1
    },
  })
  const pageRows = computed(() => {
    const start = (pageNumber.value - 1) * size
    return items.value.slice(start, start + size)
  })
  if (filters.length)
    watch(filters, () => {
      current.value = 1
    })
  watch(pageCount, (pages) => {
    if (current.value > pages) current.value = pages
  })
  return { pageNumber, pageCount, pageRows }
}
