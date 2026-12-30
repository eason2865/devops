<script setup lang="ts">
import {
  ArrowDownToLine,
  ChevronDown,
  ChevronUp,
  Download,
  Maximize2,
  Minimize2,
  RefreshCw,
  Search,
  WrapText,
} from '@lucide/vue'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, explain, request, type Run } from './api'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { taskName } from './stages'
import { transientReadError } from './usePages'

interface StageLog {
  stage: string
  content: string
  truncated: boolean
  extended?: boolean
  complete: boolean
  updated_at: string
}
interface RunLogs {
  status: Run['status']
  items: StageLog[]
}
const props = defineProps<{
  path: string
  runId: string
  initialStage?: string
  fixedStage?: string
  paused?: boolean
  taskOptions?: Run['task_options']
}>()

const fullscreen = defineModel<boolean>('fullscreen', { default: false })
const toggleLabel = computed(() =>
  label(fullscreen.value ? '还原窗口|Restore window' : '全屏|Full screen'),
)
const log = ref<RunLogs>()
const retained = ref(false)
const choice = ref(props.initialStage || '')
const stage = computed(() => props.fixedStage ?? choice.value)
const loading = ref(false)
const error = ref('')
const wrap = ref(true)
const pane = ref<HTMLPreElement>()
const controller = new AbortController()
let timer: number | undefined
const retryDelay = ref(0)

const active = computed(() => log.value?.status === 'pending' || log.value?.status === 'running')
const selected = computed(() =>
  (log.value?.items || []).filter((item) => !stage.value || stage.value === item.stage),
)
const updated = computed(() => {
  // The API orders snapshots by pipeline stage, not by write time.
  const last = Math.max(...selected.value.map((item) => Date.parse(item.updated_at)))
  return Number.isFinite(last)
    ? new Date(last).toLocaleTimeString(locale.value, { hourCycle: 'h23' })
    : ''
})
const text = computed(() =>
  selected.value
    .map((item) => {
      const notes = props.fixedStage ? [] : [taskName(item.stage, props.taskOptions)]
      if (item.extended) notes.push(label('仅显示日志末尾|Showing log tail'))
      else if (item.truncated) notes.push(label('早期输出已截断|Earlier output was truncated'))
      if (!item.complete)
        notes.push(active.value ? label('实时片段|Live snapshot') : label('未完整回传|Partial log'))
      return (
        (notes.length ? '── ' + notes.join(' · ') + ' ──\n' : '') +
        (item.content || label('此阶段无输出|No output from this stage'))
      )
    })
    .join('\n\n'),
)
const hasMore = computed(() => selected.value.some((item) => item.extended))
const keyword = ref('')
const current = ref(0)
const matches = computed(() => {
  if (!keyword.value || !text.value) return []
  // Literal matching preserves offsets even when Unicode case folding changes length.
  const pattern = new RegExp(keyword.value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'giu')
  const positions: number[] = []
  while (pattern.test(text.value)) positions.push(pattern.lastIndex - keyword.value.length)
  return positions
})
// With very frequent matches, mark just the active hit to bound the DOM.
// All hits remain navigable, and the underlying log stays plain text.
const frequent = computed(() => matches.value.length > 500)
const chunks = computed(() => {
  const hits = matches.value
  const parts: { plain: string; hit?: string; index?: number }[] = []
  const first = frequent.value ? current.value : 0
  const end = frequent.value ? first + 1 : hits.length
  let start = 0
  for (let index = first; index < end; index++) {
    const offset = hits[index]
    parts.push({
      plain: text.value.slice(start, offset),
      hit: text.value.slice(offset, offset + keyword.value.length),
      index,
    })
    start = offset + keyword.value.length
  }
  parts.push({ plain: text.value.slice(start) })
  return parts
})
async function reveal() {
  await nextTick()
  const el = pane.value
  const hit = el?.querySelector('mark.current')
  if (!el || !hit) return
  // Scroll the log pane only, leaving the input and page focus untouched.
  const box = el.getBoundingClientRect()
  const match = hit.getBoundingClientRect()
  el.scrollTop += match.top - box.top - (el.clientHeight - match.height) / 2
  if (!wrap.value) el.scrollLeft += match.left - box.left - (el.clientWidth - match.width) / 2
}
function move(step: number) {
  const count = matches.value.length
  if (!count) return
  current.value = (current.value + step + count) % count
  void reveal()
}
function clear(event: KeyboardEvent) {
  if (!keyword.value) return
  event.preventDefault()
  event.stopPropagation()
  keyword.value = ''
}
watch([keyword, stage], () => {
  current.value = 0
  if (keyword.value) void reveal()
})
watch(matches, (hits, old) => {
  current.value = Math.max(0, Math.min(current.value, hits.length - 1))
  if (!old.length && hits.length) void reveal()
})
watch([wrap, fullscreen], () => {
  if (keyword.value) void reveal()
})
function download() {
  if (!text.value) return
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob([text.value], { type: 'text/plain;charset=utf-8' }))
  link.download = ('run-' + props.runId + (stage.value ? '-' + stage.value : '') + '.log').replace(
    /[^a-zA-Z0-9_.-]/g,
    '_',
  )
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
const empty = computed(() => {
  if (!log.value) return t('runs.loading')
  if (log.value.status === 'pending')
    return label('排队中，运行开始后会自动刷新。|Queued. Logs will refresh automatically.')
  if (active.value) return label('正在等待阶段输出…|Waiting for stage output…')
  if (stage.value) return label('此阶段暂无可用日志。|No logs are available for this stage.')
  return label('此运行没有可用的控制台日志。|No console logs are available for this run.')
})

