<script setup lang="ts">
import { Bell } from '@lucide/vue'
import { ref, onBeforeUnmount, onMounted, watch } from 'vue'
import { request, type User } from './api'
import { label } from './navigation'

const props = defineProps<{ me: User }>()
const unread = ref(0)
const interval = 30_000
let delay = interval
let timer: number | undefined
let controller: AbortController | undefined

function stop() {
  window.clearTimeout(timer)
  controller?.abort()
}
function schedule() {
  if (!document.hidden) timer = window.setTimeout(refresh, delay)
}
async function refresh() {
  stop()
  if (document.hidden) return
  controller = new AbortController()
  const { signal } = controller
  try {
    const result = await request<{ unread: number }>('/notices?count_only=true', { signal })
    if (signal.aborted) return
    unread.value = result.unread
    delay = interval
  } catch {
    if (!signal.aborted) delay = Math.min(delay * 2, 300_000)
  } finally {
    if (!signal.aborted) schedule()
  }
}
function sync(event: Event) {
  const { user, count } = (event as CustomEvent).detail
  if (user !== props.me.id) return
  stop()
  unread.value = count
  delay = interval
  schedule()
}
watch(
  () => props.me.id,
  () => {
    unread.value = 0
    delay = interval
    void refresh()
  },
)
onMounted(() => {
  void refresh()
  document.addEventListener('visibilitychange', refresh)
  window.addEventListener('notice-count', sync)
  window.addEventListener('notice-refresh', refresh)
})
onBeforeUnmount(() => {
  stop()
  document.removeEventListener('visibilitychange', refresh)
  window.removeEventListener('notice-count', sync)
  window.removeEventListener('notice-refresh', refresh)
})
</script>
<template>
  <RouterLink
    class="icon notice-bell"
    to="/messages"
    :title="label('消息中心|Message center')"
    :aria-label="label('消息中心|Message center') + ' · ' + unread + ' ' + label('未读|unread')"
  >
    <Bell /><span v-if="unread">{{ unread > 99 ? '99+' : unread }}</span>
  </RouterLink>
</template>
<style scoped>
.notice-bell {
  position: relative;
  display: grid;
  place-items: center;
  color: var(--muted);
  border-radius: 8px;
  flex: none;
  width: 34px;
  height: 36px;
  padding: 0;
}
.notice-bell span {
  position: absolute;
  top: 0;
  right: 0;
  border-radius: 12px;
  font-size: 10px;
  line-height: 15px;
  min-width: 15px;
  padding: 0 3px;
  background: #176ab9;
  color: #fff;
  font-weight: 700;
}

.notice-bell:hover,
.notice-bell.router-link-active {
  background: var(--active);
  color: var(--active-text);
}
</style>
