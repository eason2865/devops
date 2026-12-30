import { computed, inject, ref } from 'vue'
import { routeLocationKey, routerKey } from 'vue-router'

// Keep a shareable filter in the URL, including for archived pipelines.
export function usePipelineFilter(field: 'pipeline_id' | 'cd_id' = 'pipeline_id') {
  const route = inject(routeLocationKey, null)
  const router = inject(routerKey, null)
  const local = ref('')
  const pipelineId = computed({
    get() {
      const raw = route ? route.query[field] : local.value
      return typeof raw === 'string' && /^(default|[1-9]\d*)$/.test(raw) ? raw : ''
    },
    set(id: string) {
      if (!router || !route) local.value = id
      else
        void router.replace({
          query: { ...route.query, [field]: id || undefined, start: undefined },
        })
    },
  })
  function scoped(path: string) {
    return pipelineId.value
      ? path + (path.includes('?') ? '&' : '?') + field + '=' + pipelineId.value
      : path
  }
  function consumeStart() {
    if (route?.query.start !== '1') return false
    void router?.replace({ query: { ...route.query, start: undefined } })
    return !!pipelineId.value
  }
  return { pipelineId, scoped, consumeStart }
}

// History may be scoped independently by build origin and release destination.
export function useDeliveryFilters() {
  const ci = usePipelineFilter()
  const cd = usePipelineFilter('cd_id')
  const route = inject(routeLocationKey, null)
  const router = inject(routerKey, null)
  // Update both fields in one navigation when a new external release also
  // changed CD destination. Two consecutive router.replace calls can race.
  function showRelease(destination: string, external: boolean) {
    const pipeline = external ? '' : ci.pipelineId.value
    if (!router || !route) {
      ci.pipelineId.value = pipeline
      cd.pipelineId.value = destination
      return
    }
    void router.replace({
      query: {
        ...route.query,
        q: undefined,
        pipeline_id: pipeline || undefined,
        cd_id: destination || undefined,
      },
    })
  }
  return {
    showRelease,
    pipelineId: ci.pipelineId,
    filter: cd.pipelineId,
    scopeBuilds: ci.scoped,
    scoped: (path: string) => ci.scoped(cd.scoped(path)),
  }
}
