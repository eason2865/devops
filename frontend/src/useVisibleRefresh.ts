import { onBeforeUnmount, onMounted, watch } from 'vue'

// The caller returns zero for deep pages, pending requests and open forms.
// Schedule the next read after state settles, never queue overlapping reads.
export function useVisibleRefresh(interval: () => number, refresh: () => void) {
  let timer: number | undefined
  function schedule() {
    window.clearTimeout(timer)
    const delay = interval()
    if (delay && !document.hidden) timer = window.setTimeout(tick, delay)
  }
  function tick() {
    if (
      !document.hidden &&
      interval() &&
      !document.querySelector('dialog[open], select[aria-expanded="true"]')
    )
      refresh()
    schedule()
  }
  watch(interval, schedule)
  onMounted(() => {
    schedule()
    document.addEventListener('visibilitychange', tick)
  })
  onBeforeUnmount(() => {
    window.clearTimeout(timer)
    document.removeEventListener('visibilitychange', tick)
  })
}
