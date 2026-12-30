<script setup lang="ts">
import { Check, Search } from '@lucide/vue'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { t, translateError } from './i18n'
import type { RemoteOptions } from './useChoicePages'
import { label } from './navigation'

const props = defineProps<{ select: HTMLSelectElement; initial: string; remote?: RemoteOptions }>()
const emit = defineEmits<{ close: [restore?: boolean] }>()
const select = props.select
const root = ref<HTMLElement>()
const search = ref<HTMLInputElement>()
const viewport = ref<HTMLElement>()
const query = ref(props.initial || props.remote?.query || '')
if (props.remote) {
  watch(
    query,
    (text) => {
      if (props.remote && props.remote.query !== text) props.remote.search(text)
    },
    { immediate: true },
  )
}
const selected = ref(select.selectedIndex)
const current = ref(-1)
const listId = 'search-' + useId()
function normalize(value: string) {
  return value.normalize('NFKC').toLowerCase().trim()
}
function options() {
  return Array.from(select.options)
    .filter((option) => !option.hidden)
    .map((option) => ({
      option,
      index: option.index,
      text: option.label,
      match: normalize([option.label, option.value, option.dataset.search || ''].join(' ')),
      disabled: option.matches(':disabled'),
    }))
}
const rows = shallowRef(options())
const matches = computed(() => {
  if (props.remote) {
    if (props.remote.loading && !props.remote.more) return []
    return rows.value.filter((row) => !row.disabled && row.option.value !== props.remote?.hidden)
  }
  const words = normalize(query.value).split(/\s+/)
  return rows.value.filter((row) => words.every((term) => row.match.includes(term)))
})
const enabled = computed(() => matches.value.filter((row) => !row.disabled))
const highlight = computed(() => enabled.value[current.value])
watch(
  enabled,
  (items, previous) => {
    // Appending results must not jump back to the selected row.
    const active = previous?.[current.value]?.option
    if (props.remote && active && items[current.value]?.option === active) return
    const index = items.findIndex((row) => row.index === selected.value)
    current.value = !query.value && index >= 0 ? index : items.length ? 0 : -1
  },
  { immediate: true },
)
watch(
  () => highlight.value?.option,
  () => void nextTick(reveal),
)
function loadMore() {
  const box = viewport.value
  const remote = props.remote
  if (!box || !remote?.more || remote.loading || remote.error) return
  if (box.scrollHeight - box.scrollTop - box.clientHeight <= 50) void remote.load()
}
function reveal() {
  const box = viewport.value
  const row = box?.querySelector<HTMLElement>('.highlight')
  if (!box || !row) return
  const top = row.offsetTop
  if (top < box.scrollTop) box.scrollTop = top
  else if (top + row.offsetHeight > box.scrollTop + box.clientHeight)
    box.scrollTop = top + row.offsetHeight - box.clientHeight
}
function choose(option?: HTMLOptionElement) {
  if (
    !option ||
    option.matches(':disabled') ||
    select.matches(':disabled') ||
    option.closest('select') !== select
  )
    return
  const changed = select.selectedIndex !== option.index
  select.selectedIndex = option.index
  emit('close', true)
  if (changed) {
    select.dispatchEvent(new Event('input', { bubbles: true }))
    select.dispatchEvent(new Event('change', { bubbles: true }))
  }
}
function keyboard(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Tab') {
    emit('close', true)
    return
  }
  if (event.key === 'Escape') emit('close', true)
  else if (event.key === 'Enter') choose(highlight.value?.option)
  else if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
    const count = enabled.value.length
    if (count)
      current.value = (current.value + (event.key === 'ArrowDown' ? 1 : -1) + count) % count
  } else if ((event.key === 'Home' || event.key === 'End') && !query.value) {
    current.value = event.key === 'Home' ? 0 : enabled.value.length - 1
  } else return
  event.preventDefault()
  event.stopPropagation()
}
function outside(event: Event) {
  if (event.target !== select && !root.value?.contains(event.target as Node)) emit('close')
}
function position() {
  const popup = root.value
  if (!popup) return
  const rect = select.getBoundingClientRect()
  const area = window.visualViewport
  const left = (area?.offsetLeft || 0) + 8
  const top = (area?.offsetTop || 0) + 8
  const width = (area?.width || document.documentElement.clientWidth) - 16
  const height = (area?.height || document.documentElement.clientHeight) - 16
  const below = top + height - rect.bottom - 4
  const above = rect.top - top - 4
  const up = below < 236 && above > below
  const size = Math.min(width, Math.max(250, rect.width))
  const limit = Math.min(height, Math.max(155, up ? above : below), 350)
  Object.assign(popup.style, {
    width: size + 'px',
    maxHeight: limit + 'px',
    left: Math.min(left + width - size, Math.max(left, rect.left)) + 'px',
    top: '0px',
  })
  const y = up ? rect.top - popup.offsetHeight - 4 : rect.bottom + 4
  popup.style.top = Math.max(top, Math.min(y, top + height - popup.offsetHeight)) + 'px'
}
const observer = new MutationObserver(() => {
  if (select.matches(':disabled')) return emit('close')
  selected.value = select.selectedIndex
  rows.value = options()
})
watch(
  [matches, () => props.remote?.loading, () => props.remote?.error],
  () => {
    position()
  },
  { flush: 'post' },
)
watch(
  rows,
  () => {
    if (viewport.value?.clientHeight) loadMore()
  },
  { flush: 'post' },
)
onMounted(() => {
  root.value?.showPopover?.()
  position()
  search.value?.focus({ preventScroll: true })
  reveal()
  if (viewport.value?.clientHeight) loadMore()
  observer.observe(select, {
    attributes: true,
    childList: true,
    characterData: true,
    subtree: true,
  })
  document.addEventListener('pointerdown', outside, true)
  document.addEventListener('focusin', outside, true)
  window.addEventListener('resize', position)
  window.addEventListener('scroll', position, true)
  window.visualViewport?.addEventListener('resize', position)
  window.visualViewport?.addEventListener('scroll', position)
})
onBeforeUnmount(() => {
  observer.disconnect()
  document.removeEventListener('pointerdown', outside, true)
  document.removeEventListener('focusin', outside, true)
  window.removeEventListener('resize', position)
  window.removeEventListener('scroll', position, true)
  window.visualViewport?.removeEventListener('resize', position)
  window.visualViewport?.removeEventListener('scroll', position)
})
</script>
<template>
  <div class="search-options" ref="root" popover="manual">
    <div class="query">
      <Search />
      <input
        ref="search"
        type="search"
        role="combobox"
        aria-expanded="true"
        aria-autocomplete="list"
        :aria-controls="listId"
        :aria-activedescendant="highlight ? listId + '-' + highlight.index : undefined"
        :aria-label="label('搜索选项|Search options')"
        :placeholder="label('搜索选项|Search options')"
        v-model="query"
        :maxlength="remote ? 200 : undefined"
        autocomplete="off"
        @keydown="keyboard"
      />
    </div>
    <div
      class="options"
      role="listbox"
      :id="listId"
      ref="viewport"
      @scroll="loadMore"
      :aria-busy="remote?.loading"
      :aria-label="select.getAttribute('aria-label') || label('选项|Options')"
    >
      <div
        v-for="row in matches"
        :key="row.index"
        role="option"
        :id="listId + '-' + row.index"
        :class="{ highlight: row.index === highlight?.index }"
        :aria-selected="row.index === selected"
        :aria-disabled="row.disabled"
        @mousedown.prevent
        @click="choose(row.option)"
      >
        <span>{{ row.text }}</span><Check v-if="row.index === selected" />
      </div>
    </div>
    <small role="status" v-if="remote?.loading">
      {{ matches.length ? label('加载更多…|Loading more…') : label('正在搜索…|Searching…') }}
    </small>
    <small role="alert" v-else-if="remote?.error">
      {{ translateError(remote.error) }}
      <button type="button" class="text" @mousedown.prevent @click="remote.load()">
        {{ t('shell.retry') }}
      </button>
    </small>
    <small role="status" v-else-if="!matches.length">{{
      label('没有匹配的选项|No matching options')
    }}</small>
  </div>