function bottom() {
  if (pane.value) pane.value.scrollTop = pane.value.scrollHeight
}
watch(
  stage,
  () => {
    if (pane.value) pane.value.scrollTop = 0
  },
  { flush: 'post' },
)

// A retry can replace the run's entire log. Keep expanded output only for
// completed stages whose latest snapshot still matches the displayed text.
function mergeTails(items: StageLog[], previous: StageLog[]) {
  const byStage = new Map(previous.map((item) => [item.stage, item]))
  return items.map((item) => {
    const prior = byStage.get(item.stage)
    if (
      item.extended &&
      item.complete &&
      prior?.complete &&
      !prior.extended &&
      prior.updated_at &&
      prior.updated_at === item.updated_at &&
      prior.content.length > item.content.length &&
      prior.content.endsWith(item.content)
    )
      return prior
    return item
  })
}

async function load(full = false) {
  if (loading.value || controller.signal.aborted || props.paused) return
  window.clearTimeout(timer)
  loading.value = true
  try {
    const suffix = full ? '?view=retained' : ''
    const result = await request<RunLogs>(props.path + '/runs/' + props.runId + '/logs' + suffix, {
      signal: controller.signal,
    })
    if (controller.signal.aborted) return
    const el = pane.value
    const follow = el ? el.scrollHeight - el.scrollTop - el.clientHeight <= 12 : true
    if (!full && retained.value && log.value)
      result.items = mergeTails(result.items, log.value.items)
    log.value = result
    retryDelay.value = 0
    error.value = ''
    if (!keyword.value && follow && (el || active.value)) {
      await nextTick()
      if (!keyword.value) bottom()
    }
  } catch (e) {
    if (controller.signal.aborted) return
    if (e instanceof ApiError && [401, 403, 404].includes(e.status)) log.value = undefined
    error.value = explain(e)
    retryDelay.value = transientReadError(e) ? Math.min(30, retryDelay.value * 2 || 3) : 0
  } finally {
    loading.value = false
    const delay = error.value ? retryDelay.value : active.value ? 3 : 0
    if (delay && !controller.signal.aborted && !document.hidden && !props.paused) {
      const retryFull = full && !!error.value
      timer = window.setTimeout(() => void load(retryFull), delay * 1000)
    }
  }
}
async function expand() {
  retained.value = true
  await load(true)
  if (keyword.value) void reveal()
}
function visibilityChanged() {
  window.clearTimeout(timer)
  if (!document.hidden) void load()
}
watch(
  () => props.paused,
  (paused) => {
    if (paused) window.clearTimeout(timer)
    else if (!document.hidden && (!log.value || active.value || retryDelay.value)) void load()
  },
)
onMounted(() => {
  void load()
  document.addEventListener('visibilitychange', visibilityChanged)
})
onBeforeUnmount(() => {
  controller.abort()
  window.clearTimeout(timer)
  document.removeEventListener('visibilitychange', visibilityChanged)
})
</script>

