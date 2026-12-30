<script setup lang="ts">
import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import {
  ArrowRight,
  ExternalLink,
  RefreshCw,
  Rocket,
  Activity,
  Workflow,
  GitCommitHorizontal,
  CircleCheck,
  Timer,
  CircleAlert,
  Layers,
  Logs,
} from '@lucide/vue'
import { explain, page, permits, request, type Project, type Run, type User } from './api'
import { t, locale, translateError } from './i18n'
import { label } from './navigation'
import CellText from './CellText.vue'
import StageStatus from './StageStatus.vue'
import RunLogDialog from './RunLogDialog.vue'
import { pipelineName } from './stages'

interface Summary {
  total: number
  succeeded: number
  failed: number
  canceled: number
  running: number
  pending: number
  oldest_pending_at: string
  as_of: string
  average_duration_ms: number | null
  grafana_url?: string
}

defineOptions({ inheritAttrs: false })
const props = defineProps<{
  me: User
  projects: Project[]
  project?: Project
}>()
const selected = computed(() => props.project ?? props.projects[0])
const base = computed(() => (selected.value ? '/projects/' + selected.value.id : ''))
const canReadSummary = computed(() => !!selected.value && permits(selected.value, 'monitor.view'))
const canReadRuns = computed(() => !!selected.value && permits(selected.value, 'pipeline.view'))
const stats = ref<Summary>()
const rows = ref<Run[]>([])
const logRun = ref<Run>()
const symbols = [Layers, CircleCheck, Timer, CircleAlert]
function runLink(run: Run) {
  return {
    path: base.value + '/runs',
    query: { pipeline_id: run.pipeline_id || 'default', q: '#' + run.id },
  }
}
function revision(run: Run) {
  return run.source_ref?.replace(/^git@([0-9a-f]{10})[0-9a-f]+$/, '$1') || '—'
}
const statsError = ref('')
const runsError = ref('')
const loading = ref(false)
let controller: AbortController | undefined
let timer: number | undefined

