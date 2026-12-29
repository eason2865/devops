<script setup lang="ts">
import { onBeforeUnmount, ref, useId } from 'vue'

const props = defineProps<{ text: string; detail?: string }>()
const target = ref<HTMLElement>()
const tip = ref<HTMLElement>()
const id = useId()
let timer: number | undefined

function close() {
  window.clearTimeout(timer)
  tip.value?.hidePopover?.()
}
function keep() {
  window.clearTimeout(timer)
}
function defer() {
  window.clearTimeout(timer)
  timer = window.setTimeout(close, 200)
}
function show() {
  window.clearTimeout(timer)
  const cell = target.value
  const box = tip.value
  if (!cell || !box?.showPopover || (!props.detail && cell.scrollWidth <= cell.clientWidth)) return
  box.showPopover()
  const rect = cell.getBoundingClientRect()
  const left = Math.max(10, Math.min(rect.left, window.innerWidth - box.offsetWidth - 10))
  const below = rect.bottom + 6
  const top =
    below + box.offsetHeight + 10 < window.innerHeight
      ? below
      : Math.max(10, rect.top - box.offsetHeight - 6)
  Object.assign(box.style, { left: left + 'px', top: top + 'px' })
}
function toggle(event: Event) {
  const open = (event as ToggleEvent).newState === 'open'
  if (open) {
    window.addEventListener('scroll', close)
    window.addEventListener('resize', close)
  } else cleanup()
}
function cleanup() {
  window.clearTimeout(timer)
  window.removeEventListener('scroll', close)
  window.removeEventListener('resize', close)
}
onBeforeUnmount(cleanup)
</script>
<template>
  <span class="cell-wrap">
    <span
      class="cell-text"
      ref="target"
      tabindex="0"
      :aria-describedby="detail ? id : undefined"
      @pointerenter="show"
      @pointerleave="$event.pointerType !== 'touch' && defer()"
      @focus="show"
      @blur="close"
      @click="show"
      @keydown.esc="close"
      >{{ text }}</span
    >
    <span
      class="cell-tip"
      :id="id"
      ref="tip"
      popover="auto"
      role="tooltip"
      @toggle="toggle"
      @pointerenter="keep"
      @pointerleave="defer"
      >{{ detail || text }}</span
    >
  </span>
</template>
<style scoped>
.cell-wrap {
  display: block;
  min-width: 0;
  max-width: 100%;
}
.cell-text {
  display: block;
  min-width: 0;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cell-text[aria-describedby] {
  cursor: help;
  text-decoration: underline dotted var(--muted);
  text-underline-offset: 4px;
}
.cell-tip {
  position: fixed;
  margin: 0;
  inset: auto;
  width: max-content;
  max-width: min(440px, 100vw - 20px);
  max-height: 42dvh;
  overflow: auto;
  border: 1px solid var(--line);
  background: var(--surface);
  color: var(--ink);
  border-radius: 8px;
  box-shadow: 0 6px 22px #00172f30;
  padding: 10px 14px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font:
    13px/1.65 system-ui,
    sans-serif;
  text-align: left;
  user-select: text;
}
</style>