</template>
<style scoped>
.search-options {
  position: fixed;
  inset: auto;
  z-index: 1000;
  margin: 0;
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 7px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 10px;
  box-shadow: 0 8px 35px #041e3130;
  color: var(--ink);
  font-size: 14px;
  line-height: 1.5;
  font-weight: 400;
  text-align: start;
  overflow: hidden;
}
.query {
  position: relative;
}
.query svg {
  position: absolute;
  left: 10px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--muted);
  pointer-events: none;
}
.query input {
  width: 100%;
  min-width: 0;
  max-width: 100%;
  padding: 7px 8px 7px 36px;
  background: var(--canvas);
  border-color: var(--accent);
}
.options {
  position: relative;
  min-height: 0;
  overflow: auto;
  overscroll-behavior: contain;
}
[role='option'] {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  white-space: normal;
  overflow-wrap: anywhere;
  padding: 8px 10px;
  border-radius: 6px;
  min-height: 36px;
  cursor: pointer;
}
[role='option'][aria-selected='true'] {
  color: var(--link);
  font-weight: 550;
}
[role='option'][aria-disabled='true'] {
  opacity: 0.6;
  cursor: not-allowed;
}
[role='option'][aria-disabled='false']:hover {
  background: var(--subtle);
}
[role='option'].highlight {
  background: var(--active);
  color: var(--active-text);
}
small {
  padding: 10px;
  text-align: center;
}
@media (pointer: coarse) {
  .query input {
    font-size: 16px;
  }
  [role='option'] {
    min-height: 42px;
  }
}
</style>
