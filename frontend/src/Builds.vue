<script setup lang="ts">
import ListPager from './ListPager.vue'
import { withSearch } from './usePages'
import { useCursorPages } from './useCursorPages'
import CellText from './CellText.vue'
import { permits, type BuildOptions } from './api'
import { t, locale, translateError } from './i18n'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Ban,
  CircleCheck,
  CircleX,
  Clock,
  Download,
  GitBranch,
  Hammer,
  Loader,
  Logs,
  Play,
  RefreshCw,
  RotateCcw,
} from '@lucide/vue'
import { ApiError, explain, mutation, page, request, type Project, type Run } from './api'
import Modal from './Modal.vue'
import StageStatus from './StageStatus.vue'
import RunLog from './RunLog.vue'
import { label } from './navigation'
import { archiveNotice, archiveRef, pipelineName, taskName, type Pipeline } from './stages'
import { useVisibleRefresh } from './useVisibleRefresh'
import { usePipelineFilter } from './usePipelineFilter'
import PipelineFilter from './PipelineFilter.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project }>()
const canStart = computed(
  () => !props.project.builds_paused && permits(props.project, 'pipeline.run'),
)
const canRerun = computed(() => canStart.value && permits(props.project, 'pipeline.rerun'))
const canCancel = computed(() => permits(props.project, 'pipeline.cancel'))
const canDownload = computed(() => permits(props.project, 'artifact.download'))
const path = '/projects/' + props.project.id
const rows = ref<Run[]>([])
const { pipelineId, scoped, consumeStart } = usePipelineFilter()
const logRun = ref<Run>()
const logStage = ref('')
function showLog(run: Run, stage = '') {
  logStage.value = stage
  // Newer builds can displace the selected run from the current page.
  logRun.value = run
}
function stageSummary(run: Run) {
  if (run.status !== 'running' && run.status !== 'failed') return ''
  const names = ['prepare', ...(run.stages || []), 'archive']
    .filter((id) => run.stage_status?.[id] === run.status)
    .map((id) => taskName(id, run.task_options))
  const reason = run.status === 'failed' ? translateError(run.reason || '') : ''
  return [names.join(' + '), reason].filter(Boolean).join(' · ')
}
const pipelines = ref<Pipeline[]>([])
const selectedPipeline = ref('')
const selected = computed(() => pipelines.value.find((item) => item.id === selectedPipeline.value))
const history = useCursorPages()
const query = ref('')
const error = ref('')
const receipt = ref<{ id: string; canceled: boolean }>()
const loading = ref(false)
const busy = ref(false)
const open = ref(false)
const options = ref<BuildOptions>()
const template = ref('')
const source = ref('')
const selectedSource = computed(() => options.value?.sources.find((s) => s.ref === source.value))
const formError = ref('')
const validOptions = computed(
  () =>
    !!selected.value?.version &&
    !!template.value &&
    !!source.value &&
    options.value?.templates.some((o) => o.ref === template.value) &&
    options.value?.sources.some((o) => o.ref === source.value),
)
const submit = mutation()
const submitAction = mutation()
type Action = 'cancel' | 'rerun'
const action = ref<{ id: string; kind: Action }>()
const reason = ref('')
const reasonLength = computed(() => [...reason.value.trim()].length)
const validReason = computed(() => reasonLength.value > 0 && reasonLength.value <= 500)
const actionError = ref('')
const allowed = computed(() => {
  const target = action.value
  if (!target || error.value) return false
  const run = rows.value.find((row) => row.id === target.id)
  return target.kind === 'cancel'
    ? canCancel.value && run?.can_cancel
    : canRerun.value && run?.can_rerun
})
const status = {
  pending: ['runs.pending', Clock],
  running: ['runs.running', Loader],
  succeeded: ['runs.succeeded', CircleCheck],
  failed: ['runs.failed', CircleX],
  canceled: ['runs.canceled', Ban],
} as const
const controller = new AbortController()
// A POST may finish after browser navigation. Only its original view may act on it.
let scope = 0
let timer: number
let loadVersion = 0
async function load(silent = false) {
  if (controller.signal.aborted) return
  const version = ++loadVersion
  clearTimeout(timer)
  loading.value = true
  if (!silent && !rows.value.length) error.value = ''
  try {
    const result = await page<Run>(
      withSearch(scoped(path + '/runs'), query.value),
      history.cursor.value,
      controller.signal,
    )
    if (version !== loadVersion) return
    if (!history.accept(result)) {
      rows.value = []
      await load()
      return
    }
    rows.value = result.items
    error.value = ''
  } catch (err) {
    if (version !== loadVersion || controller.signal.aborted) return
    error.value = explain(err)
    if (err instanceof ApiError && [401, 403, 404].includes(err.status)) {
      rows.value = []
      history.reset()
      receipt.value = undefined
      action.value = undefined
      logRun.value = undefined
      open.value = false
    }
  } finally {
    if (version === loadVersion) loading.value = false
  }
}
useVisibleRefresh(
  () => {
    if (loading.value || busy.value || open.value || action.value || logRun.value) return 0
    const active = rows.value.some((r) => ['pending', 'running'].includes(r.status))
    if (history.pageNumber.value > 1) return active ? 15000 : 0
    return active && !error.value ? 3000 : 30000
  },
  () => void load(true),
)
function navigate(target: number) {
  receipt.value = undefined
  if (!history.jump(target)) return
  rows.value = []
  void load()
}
function confirmAction(id: string, kind: Action) {
  receipt.value = undefined
  reason.value = ''
  actionError.value = ''
  action.value = { id, kind }
}
async function applyAction() {
  const target = action.value
  if (busy.value || !target || !allowed.value || !validReason.value) return
  const active = scope
  busy.value = true
  actionError.value = ''
  try {
    const result = await submitAction<Run>(path + '/runs/' + target.id + '/' + target.kind, {
      reason: reason.value.trim(),
    })
    if (active !== scope) return
    receipt.value = { id: result.id, canceled: target.kind === 'cancel' }
    if (target.kind === 'rerun') history.reset()
    action.value = undefined
    await load()
  } catch (err) {
    if (active !== scope) return
    actionError.value = explain(err)
    if (err instanceof ApiError && [403, 404, 409].includes(err.status)) await load()
  } finally {
    busy.value = false
  }
}
async function choose(preferred = pipelineId.value || 'default') {
  if (!canStart.value || busy.value) return
  receipt.value = undefined
  open.value = true
  busy.value = true
  formError.value = ''
  options.value = undefined
  selectedPipeline.value = preferred
  try {
    const [result, list] = await Promise.all([
      request<BuildOptions>(
        path +
          '/build_options' +
          (preferred === 'default' ? '' : '?pipeline_id=' + encodeURIComponent(preferred)),
        { signal: controller.signal },
      ),
      page<Pipeline>(path + '/pipelines', '', controller.signal),
    ])
    pipelines.value = list.items.filter((item) => !item.archived && item.kind !== 'unbound')
    options.value = result
    template.value = result.templates[0]?.ref ?? ''
    source.value = result.sources[0]?.ref ?? ''
  } catch (err) {
    formError.value = explain(err)
  } finally {
    busy.value = false
  }
}
async function run() {
  const pipeline = selected.value
  if (!canStart.value || busy.value || !validOptions.value || !pipeline) return
  const active = scope
  busy.value = true
  try {
    const result = await submit<Run>(path + '/runs', {
      pipeline_id: pipeline.id,
      pipeline_version: pipeline.version,
      template_ref: template.value,
      source_ref: source.value,
      ...(selectedSource.value?.sha ? { archive_sha: selectedSource.value.sha } : {}),
    })
    if (active !== scope) return
    receipt.value = { id: result.id, canceled: false }
    history.reset()
    open.value = false
    if (pipelineId.value && pipelineId.value !== selectedPipeline.value)
      pipelineId.value = selectedPipeline.value
    else await load()
  } catch (err) {
    if (active !== scope) return
    if (
      err instanceof ApiError &&
      ['pipeline_changed', 'pipeline_unavailable'].includes(err.code ?? '')
    ) {
      options.value = undefined
      formError.value = label(
        '流水线已更新或归档，请重新加载并确认版本。|The pipeline changed or was archived. Reload and confirm the version.',
      )
    } else if (
      err instanceof ApiError &&
      ['source_changed', 'unsupported_build'].includes(err.code ?? '')
    ) {
      options.value = undefined
      formError.value = label(
        '源码版本已变更，请刷新后重新选择。|The source changed. Refresh and choose again.',
      )
    } else formError.value = explain(err)
  } finally {
    busy.value = false
  }
}
watch(query, () => {
  loadVersion++
  clearTimeout(timer)
  history.reset()
  rows.value = []
  error.value = ''
  receipt.value = undefined
  loading.value = true
  timer = window.setTimeout(() => void load(), 220)
})
watch(pipelineId, () => {
  scope++
  rows.value = []
  history.reset()
  action.value = undefined
  logRun.value = undefined
  open.value = false
  void load()
})
onMounted(() => {
  void load()
  if (consumeStart()) void choose()
})
onBeforeUnmount(() => {
  scope++
  controller.abort()
  clearTimeout(timer)
})
</script>
<template>
  <div class="bar">
    <div>
      <h2>{{ t('runs.title') }}</h2>
      <p>{{ t('runs.hint') }}</p>
    </div>
    <div class="actions">
      <button :disabled="loading" :aria-label="t('runs.refresh')" @click="load()">
        <RefreshCw />
      </button>
      <button class="primary" v-if="canStart" :disabled="loading || busy" @click="choose()">
        <Play />{{ t('runs.start') }}
      </button>
    </div>
  </div>
  <PipelineFilter
    :project
    :snapshots="rows"
    v-model:search="query"
    v-model="pipelineId"
    :disabled="busy"
    @update:model-value="receipt = undefined"
  />
  <p v-if="project.builds_paused" role="status">
    {{
      label(
        '已暂停新构建和重跑。排队中和运行中的构建不受影响。|New builds and reruns are paused. Queued and running builds are unaffected.',
      )
    }}
  </p>
  <p v-if="receipt?.id" class="success" role="status">
    {{ t(receipt.canceled ? 'runs.cancelledNotice' : 'runs.accepted', { id: receipt.id }) }}
    <button
      v-if="!receipt.canceled && query.trim() && !rows.some((r) => r.id === receipt?.id)"
      class="text"
      @click="query = ''"
    >
      {{ label('清除搜索以查看新构建|Clear search to see the new build') }}
    </button>
  </p>
  <p v-if="error" class="error" role="alert">
    {{ translateError(error) }} <span v-if="rows.length">{{ t('runs.stale') }}</span>
    <button :disabled="loading" @click="load()">{{ t('shell.retry') }}</button>
  </p>
  <section class="card" v-if="rows.length">
    <article v-for="r in rows" :key="r.id" class="run-row">
      <details>
        <summary>
          <span class="badge" :class="r.status"
            ><component :is="status[r.status][1]" />{{ t(status[r.status][0]) }}</span
          >
          <strong><CellText :text="'#' + r.id" /></strong>
          <span class="run-context">
            <span class="build-source">
              <span class="pipeline-origin"
                ><CellText :text="pipelineName(r.pipeline_id, r.pipeline_name)"
              /></span>
              <GitBranch class="branch" /><CellText :text="r.source_ref" />
              <small v-if="r.rerun_of"
                ><CellText :text="t('runs.parent', { id: r.rerun_of })"
              /></small>
              <time :datetime="r.created_at">{{
                new Date(r.created_at).toLocaleString(locale, { hourCycle: 'h23' })
              }}</time>
            </span>
            <CellText
              v-if="stageSummary(r)"
              class="run-progress"
              :class="{ danger: r.status === 'failed' }"
              :text="stageSummary(r)"
            />
          </span>
        </summary>
        <StageStatus
          v-if="r.stages?.length"
          :run="r"
          :show-logs="permits(project, 'pipeline.view')"
          @logs="showLog(r, $event)"
        />
        <dl>
          <dt>{{ t('runs.template') }}</dt>
          <dd>
            {{ r.template_ref }}
            <small v-if="r.template_ref === archiveRef">{{ label(archiveNotice) }}</small>
          </dd>
          <template v-if="r.variables_version">
            <dt>{{ label('项目变量版本|Project variables version') }}</dt>
            <dd>{{ r.variables_version }}</dd>
          </template>
          <template v-for="extra in r.extra_sources" :key="extra.alias">
            <dt>{{ label('附加仓库|Extra repository') }}</dt>
            <dd>
              <code>.sources/{{ extra.alias }}/ · {{ extra.commit }}</code>
            </dd>
          </template>
          <dt>{{ t('runs.sourceDigest') }}</dt>
          <dd>
            <code>{{ r.sha || t('runs.notReady') }}</code>
          </dd>
          <dt>{{ t('runs.artifactDigest') }}</dt>
          <dd>
            <code>{{ r.artifact_digest || t('runs.notReady') }}</code>
          </dd>
          <template v-if="r.reason"
            ><dt>{{ t('runs.reason') }}</dt>
            <dd>{{ r.status === 'failed' ? translateError(r.reason) : r.reason }}</dd></template
          >
          <template v-if="!error && r.status === 'succeeded' && r.artifact_digest && canDownload">
            <dt>{{ t('runs.artifact') }}</dt>
            <dd>
              <a :href="'/api' + path + '/artifacts/' + r.id + '/download'" download
                ><Download />{{ t('runs.download') }}</a
              >
            </dd>
          </template>
          <template v-if="!error && ((canRerun && r.can_rerun) || (canCancel && r.can_cancel))">
            <dt>{{ t('workspace.actions') }}</dt>
            <dd>
              <button
                v-if="canRerun && r.can_rerun"
                :disabled="busy"
                @click="confirmAction(r.id, 'rerun')"
              >
                <RotateCcw />{{ t('runs.rerun') }}
              </button>
              <button
                v-if="canCancel && r.can_cancel"
                class="danger"
                :disabled="busy"
                @click="confirmAction(r.id, 'cancel')"
              >
                <Ban />{{ t('runs.cancel') }}
              </button>
            </dd>
          </template>
        </dl>
      </details>
      <button
        v-if="permits(project, 'pipeline.view')"
        class="text log-button"
        :aria-label="label('查看运行日志|View run logs') + ' #' + r.id"
        aria-haspopup="dialog"
        @click="showLog(r)"
      >
        <Logs />{{ label('日志|Logs') }}
      </button>
    </article>
  </section>
  <section v-else-if="!error" class="card empty" role="status">
    <Hammer />
    <h2>
      {{
        loading
          ? t('runs.loading')
          : query.trim()
            ? label('没有匹配的构建|No matching builds')
            : t('runs.empty')
      }}
    </h2>
    <p v-if="!loading && !query.trim() && !project.builds_paused">
      {{ canStart ? t('runs.choose') : t('runs.ask') }}
    </p>
  </section>
  <ListPager
    cursor
    :model-value="history.pageNumber.value"
    :pages="history.knownPages.value"
    @update:model-value="navigate"
    :disabled="loading || busy"
  />
  <RunLog
    v-if="logRun && permits(project, 'pipeline.view')"
    :key="logRun.id"
    :path="path"
    :run-id="logRun.id"
    :initial-stage="logStage"
    :task-options="logRun.task_options"
    @close="logRun = undefined"
  />
  <Modal
    v-if="action"
    :title="t(action.kind === 'cancel' ? 'runs.cancelTitle' : 'runs.rerunTitle', { id: action.id })"
    :busy
    :error="actionError"
    @close="action = undefined"
  >
    <form @submit.prevent="applyAction">
      <fieldset :disabled="busy || !allowed">
        <p v-if="!allowed" role="status">
          {{ t('runs.unavailable') }}
        </p>
        <p v-else-if="action.kind === 'cancel'">{{ t('runs.cancelHint') }}</p>
        <p v-else>{{ t('runs.rerunHint') }}</p>
        <label
          >{{ t('runs.actionReason')
          }}<input
            type="text"
            name="reason"
            v-model="reason"
            required
            autofocus
            aria-describedby="reason-limit"
            :aria-invalid="reasonLength > 500"
        /></label>
        <small id="reason-limit" :class="{ danger: reasonLength > 500 }">{{
          t('runs.reasonLimit', { count: reasonLength })
        }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="action = undefined">
          {{ t('workspace.back') }}
        </button>
        <button
          :class="action.kind === 'cancel' ? 'destructive' : 'primary'"
          :disabled="busy || !allowed || !validReason"
        >
          {{ action.kind === 'cancel' ? t('runs.confirmCancel') : t('runs.confirmRerun') }}
        </button>
      </div>
    </form>
  </Modal>
  <Modal
    v-if="open && canStart"
    :title="t('runs.buildTitle')"
    :busy
    :error="formError"
    @close="open = false"
  >
    <form @submit.prevent="run">
      <p v-if="options && (!template || !source)" class="error" role="alert">
        {{ t('runs.noOptions') }}
      </p>
      <fieldset
        v-if="options && (pipelines.length > 1 || (pipelines.length && template && source))"
        :disabled="busy"
      >
        <label
          >{{ label('CI 流水线|CI pipeline')
          }}<select
            v-searchable
            name="pipeline_id"
            v-model="selectedPipeline"
            @change="choose(selectedPipeline)"
            required
          >
            <option v-if="!selected" :value="selectedPipeline" disabled>
              {{ label('当前流水线不可用，请重新选择|Unavailable. Select a pipeline') }}
            </option>
            <option v-for="p in pipelines" :key="p.id" :value="p.id">
              {{ pipelineName(p.id, p.name) }} · v{{ p.version }}
            </option>
          </select></label
        >
        <div v-if="options && selectedSource" class="source-review">
          <div class="bar">
            <strong
              >{{ label('源码快照|Source snapshot') }} ·
              {{ 1 + (selectedSource.extra_sources?.length || 0) }}</strong
            ><small
              >{{ options.templates[0]?.name
              }}<template v-if="options.independent">
                · {{ label('独立绑定|Independent sources') }}</template
              ></small
            >
          </div>
          <div>
            <span>{{ label('主仓库|Primary') }}</span><code>{{ selectedSource.ref }}</code>
          </div>
          <div v-for="extra in selectedSource.extra_sources" :key="extra.alias">
            <span>.sources/{{ extra.alias }}/</span><code>{{ extra.commit }}</code>
          </div>
          <small
            >{{ t('runs.sourceDigest') }} <code>{{ selectedSource.sha }}</code></small
          >
        </div>
        <small v-if="template === archiveRef">{{ label(archiveNotice) }}</small>
      </fieldset>
      <p v-else-if="busy" role="status">{{ t('runs.loadingOptions') }}</p>
      <div class="actions">
        <button type="button" :disabled="busy" @click="open = false">
          {{ t('workspace.cancel') }}
        </button>
        <button
          type="button"
          v-if="!busy && !validOptions"
          class="primary"
          @click="choose(selectedPipeline)"
        >
          {{ t('shell.retry') }}
        </button>
        <button v-else class="primary" :disabled="busy || !validOptions">
          {{ t('runs.confirmStart') }}
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.source-review {
  display: grid;
  gap: 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.source-review > div:not(.bar) {
  display: grid;
  grid-template-columns: minmax(70px, 25%) 1fr;
  gap: 8px;
  align-items: center;
  padding: 8px 0;
  border-bottom: 1px solid var(--line);
}
.source-review code {
  font-size: 12px;
  overflow-wrap: anywhere;
}

.bar > .actions {
  margin-left: auto;
}
.run-row {
  position: relative;
  container: run-row / inline-size;
}
.run-row + .run-row {
  border-top: 1px solid var(--line);
}
.log-button {
  position: absolute;
  top: 6px;
  right: 10px;
  font-size: 13px;
  gap: 5px;
}
summary {
  padding-right: 96px;
  grid-template-columns: 108px 50px minmax(0, 1fr) auto;
}
summary strong,
.run-context {
  min-width: 0;
}
.run-progress {
  display: block;
  margin-top: 4px;
  font-size: 12px;
}
.run-progress:not(.danger) {
  color: var(--link);
}
.build-source {
  display: flex;
  min-width: 0;
  align-items: center;
}
.pipeline-origin {
  min-width: 0;
  flex: 0 0 27%;
  margin-right: 8px;
  color: var(--muted);
}
.build-source small {
  flex: 0 0 auto;
  max-width: 40%;
  margin-left: 6px;
}
.build-source time {
  margin-left: auto;
  padding-left: 10px;
  white-space: nowrap;
}
@container run-row (max-width: 640px) {
  summary {
    padding-right: 16px;
    grid-template-columns: auto minmax(0, 1fr) 80px;
    row-gap: 6px;
  }
  summary::after {
    grid-area: 1/3;
    justify-self: start;
  }
  .log-button {
    top: 5px;
  }
  .run-context {
    grid-column: 1/-1;
  }
  .build-source {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    row-gap: 4px;
  }
  .pipeline-origin {
    grid-column: 1/-1;
    margin-right: 0;
  }
  .build-source time,
  .build-source small {
    font-size: 11px;
  }
  .build-source small {
    max-width: 90px;
  }
  .build-source time {
    grid-column: 1/-1;
    padding: 0;
  }
}
</style>