function cancel() {
  controller?.abort()
  window.clearTimeout(timer)
  loading.value = false
}
async function load() {
  cancel()
  if (!base.value || (!canReadSummary.value && !canReadRuns.value) || document.hidden) return
  controller = new AbortController()
  const { signal } = controller
  loading.value = true
  const [summary, runs] = await Promise.allSettled([
    canReadSummary.value ? request<Summary>(base.value + '/monitor', { signal }) : undefined,
    canReadRuns.value ? page<Run>(base.value + '/runs?limit=5', '', signal) : undefined,
  ])
  if (signal.aborted) return
  stats.value = summary.status === 'fulfilled' ? summary.value : undefined
  statsError.value = summary.status === 'rejected' ? explain(summary.reason) : ''
  rows.value = runs.status === 'fulfilled' ? (runs.value?.items ?? []) : []
  runsError.value = runs.status === 'rejected' ? explain(runs.reason) : ''
  loading.value = false
  const busy =
    stats.value?.pending ||
    stats.value?.running ||
    rows.value.some((r) => ['pending', 'running'].includes(r.status))
  timer = window.setTimeout(load, busy ? 5000 : 30000)
}
watch(
  [
    () => props.me.id,
    base,
    () => selected.value?.permissions?.join(),
    () => selected.value?.roles.join(),
  ],
  () => {
    stats.value = undefined
    rows.value = []
    logRun.value = undefined
    statsError.value = runsError.value = ''
    void load()
  },
  { immediate: true, flush: 'sync' },
)
onMounted(() => document.addEventListener('visibilitychange', load))
onBeforeUnmount(() => {
  cancel()
  document.removeEventListener('visibilitychange', load)
})
function date(value: string) {
  return new Date(value).toLocaleString(locale.value, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}
function duration(ms: number | null) {
  if (ms == null) return '—'
  if (ms < 1000) return '<1s'
  const seconds = Math.round(ms / 1000)
  return seconds < 60 ? seconds + 's' : Math.floor(seconds / 60) + 'm ' + (seconds % 60) + 's'
}
const metrics = computed(() => {
  const s = stats.value
  if (!s) return []
  const decided = s.succeeded + s.failed
  return [
    [label('构建总数|Builds'), s.total],
    [
      label('成功率|Success rate'),
      decided
        ? new Intl.NumberFormat(locale.value, {
            style: 'percent',
            maximumFractionDigits: 1,
          }).format(s.succeeded / decided)
        : '—',
    ],
    [label('平均用时（含排队）|Avg. incl. queue'), duration(s.average_duration_ms)],
    [label('失败次数|Failed builds'), s.failed],
  ]
})
</script>
<template>
  <div class="dashboard">
    <div class="bar">
      <div>
        <h2>{{ label('概览|Overview') }}</h2>
        <p v-if="canReadSummary">
          {{ label('近 24 小时创建的构建|Builds created in the last 24 hours') }}
          <template v-if="stats"> · {{ label('更新于|Updated') }} {{ date(stats.as_of) }}</template>
        </p>
      </div>
      <div class="actions">
        <a
          v-if="stats?.grafana_url"
          :href="stats.grafana_url"
          target="_blank"
          rel="noopener noreferrer"
          >Grafana <ExternalLink
        /></a>
        <RouterLink v-if="canReadSummary" :to="base + '/services'"
          ><Activity />{{ label('服务状态|Service health') }}</RouterLink
        >
        <RouterLink
          v-if="selected && permits(selected, 'deployments.view')"
          :to="base + '/deployments'"
          ><Rocket />{{ label('部署记录|Deployments') }}</RouterLink
        >
        <RouterLink v-if="canReadRuns" :to="base + '/pipelines'"
          ><Workflow />{{ label('CI 流水线|CI pipelines') }}</RouterLink
        >
        <button
          v-if="canReadSummary || canReadRuns"
          :disabled="loading"
          :aria-label="label('刷新|Refresh')"
          @click="load"
        >
          <RefreshCw />
        </button>
      </div>
    </div>
    <section v-if="!selected" class="card empty">
      {{ t('projects.join') }}
    </section>
    <section v-else-if="!canReadSummary && !canReadRuns" class="card empty">
      <h2>{{ selected.name }}</h2>
      <p>
        {{
          label(
            '当前角色没有查看交付统计或构建记录的权限。|Your role does not include delivery statistics or builds.',
          )
        }}
      </p>
      <RouterLink to="/projects">{{ label('返回项目列表|Back to projects') }}</RouterLink>
    </section>
    <p v-if="loading && !stats && !rows.length" role="status">
      {{ t('shell.loading') }}
    </p>
    <p v-if="statsError" role="alert" class="error">
      {{ translateError(statsError) }}
    </p>
    <section v-if="stats" class="card">
      <div class="stats">
        <div class="stat" v-for="([name, value], i) in metrics" :key="name">
          <span><component :is="symbols[i]" />{{ name }}</span
          ><strong :class="{ danger: i === 3 && stats.failed }">{{ value }}</strong>
        </div>
      </div>
      <div v-if="stats.total" class="distribution" aria-hidden="true">
        <span
          v-for="(n, i) in [
            stats.succeeded,
            stats.failed,
            stats.canceled,
            stats.total - stats.succeeded - stats.failed - stats.canceled,
          ]"
          :key="i"
          :style="{ flex: n }"
        ></span>
      </div>
      <div class="outcomes">
        <span>{{ t('runs.succeeded') }} {{ stats.succeeded }}</span>
        <span>{{ t('runs.failed') }} {{ stats.failed }}</span>
        <span>{{ t('runs.canceled') }} {{ stats.canceled }}</span>
        <span
          >{{ label('未结束|Unfinished') }}
          {{ stats.total - stats.succeeded - stats.failed - stats.canceled }}</span
        >
        <small>{{
          label(
            '成功率和平均用时只统计成功与失败的构建。|Rate and duration use successful and failed builds only.',
          )
        }}</small>
      </div>
      <div class="queue">
        <b>{{ label('当前队列|Current queue') }}</b>
        <span
          >{{ t('runs.running') }} <strong>{{ stats.running }}</strong></span
        >
        <span
          >{{ t('runs.pending') }} <strong>{{ stats.pending }}</strong></span
        >
        <small
          >{{ label('不限创建时间|All ages')
          }}<template v-if="stats.oldest_pending_at">
            · {{ label('最早排队|Oldest pending') }} {{ date(stats.oldest_pending_at) }}</template
          ></small
        >
      </div>
    </section>
    <section v-if="canReadRuns" class="card records-list">
      <div class="recent-head">
        <h2>{{ label('最近构建|Recent builds') }}</h2>
        <RouterLink :to="base + '/runs'">{{ label('查看全部|View all') }}<ArrowRight /></RouterLink>
      </div>
      <p v-if="runsError" class="error" role="alert">
        {{ translateError(runsError) }}
      </p>
      <p v-else-if="!loading && !rows.length" class="empty">
        {{ label('暂无构建记录|No builds yet') }}
      </p>
      <div v-if="rows.length" class="record labels">
        <span>{{ label('构建 / 流水线|Build / Pipeline') }}</span>
        <span>{{ label('状态|Status') }}</span>
        <span>{{ label('阶段进度|Stage progress') }}</span>
        <span>{{ label('源码提交|Revision') }}</span>
        <span>{{ label('触发时间|Triggered') }}</span>
        <span>{{ label('日志|Logs') }}</span>
      </div>
      <div v-for="run in rows" :key="run.id" class="record build">
        <RouterLink :to="runLink(run)" class="run-link">
          <b>#{{ run.id }}</b
          ><CellText :text="pipelineName(run.pipeline_id, run.pipeline_name)" />
        </RouterLink>
        <span class="badge" :class="run.status">{{ t(`runs.${run.status}`) }}</span>
        <StageStatus :run compact />
        <code
          ><GitCommitHorizontal /><CellText :text="revision(run)" :detail="run.source_ref"
        /></code>
        <time :datetime="run.created_at">{{ run.created_at ? date(run.created_at) : '—' }}</time>
        <button
          class="icon"
          :title="label('查看日志|View logs') + ' #' + run.id"
          :aria-label="label('查看日志|View logs') + ' #' + run.id"
          @click="logRun = run"
        >
          <Logs />
        </button>
      </div>
    </section>
    <RunLogDialog
      v-if="logRun && canReadRuns"
      :key="logRun.id"
      :path="base"
      :run-id="logRun.id"
      initial-stage=""
      :task-options="logRun.task_options"
      @close="logRun = undefined"
    />
  </div>
