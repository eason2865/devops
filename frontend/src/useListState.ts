import { getCurrentInstance, inject, onBeforeUnmount, shallowRef } from 'vue'
import { routeLocationKey } from 'vue-router'

// Remember navigation state only. Keep API results, editor content and credentials out.
const entries = new Map<string, Map<string, unknown>>()
let generation = 0
let sequence = Date.now()
export function clearListState() {
  generation++
  entries.clear()
}

export function useListState<T>(field: string, read: () => T): T | undefined {
  const route = getCurrentInstance() && inject(routeLocationKey, null)
  const position = route && window.history.state?.position
  if (!route || !Number.isInteger(position)) return
  // A new push after Back can reuse both the position and the URL.
  let token = window.history.state.listEntry
  if (!token) {
    token = ++sequence
    window.history.replaceState({ ...window.history.state, listEntry: token }, '')
  }
  const key = token + ':' + position + ':' + route.path
  const session = generation
  const previous = entries.get(key)?.get(field) as T | undefined
  onBeforeUnmount(() => {
    if (session !== generation) return
    const entry = entries.get(key) ?? new Map<string, unknown>()
    entry.set(field, read())
    entries.delete(key)
    entries.set(key, entry)
    if (entries.size > 80) entries.delete(entries.keys().next().value!)
  })
  return previous
}

export function useListValue<T extends string | number | boolean>(field: string, initial: T) {
  const value = shallowRef<T>(initial)
  value.value = useListState(field, () => value.value) ?? initial
  return value
}
