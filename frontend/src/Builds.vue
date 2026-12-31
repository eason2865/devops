<script setup lang="ts">
import ListPager from './ListPager.vue'
import { inject } from 'vue'
import { routeLocationKey } from 'vue-router'
import { withSearch } from './usePages'
import { useSearchQuery } from './useSearchQuery'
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
import RunLogDialog from './RunLogDialog.vue'
import RunSources from './RunSources.vue'
import { issue, sourceDescription, type RuntimeSources } from './repositorySources'
import { label } from './navigation'
import { archiveNotice, archiveRef, pipelineName, runAccessNote, type Pipeline } from './stages'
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
const expanded = ref(new Set<string>())
function toggleDetails(id: string) {
  if (!expanded.value.delete(id)) expanded.value.add(id)
}
const route = inject(routeLocationKey, null)
let inspected = ''
watch(rows, (items) => {
  const id = route?.query.inspect
  if (
    typeof id === 'string' &&
    id !== inspected &&
    route?.query.q === '#' + id &&
    items.some((row) => row.id === id)
  ) {
    expanded.value.add(id)
    inspected = id
  }
  for (const id of expanded.value) {
    if (!items.some((row) => row.id === id)) expanded.value.delete(id)
  }
})
const { pipelineId, scoped, consumeStart } = usePipelineFilter()
const logRun = ref<Run>()
const logStage = ref('')
function showLog(run: Run, stage = '') {
  logStage.value = stage
  // Newer builds can displace the selected run from the current page.
  logRun.value = run
}
function focusStage(run: Run) {
  if (!['running', 'failed'].includes(run.status)) return ''
  const stages = ['prepare', ...(run.stages || []), 'archive']
  return (
    stages.find((id) => run.stage_status?.[id] === 'failed') ||
    stages.find((id) => run.stage_status?.[id] === 'running') ||
    ''
  )
}
function shortRef(value: string) {
  return value?.replace(/^git@([a-f0-9]{10})[a-f0-9]{30}$/, '$1')
}
const pipelines = ref<Pipeline[]>([])
const selectedPipeline = ref('')
const selected = computed(() => pipelines.value.find((item) => item.id === selectedPipeline.value))
const history = useCursorPages('records')
const query = useSearchQuery(200)
const error = ref('')
const receipt = ref<{ id: string; canceled: boolean }>()
const loading = ref(false)
const busy = ref(false)
const open = ref(false)
const options = ref<BuildOptions>()
const runDenied = computed(
  () => selected.value?.can_run === false || options.value?.can_run === false,
)
const template = ref('')
const source = ref('')
const selectedSource = computed(() => options.value?.sources.find((s) => s.ref === source.value))
const formError = ref('')
const temporary = ref(false)
const runtime = ref<RuntimeSources>()
const manageSources = computed(
  () => permits(props.project, 'project.manage') && permits(props.project, 'pipeline.view'),
)
const sourcesReady = computed(() => !temporary.value || (manageSources.value && !!runtime.value))
watch(manageSources, (canManage) => {
  if (!canManage && temporary.value) open.value = false
})
const validOptions = computed(
  () =>
    !runDenied.value &&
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
    : canRerun.value && !run?.runtime_sources && run?.can_rerun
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
function buildOptions(id: string) {
  return request<BuildOptions>(
    path + '/build_options' + (id === 'default' ? '' : '?pipeline_id=' + encodeURIComponent(id)),
    { signal: controller.signal },
  )
}
async function choose(preferred = pipelineId.value, refreshList = true) {
  if (!canStart.value || busy.value) return
  receipt.value = undefined
  open.value = true
  temporary.value = false
  runtime.value = undefined
  busy.value = true
  formError.value = ''
  options.value = undefined
  template.value = source.value = ''
  selectedPipeline.value = preferred || 'default'
  try {
    if (refreshList) {
      pipelines.value = []
      const list = await page<Pipeline>(path + '/pipelines', '', controller.signal)
      pipelines.value = list.items.filter((item) => !item.archived && item.kind !== 'unbound')
    }
    // An unbound project can still have independently pinned pipelines. Never
    // substitute another CI for an explicit selection or a historical link.
    if (
      !preferred &&
      (!selected.value || selected.value.can_run === false) &&
      pipelines.value.length
    ) {
      const first =
        pipelines.value.find((item) => item.can_run !== false && !item.source_required) ??
        pipelines.value.find((item) => item.can_run !== false) ??
        pipelines.value[0]
      selectedPipeline.value = first.id
    }
    if (!selected.value || runDenied.value) return
    const result = await buildOptions(selectedPipeline.value)
    options.value = result
    if (result.can_run === false) return
    template.value = result.templates[0]?.ref ?? ''
    source.value = result.sources[0]?.ref ?? ''
  } catch (err) {
    // The selected CI may have been archived after the directory was read.
    if (err instanceof ApiError && err.code === 'pipeline_unavailable')
      pipelines.value = pipelines.value.filter((item) => item.id !== selectedPipeline.value)
    else formError.value = explain(err)
  } finally {
    busy.value = false
  }
}
function sourceChanged() {
  options.value = undefined
  formError.value = issue('source_changed')
}
async function run() {
  const pipeline = selected.value
  if (!canStart.value || busy.value || !validOptions.value || !sourcesReady.value || !pipeline)
    return
  const active = scope
  busy.value = true
  formError.value = ''
  try {
    const result = await submit<Run>(path + '/runs', {
      pipeline_id: pipeline.id,
      pipeline_version: pipeline.version,
      ...(temporary.value ? { runtime_sources: runtime.value } : {}),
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
    if (err instanceof ApiError && err.code === 'ci_run_forbidden') {
      pipeline.can_run = false
      options.value = undefined
      formError.value = explain(err)
    } else if (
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
      sourceChanged()
    } else if (err instanceof ApiError && err.code === 'ref_changed') {
      formError.value = label(
        '分支或标签已变更，请重新探测并选择版本。|The branch or tag changed. Refresh refs and select a revision.',
      )
    } else if (err instanceof ApiError && err.code === 'invalid_input' && temporary.value) {
      formError.value = issue('invalid_input')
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
  <p v-else-if="!canStart" role="status">{{ runAccessNote({}, canStart) }}</p>
  <p v-if="receipt?.id" class="success" role="status">
    {{
      t(receipt.canceled ? 'runs.cancelledNotice' : 'runs.accepted', {
        id: receipt.id,
      })
    }}
    <button
      v-if="!receipt.canceled && query.trim() && !rows.some((r) => r.id === receipt?.id)"
      class="text"
      @click="query = ''"
    >
      {{ label('清除搜索以查看新构建|Clear search to see the new build') }}
    </button>
  </p>
  <p v-if="error" class="error" role="alert">
    {{ translateError(error) }}
    <span v-if="rows.length">{{ t('runs.stale') }}</span>
    <button :disabled="loading" @click="load()">{{ t('shell.retry') }}</button>
  </p>
  <section class="card history" v-if="rows.length" :aria-label="t('runs.title')">
    <div class="column-head" aria-hidden="true">
      <span>{{ label('状态|Status') }}</span>
      <span>{{ label('构建 / 流水线|Build / pipeline') }}</span>
      <span>{{ label('执行进度|Progress') }}</span>
      <span>{{ label('提交时间|Submitted') }}</span>
      <span>{{ t('workspace.actions') }}</span>
    </div>
    <article v-for="r in rows" :key="r.id" class="run-row">
      <details :open="expanded.has(r.id)">
        <summary @click.prevent="toggleDetails(r.id)">
          <span class="badge" :class="r.status"
            ><component :is="status[r.status][1]" />{{ t(status[r.status][0]) }}</span
          >
          <span class="run-context">
            <span class="build-name">
              <strong>#{{ r.id }}</strong>
              <CellText :text="pipelineName(r.pipeline_id, r.pipeline_name)" />
            </span>
            <span class="build-source">
              <GitBranch class="branch" /><code :title="r.source_ref">{{
                shortRef(r.source_ref)
              }}</code>
              <small
                v-if="r.extra_sources?.length"
                :title="r.extra_sources.map((e) => e.alias).join(', ')"
                >+{{ r.extra_sources.length }}</small
              >
              <small v-if="r.runtime_sources">{{ label('临时|One-off') }}</small>
              <CellText v-if="r.rerun_of" :text="t('runs.parent', { id: r.rerun_of })" />
            </span>
          </span>
          <small v-if="r.snapshot_unavailable" class="compact">
            {{ label('编排快照不可用|Snapshot unavailable') }}
          </small>
          <small v-else-if="r.runtime_sources && !r.sha && r.status === 'pending'" class="compact">
            {{ label('正在拉取源码|Fetching sources') }}
          </small>
          <StageStatus v-else :run="r" compact />
          <time :datetime="r.created_at">
            <span>{{ new Date(r.created_at).toLocaleDateString(locale) }}</span>
            <span>{{
              new Date(r.created_at).toLocaleTimeString(locale, {
                hourCycle: 'h23',
              })
            }}</span>
          </time>
        </summary>
        <div v-if="r.status === 'failed' && r.reason" class="failure">
          <CircleX /><span>{{ translateError(r.reason) }}</span>
        </div>
        <StageStatus
          v-if="
            expanded.has(r.id) &&
            !r.snapshot_unavailable &&
            (r.stages?.length ||
              r.groups?.length ||
              r.stage_status?.prepare ||
              r.stage_status?.archive)
          "
          :run="r"
          :initial-stage="
            route?.query.inspect === r.id && typeof route.query.stage === 'string'
              ? route.query.stage
              : undefined
          "
          :path="path"
          :pause-logs="!!logRun"
          :show-logs="permits(project, 'pipeline.view')"
          @logs="showLog(r, $event)"
        />
        <dl>
          <template v-if="r.snapshot_unavailable">
            <dt>{{ label('编排快照|Pipeline snapshot') }}</dt>
            <dd>
              {{
                label(
                  '无法读取阶段配置和进度。可查看运行日志，本次构建无法重跑。|Stage configuration and progress are unavailable. You can view logs, but this build cannot be rerun.',
                )
              }}
            </dd>
          </template>
          <dt>{{ t('runs.source') }}</dt>
          <dd>
            <template v-if="r.runtime_sources">
              {{ sourceDescription(r.runtime_sources) }}<br />
            </template>
            <code>{{ r.source_ref }}</code>
            <small v-if="r.runtime_sources">{{
              label(
                '仅限 CI，不能发布。如需再次运行，请在「运行构建」中重新选择版本。|CI only. One-off builds cannot be released. Start a new build to select revisions again.',
              )
            }}</small>
          </dd>
          <dt>{{ t('runs.template') }}</dt>
          <dd>
            {{ r.template_ref }}
            <small v-if="!r.runtime_sources && r.template_ref === archiveRef">{{
              label(archiveNotice)
            }}</small>
          </dd>
          <template v-if="r.variables_version">
            <dt>{{ label('项目变量版本|Project variables version') }}</dt>
            <dd>{{ r.variables_version }}</dd>
          </template>
          <template v-for="extra in r.extra_sources" :key="extra.alias">
            <dt>{{ label('附加仓库|Extra repository') }}</dt>
            <dd>
              <template v-if="r.runtime_sources"
                >{{ sourceDescription(r.runtime_sources, extra.alias) }}<br
              /></template>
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
          <template v-if="r.reason && r.status !== 'failed'"
            ><dt>{{ t('runs.reason') }}</dt>
            <dd>{{ r.reason }}</dd></template
          >
          <template v-if="!error && r.status === 'succeeded' && r.artifact_digest && canDownload">
            <dt>{{ t('runs.artifact') }}</dt>
            <dd>
              <a :href="'/api' + path + '/artifacts/' + r.id + '/download'" download
                ><Download />{{ t('runs.download') }}</a
              >
            </dd>
          </template>
          <template
            v-if="
              !error &&
              ((canRerun && !r.runtime_sources && r.can_rerun) || (canCancel && r.can_cancel))
            "
          >
            <dt>{{ t('workspace.actions') }}</dt>
            <dd>
              <button
                v-if="canRerun && !r.runtime_sources && r.can_rerun"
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
        :title="
          r.status === 'failed'
            ? label('查看失败日志|View failure logs')
            : label('查看运行日志|View run logs')
        "
        @click="showLog(r, focusStage(r))"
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
  <RunLogDialog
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
    :title="
      t(action.kind === 'cancel' ? 'runs.cancelTitle' : 'runs.rerunTitle', {
        id: action.id,
      })
    "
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
      <p v-if="runDenied && selected && !formError" class="error" role="alert">
        {{ runAccessNote({ can_run: false }, canStart) }}
      </p>
      <p
        v-else-if="selected?.source_required && options && !selectedSource"
        class="error"
        role="alert"
      >
        {{
          label(
            '独立源码尚未同步成功，请检查仓库和提交。|Independent sources are not ready. Check the repository and commit.',
          )
        }}
        <RouterLink :to="path + '/pipelines?pipeline_id=' + selected.id">{{
          label('查看流水线|View pipeline')
        }}</RouterLink>
      </p>
      <p
        v-else-if="
          !busy && !formError && (!pipelines.length || (options && (!template || !source)))
        "
        class="error"
        role="alert"
      >
        {{ t('runs.noOptions') }}
      </p>
      <fieldset
        v-if="
          pipelines.length &&
          ((!busy && (!selected || runDenied)) ||
            (options && (pipelines.length > 1 || (template && source))))
        "
        :disabled="busy"
      >
        <label
          >{{ label('CI 流水线|CI pipeline')
          }}<select
            v-searchable
            name="pipeline_id"
            v-model="selectedPipeline"
            @change="choose(selectedPipeline, false)"
            required
          >
            <option v-if="!selected" :value="selectedPipeline" disabled>
              {{ label('当前流水线不可用，请重新选择|Unavailable. Select a pipeline') }}
            </option>
            <option v-for="p in pipelines" :key="p.id" :value="p.id">
              {{ pipelineName(p.id, p.name) }} · v{{ p.version
              }}{{ p.can_run === false ? label(' · 无运行权限| · No run access') : '' }}
            </option>
          </select></label
        >
        <RunSources
          v-if="manageSources && options && selectedSource?.sha"
          :key="selectedPipeline"
          :path
          :sha="selectedSource.sha"
          :binding-id="options.independent ? selectedPipeline : 'default'"
          v-model:temporary="temporary"
          @selection="runtime = $event"
          @changed="sourceChanged"
        />
        <div v-if="options && selectedSource && !temporary" class="source-review">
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
        <small v-if="!temporary && template === archiveRef">{{ label(archiveNotice) }}</small>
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
        <button v-else class="primary" :disabled="busy || !validOptions || !sourcesReady">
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
.history {
  container: runs / inline-size;
  --columns: 108px minmax(0, 1.2fr) minmax(0, 1.5fr) 108px 12px;
}
.run-row {
  position: relative;
}
.run-row + .run-row {
  border-top: 1px solid var(--line);
}
.column-head,
summary {
  display: grid;
  grid-template-columns: var(--columns);
  padding: 11px 92px 11px 16px;
  align-items: center;
  gap: 14px;
}
.column-head {
  position: relative;
  font-size: 13px;
  font-weight: 550;
  color: var(--muted);
  background: var(--subtle);
  border-bottom: 1px solid var(--line);
  padding-block: 8px;
}
.column-head span:last-child {
  position: absolute;
  right: 19px;
}
.log-button {
  position: absolute;
  top: 16px;
  right: 11px;
  font-size: 13px;
  gap: 5px;
}
.run-context,
.build-source,
.build-name {
  min-width: 0;
}
.build-name,
.build-source {
  display: flex;
  align-items: center;
  gap: 7px;
}
.build-name {
  font-weight: 600;
}
.build-name strong {
  color: var(--link);
  font-variant-numeric: tabular-nums;
  flex: none;
}
.build-source {
  margin-top: 3px;
  color: var(--muted);
  font-size: 12px;
}
.build-source code {
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex-shrink: 0;
  max-width: 70%;
}
.build-source small {
  white-space: nowrap;
  color: var(--link);
  font-size: 12px;
}
.build-source:has(small) code {
  flex-shrink: 1;
}
.branch {
  margin: 0;
  width: 13px;
  height: 13px;
}
time {
  color: var(--muted);
  font-size: 12px;
  display: grid;
  font-variant-numeric: tabular-nums;
}
.failure {
  color: light-dark(#a31b32, #ffabb6);
  background: light-dark(#fff4f6, #341e2b);
  display: flex;
  align-items: flex-start;
  gap: 8px;
  overflow-wrap: anywhere;
  padding: 9px 16px;
  font-size: 13px;
}
.failure svg {
  margin-top: 2px;
}
dl {
  border-top: 1px solid var(--line);
  font-size: 13px;
  gap: 8px;
  grid-template-columns: min(26%, 130px) minmax(0, 1fr);
}
dd small {
  display: block;
  margin-top: 4px;
  color: var(--muted);
}
dd code {
  max-width: 100%;
  overflow-wrap: anywhere;
}
@container runs (max-width: 810px) {
  .column-head,
  summary {
    grid-template-columns: 96px minmax(0, 1fr) minmax(0, 1.1fr) 84px 10px;
    gap: 10px;
    padding-inline: 12px 80px;
  }
  .log-button {
    right: 7px;
  }
  summary .badge {
    font-size: 12px;
    padding: 3px 7px;
  }
  .column-head span:last-child {
    right: 10px;
  }
}
@container runs (max-width: 680px) {
  .column-head {
    display: none;
  }
  summary {
    grid-template-columns: minmax(0, 1.15fr) minmax(0, 1fr) 80px;
    row-gap: 6px;
    padding: 10px 14px;
  }
  summary::after {
    grid-area: 1/3;
    justify-self: start;
  }
  .log-button {
    top: 5px;
    right: 8px;
  }
  summary .badge {
    grid-area: 1/1;
  }
  summary .run-context {
    grid-area: 2/1;
  }
  summary .compact {
    grid-area: 2/2/3/4;
  }
  summary time {
    grid-area: 1/2;
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    font-size: 11px;
    white-space: nowrap;
  }
}
@container runs (max-width: 445px) {
  summary {
    grid-template-columns: minmax(0, 1fr) 80px;
  }
  summary::after {
    grid-area: 1/2;
  }
  summary .run-context {
    grid-area: 2/1/3/3;
  }
  summary .compact {
    grid-area: 3/1/4/3;
  }
  summary time {
    grid-area: 4/1/5/3;
    justify-content: start;
  }
  dl {
    padding-inline: 12px;
  }
}
</style>
