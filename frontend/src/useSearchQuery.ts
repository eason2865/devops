import { inject, ref, watch } from 'vue'
import { routeLocationKey, routerKey } from 'vue-router'

// Keep list searches on their history entry without pushing one entry per keystroke.
export function useSearchQuery() {
  const route = inject(routeLocationKey, null)
  const router = inject(routerKey, null)
  const path = route?.path
  const fromRoute = () => (typeof route?.query.q === 'string' ? route.query.q.slice(0, 100) : '')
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
