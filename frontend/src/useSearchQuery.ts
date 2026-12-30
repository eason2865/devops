import { inject, onBeforeUnmount, ref, watch } from 'vue'
import { routeLocationKey, routerKey } from 'vue-router'

// Keep list searches on their history entry without pushing one entry per keystroke.
export function useSearchQuery(maxLength = 100) {
  const route = inject(routeLocationKey, null)
  const router = inject(routerKey, null)
  const path = route?.path
  const fromRoute = () =>
    typeof route?.query.q === 'string' ? route.query.q.slice(0, maxLength) : ''
  const value = ref(fromRoute())
  if (route && router) {
    watch(value, (q) => {
      if (route.path === path && q !== fromRoute())
        void router.replace({ query: { ...route.query, q: q || undefined } })
    })
    watch(fromRoute, (q) => {
      if (route.path === path) value.value = q
    })
  }
  return value
}

export function useRecordSearch() {
  const query = useSearchQuery(200)
  const search = ref(query.value.trim())
  let timer: number
  watch(query, (value) => {
    window.clearTimeout(timer)
    timer = window.setTimeout(() => {
      search.value = value.trim()
    }, 250)
  })
  onBeforeUnmount(() => window.clearTimeout(timer))
  return { query, search }
}