<template>
  <div :class="{ inline: fixedStage, fullscreen }">
    <div class="toolbar">
      <strong v-if="fixedStage">{{ label('节点日志|Task log') }}</strong>
      <select
        v-else
        v-searchable
        v-model="choice"
        :aria-label="label('执行阶段|Stage')"
        :disabled="!log?.items.length"
      >
        <option value="">{{ label('全部阶段|All stages') }}</option>
        <option v-if="stage && !log?.items.some((item) => item.stage === stage)" :value="stage">
          {{ taskName(stage, props.taskOptions) }}
        </option>
        <option v-for="item in log?.items" :key="item.stage" :value="item.stage">
          {{ taskName(item.stage, props.taskOptions) }}
        </option>
      </select>
      <div class="log-search">
        <label>
          <Search />
          <input
            type="search"
            v-model="keyword"
            maxlength="256"
            :aria-label="label('搜索已加载日志|Search loaded logs')"
            :placeholder="label('搜索日志|Search logs')"
            @keydown.enter.prevent="move($event.shiftKey ? -1 : 1)"
            @keydown.esc="clear"
          />
        </label>
        <output v-if="keyword" aria-live="polite">{{
          matches.length ? current + 1 + ' / ' + matches.length : label('无匹配|No matches')
        }}</output>
        <button
          type="button"
          :disabled="!matches.length"
          :aria-label="label('上一条匹配|Previous match')"
          :title="label('上一条匹配|Previous match') + ' (Shift + Enter)'"
          @click="move(-1)"
        >
          <ChevronUp />
        </button>
        <button
          type="button"
          :disabled="!matches.length"
          :aria-label="label('下一条匹配|Next match')"
          :title="label('下一条匹配|Next match') + ' (Enter)'"
          @click="move(1)"
        >
          <ChevronDown />
        </button>
      </div>
      <div class="actions">
        <button
          :aria-pressed="wrap"
          :title="label('自动换行|Wrap lines')"
          :aria-label="label('自动换行|Wrap lines')"
          @click="wrap = !wrap"
        >
          <WrapText />
        </button>
        <button
          :disabled="!text"
          :title="label('跳到底部|Scroll to bottom')"
          :aria-label="label('跳到底部|Scroll to bottom')"
          @click="bottom"
        >
          <ArrowDownToLine />
        </button>
        <button
          type="button"
          :disabled="!text"
          :title="label('下载已加载日志|Download loaded logs')"
          :aria-label="label('下载已加载日志|Download loaded logs')"
          @click="download"
        >
          <Download />
        </button>
        <button
          :disabled="loading"
          :title="t('runs.refresh')"
          :aria-label="t('runs.refresh')"
          @click="load(retained)"
        >
          <RefreshCw />
        </button>
        <button
          v-if="!fixedStage"
          type="button"
          :title="toggleLabel"
          :aria-label="toggleLabel"
          @click="fullscreen = !fullscreen"
        >
          <Minimize2 v-if="fullscreen" /><Maximize2 v-else />
        </button>
      </div>
    </div>
    <div v-if="hasMore || frequent" class="log-note">
      <button
        type="button"
        v-if="hasMore"
        class="text"
        :disabled="loading || paused"
        @click="expand"
      >
        {{ label(loading && retained ? '正在加载…|Loading…' : '加载更多日志|Load retained logs') }}
      </button>
      <span v-if="frequent">{{
        label('匹配较多，仅高亮当前项|Many matches. Highlighting the current match only.')
      }}</span>
    </div>
    <p v-if="error" class="error" role="alert">
      {{ translateError(error) }}
      <span v-if="retryDelay"
        >{{ label('将在 |Retrying in ') }}{{ retryDelay }} {{ label('秒后重试|s') }}</span
      >
    </p>
    <pre
      v-if="text"
      ref="pane"
      :class="{ wrap }"
      tabindex="0"
      :aria-label="label('日志内容|Log output')"
    ><template v-for="part in chunks" :key="part.index ?? 'tail'">{{ part.plain }}<mark v-if="part.hit" :class="{current:part.index===current}">{{part.hit}}</mark></template></pre>
    <p v-else-if="!error" class="empty" role="status">{{ empty }}</p>
    <div v-if="log" class="meta">
      <span v-if="!fixedStage" class="badge" :class="log.status">{{
        t(`runs.${log.status}`)
      }}</span>
      <span v-if="updated">{{ label('更新于|Updated') }} {{ updated }}</span>
      <span v-if="error">{{ label('显示上次成功读取的日志|Showing the last available log') }}</span>
      <span v-else-if="active">{{ label('每 3 秒刷新|Refreshes every 3 s') }}</span>
    </div>
  </div>