</template>
<style scoped>
.dashboard {
  display: grid;
  gap: 16px;
  grid-template-columns: minmax(0, 1fr);
  container-type: inline-size;
  --columns: minmax(124px, 1.4fr) 90px minmax(155px, 1.7fr) minmax(106px, 1fr) minmax(116px, 1fr)
    38px;
}
.bar {
  margin: 0;
}
.actions {
  flex-wrap: wrap;
  gap: 14px;
}
a,
.recent-head,
.queue,
.outcomes {
  display: flex;
  align-items: center;
  gap: 6px;
}
.recent-head,
.queue,
.outcomes {
  padding: 14px 20px;
  gap: 8px 20px;
  flex-wrap: wrap;
}
.recent-head {
  justify-content: space-between;
  border-bottom: 1px solid var(--line);
}
.recent-head h2 {
  font-size: 16px;
}
.queue {
  border-top: 1px solid var(--line);
}
.stat span,
.record code {
  display: flex;
  align-items: center;
  gap: 6px;
}
.stat span svg,
.record code svg {
  width: 16px;
  height: 16px;
  color: var(--link);
}
.distribution {
  height: 5px;
  display: flex;
  overflow: hidden;
  margin: 0 20px;
  border-radius: 3px;
}
.distribution span,
.outcomes span:before {
  background: light-dark(#4286e7, #89beff);
}
.distribution span:nth-child(2),
.outcomes span:nth-child(2):before {
  background: light-dark(#d94058, #ff8392);
}
.distribution span:nth-child(3),
.outcomes span:nth-child(3):before {
  background: light-dark(#8597aa, #7096b3);
}
.distribution span:nth-child(4),
.outcomes span:nth-child(4):before {
  background: light-dark(#eead32, #f8c574);
}
.outcomes span:before {
  content: '';
  display: inline-block;
  width: 7px;
  height: 7px;
  margin-right: 6px;
  border-radius: 50%;
  vertical-align: 2px;
}
.record.build {
  font-size: 13px;
}
.record.build b {
  flex: none;
}
.record.build button {
  color: var(--link);
}
.run-link:hover {
  text-decoration: underline;
}
.outcomes {
  font-size: 13px;
  color: var(--muted);
}
.queue {
  background: var(--subtle);
}
.queue strong {
  color: var(--link);
  margin-left: 6px;
}
small {
  margin-left: auto;
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  padding: 18px 0;
}
.stat {
  display: grid;
  gap: 4px;
  padding: 0 20px;
  color: var(--muted);
  font-size: 13px;
}
.stat + .stat {
  border-left: 1px solid var(--line);
}
.stat strong {
  color: var(--ink);
  font-size: 25px;
  font-variant-numeric: tabular-nums;
}
@container (max-width: 810px) {
  .record.labels {
    display: none;
  }
  .record.build {
    grid-template-columns: minmax(0, 1fr) auto 36px;
    gap: 7px 10px;
    padding: 10px 14px;
  }
  .record.build .compact {
    grid-area: 2/1/3/4;
  }
  .record.build button {
    grid-area: 1/3;
  }
  .record.build time {
    grid-area: 3/2/4/4;
    justify-self: end;
  }
  .record.build code {
    grid-area: 3/1;
  }
}
@container (max-width:680px) {
  .distribution {
    margin-inline: 12px;
  }
  .actions {
    justify-content: flex-start;
    gap: 6px 12px;
    font-size: 13px;
  }
  .stats {
    grid-template-columns: 1fr 1fr;
    row-gap: 12px;
  }
  .stat {
    padding-inline: 12px;
  }
  .stat:nth-child(3) {
    border-left: none;
  }
  .stat strong {
    font-size: 21px;
  }
  .queue,
  .outcomes,
  .recent-head {
    padding: 12px;
    gap: 6px 12px;
  }
  small {
    flex: 0 0 100%;
  }
  .record .badge {
    justify-self: end;
  }
  .record time {
    white-space: nowrap;
  }
}
</style>
