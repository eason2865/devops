<script setup lang="ts">
import { ArrowDownToLine, RefreshCw, WrapText } from '@lucide/vue'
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

const log = ref<RunLogs>()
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
      if (item.truncated) notes.push(label('仅显示末尾 16 KiB|Last 16 KiB only'))
      if (!item.complete)
        notes.push(active.value ? label('实时片段|Live snapshot') : label('未完整回传|Partial log'))
      return (
        (notes.length ? '── ' + notes.join(' · ') + ' ──\n' : '') +
        (item.content || label('此阶段无输出|No output from this stage'))
      )
    })
    .join('\n\n'),
)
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

async function load() {
  if (loading.value || controller.signal.aborted || props.paused) return
  window.clearTimeout(timer)
  loading.value = true
  try {
    const result = await request<RunLogs>(props.path + '/runs/' + props.runId + '/logs', {
      signal: controller.signal,
    })
    if (controller.signal.aborted) return
    const el = pane.value
    const follow = el ? el.scrollHeight - el.scrollTop - el.clientHeight <= 12 : true
    log.value = result
    retryDelay.value = 0
    error.value = ''
    if (follow && (el || active.value)) {
      await nextTick()
      bottom()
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
      timer = window.setTimeout(load, delay * 1000)
    }
  }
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
  <div :class="{ inline: fixedStage }">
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
          :disabled="loading"
          :title="t('runs.refresh')"
          :aria-label="t('runs.refresh')"
          @click="load"
        >
          <RefreshCw />
        </button>
      </div>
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
      >{{ text }}</pre>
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