</template>

<style scoped>
.fullscreen {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
}
.fullscreen pre {
  flex: 1;
  min-height: 140px;
  height: auto;
}
.log-search,
.log-search label,
.log-note {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.log-search {
  flex: 1 1 245px;
}
.log-search label {
  flex: 1;
  position: relative;
}
.log-search input {
  width: 100%;
  min-width: 0;
  padding-inline-start: 32px;
}
.log-search label svg {
  position: absolute;
  left: 10px;
  pointer-events: none;
  color: var(--muted);
}
.log-search output,
.log-note {
  color: var(--muted);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.log-search output {
  white-space: nowrap;
}
.log-note {
  flex-wrap: wrap;
  margin-bottom: 8px;
}
.log-search button {
  padding: 6px;
  flex: none;
}
mark {
  color: #0a1926;
  background: #97e7ff;
}
mark.current {
  background: #ffca68;
  outline: 1px solid #ffca68;
}
.inline .log-search {
  order: 1;
  flex-basis: 100%;
}
.toolbar,
.meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.toolbar {
  margin-bottom: 12px;
}
select {
  flex: 1 1 130px;
  max-width: 300px;
  min-width: 0;
}
.actions {
  margin-left: auto;
  gap: 6px;
}
.actions button {
  padding: 8px;
}
[aria-pressed='true'] {
  background: var(--active);
  color: var(--active-text);
}
pre {
  margin: 0;
  padding: 14px;
  height: clamp(140px, 55dvh, 560px);
  background: #0a1926;
  color: #eaf7ff;
  border-radius: 8px;
  font:
    13px/1.65 ui-monospace,
    monospace;
  overflow: auto;
  tab-size: 4;
  overscroll-behavior: contain;
}
.inline .toolbar {
  margin-bottom: 6px;
}
.inline .actions button {
  padding: 5px;
  min-height: 30px;
}
.inline .actions svg {
  width: 16px;
  height: 16px;
}
.inline pre {
  height: auto;
  max-height: clamp(148px, 32dvh, 320px);
  padding: 10px 12px;
  font-size: 12px;
}
.inline .empty {
  text-align: left;
  margin: 0;
  padding: 8px 0;
  color: var(--muted);
}
.inline .meta {
  margin-top: 6px;
}
pre.wrap {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.meta {
  margin-top: 12px;
  font-size: 12px;
  color: var(--muted);
}
.meta .badge {
  font-size: 12px;
  padding: 2px 8px;
}
</style>
