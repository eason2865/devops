<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ChartPie, ChevronRight, FlaskConical, RefreshCw, Search } from '@lucide/vue'
import { explain, permits, request, type Project } from './api'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { pipelineName, stageName } from './stages'
import CellText from './CellText.vue'
import ListPager from './ListPager.vue'
import Modal from './Modal.vue'
import PipelineFilter from './PipelineFilter.vue'
import RecordLink from './RecordLink.vue'
import { useLocalPages } from './useLocalPages'
import { usePages, withSearch } from './usePages'
import { usePipelineFilter } from './usePipelineFilter'
import { useRecordSearch } from './useSearchQuery'

interface Report {
  id: string
  run_id: string
  pipeline_id: string
  pipeline_name: string
  pipeline_version: string
  stage: string
  task_name?: string
  task_status: 'failed' | 'succeeded' | 'unknown'
  created_at: string
  total: number
}
interface Tests extends Report {
  failed: number
  errors: number
  skipped: number
  duration_ms: number
}
const formats = { go: 'Go', lcov: 'LCOV', jacoco: 'JaCoCo', cobertura: 'Cobertura' }
interface Coverage extends Report {
  min_coverage: number
  covered: number
  passed: boolean
  format: keyof typeof formats
}
function percent(row: Coverage) {
  // Rounding up could show 95% next to a failed 95% gate. The server
  // evaluates the exact fraction, independent of this display precision.
  const value = Math.floor((row.covered * 10000) / row.total) / 100
  return row.covered && value === 0 ? '<0.01%' : value + '%'
}
function measurement(row: Coverage) {
  const unit = row.format === 'go' ? label('语句|statements') : label('行|lines')
  return row.covered + ' / ' + row.total + ' ' + unit
}
const statuses = {
  failed: '失败|Failed',
  error: '错误|Error',
  skipped: '跳过|Skipped',
  passed: '通过|Passed',
}
type Status = keyof typeof statuses
interface Case {
  name: string
  suite: string
  status: Status
  duration_ms: number
}
type Details = Tests & { cases: Case[] }

const props = defineProps<{ project: Project }>()
const router = useRouter()
const route = useRoute()
// Checks remounts this list on tab, permission or project changes.
const coverage = route.query.tab === 'coverage'
const path = '/projects/' + props.project.id + (coverage ? '/coverage_reports' : '/test_reports')
const { query, search } = useRecordSearch()
const { pipelineId, scoped } = usePipelineFilter()
const reports = usePages<Tests | Coverage>(
  () => withSearch(scoped(path), search.value),
  undefined,
  coverage ? 'coverage' : 'tests',
)
const { items, loading, error } = reports
watch(
  [pipelineId, search],
  () => {
    reports.reset()
    void reports.load()
  },
  { immediate: true },
)
onBeforeUnmount(reports.reset)

function pipeline(report: Report) {
  return (
    pipelineName(report.pipeline_id, report.pipeline_name) +
    (report.pipeline_version ? ' · v' + report.pipeline_version : '')
  )
}
function taskStatus(row: Report) {
  if (row.task_status === 'failed') return label('任务失败|Task failed')
  if (row.task_status === 'succeeded') return label('任务成功|Task passed')
  return label('状态未知|Unknown')
}
function needsLog(row: Tests | Coverage) {
  return (
    row.task_status === 'failed' && ('covered' in row ? row.passed : !row.failed && !row.errors)
  )
}
const showLogHint = computed(
  () => permits(props.project, 'pipeline.view') && items.value.some(needsLog),
)
const logHint = computed(() =>
  label(
    '点击构建号定位任务，再点击节点旁的日志图标。|Select the build number, then the log icon beside the task.',
  ),
)
function taskTitle(row: Report) {
  return row.task_name && row.task_name !== row.stage ? row.task_name : stageName(row.stage)
}
function counts(row: Tests) {
  return [
    [label('通过|Passed'), row.total - row.failed - row.errors - row.skipped],
    [label('失败|Failed'), row.failed],
    [label('错误|Errors'), row.errors],
    [label('跳过|Skipped'), row.skipped],
  ]
    .map(([key, count]) => key + ' ' + count)
    .join(' · ')
}
function duration(ms: number) {
  return ms < 1000 ? ms + ' ms' : (ms / 1000).toLocaleString(locale.value) + ' s'
}
const selected = computed(() => {
  if (coverage) return ''
  const id = route.query.report
  return typeof id === 'string' && /^[1-9]\d*$/.test(id) ? id : ''
})
function show(id: string) {
  void router.push({ query: { ...route.query, report: id } })
}
function close() {
  const list = { query: { ...route.query, report: undefined } }
  // Back closes an in-app dialog. A shared link may have no list in its history.
  if (window.history.state?.back === router.resolve(list).fullPath) router.back()
  else void router.replace(list)
}
const details = shallowRef<Details>()
const detailError = ref('')
const retry = ref(0)
const keyword = ref('')
const status = ref<Status | ''>('')
watch(
  [selected, retry],
  async ([id], _, onCleanup) => {
    details.value = undefined
    detailError.value = keyword.value = status.value = ''
    if (!id) return
    const controller = new AbortController()
    const { signal } = controller
    onCleanup(() => controller.abort())
    try {
      const data = await request<Details>(path + '/' + id, { signal })
      if (signal.aborted) return
      if (
        data?.id !== id ||
        !Array.isArray(data.cases) ||
        !data.total ||
        data.cases.length !== data.total ||
        data.cases.some((c) => !c?.name || !Object.hasOwn(statuses, c.status))
      )
        detailError.value = '服务响应格式异常，请检查接口地址。'
      else details.value = data
    } catch (err) {
      if (!signal.aborted) detailError.value = explain(err)
    }
  },
  { immediate: true },
)

const casesList = ref<HTMLElement>()
const rank = { failed: 0, error: 0, skipped: 1, passed: 2 }
const { pageRows, pageNumber, pageCount } = useLocalPages(
  () => {
    const q = keyword.value.trim().toLowerCase()
    return (details.value?.cases ?? [])
      .filter(
        (c) =>
          (!status.value || c.status === status.value) &&
          (!q || (c.suite + ' ' + c.name).toLowerCase().includes(q)),
      )
      .sort((a, b) => rank[a.status] - rank[b.status])
  },
  [keyword, status, selected],
  10,
)
watch([pageNumber, keyword, status], () => {
  if (casesList.value) casesList.value.scrollTop = 0
})
</script>

<template>
  <div class="bar">
    <slot />
    <button
      :disabled="loading"
      :aria-label="
        label(coverage ? '刷新覆盖率|Refresh coverage' : '刷新测试结果|Refresh test results')
      "
      @click="reports.load()"
    >
      <RefreshCw />
    </button>
  </div>
  <PipelineFilter
    v-model:search="query"
    :project
    :snapshots="items"
    :placeholder="
      label(
        coverage
          ? '#构建号、任务、流水线、格式|#Build ID, task, pipeline, format'
          : '#构建号、任务 ID、流水线名|#Build ID, task ID, pipeline',
      )
    "
    v-model="pipelineId"
  />
  <p v-if="error" class="error" role="alert">
    {{ translateError(error) }}
    <button @click="reports.load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-else-if="loading" role="status">{{ t('runs.loading') }}</p>
  <section v-else-if="!items.length" class="card empty" role="status">
    <ChartPie v-if="coverage" />
    <FlaskConical v-else />
    <h2>
      {{
        search || pipelineId
          ? label(
              coverage
                ? '未找到匹配的覆盖率报告|No matching coverage reports'
                : '未找到匹配的测试结果|No matching test results',
            )
          : label(
              coverage
                ? '暂无覆盖率报告|No coverage reports yet'
                : '暂无测试结果|No test results yet',
            )
      }}
    </h2>
    <template v-if="search">
      <p v-if="/^#[1-9]\d*$/.test(search) && permits(project, 'pipeline.view')">
        {{
          label(
            '可检查构建日志，确认是否已生成有效报告。|Check the build log for a missing or invalid report.',
          )
        }}
        <RecordLink :project :record="search.slice(1)" />
      </p>
      <button @click="query = ''">{{ t('projects.clear') }}</button>
    </template>
    <p v-else-if="coverage">
      {{
        label(
          '在测试或脚本任务中启用「检查覆盖率」，运行后即可查看报告。|Enable Check coverage on a test or script task, then run the pipeline to collect a report.',
        )
      }}
    </p>
    <p v-else>
      {{
        label(
          '运行 Go 测试、Node.js 测试、站点单元测试，或在脚本任务中将 JUnit XML 写入 |Run Go, Node.js or Site unit tests, or have a script write JUnit XML to ',
        )
      }}
      <code>$DEVOPS_JUNIT</code
      >{{
        label('。仅显示运行时已收集的报告。|. Only reports collected during a run appear here.')
      }}
    </p>
    <RouterLink
      v-if="!search && permits(project, 'pipeline.edit') && permits(project, 'pipeline.view')"
      :to="'/projects/' + project.id + '/pipelines'"
    >
      {{ label('前往 CI 流水线|Open CI pipelines') }}
    </RouterLink>
  </section>
  <section v-else class="card records-list reports" :class="{ coverage }">
    <div class="record labels">
      <span>{{ label('任务状态|Task status') }}</span>
      <span>{{ label('构建 / 流水线|Build / Pipeline') }}</span>
      <span>{{ label(coverage ? '任务|Task' : '测试任务|Task') }}</span>
      <span>{{ label(coverage ? '覆盖率|Coverage' : '用例统计|Cases') }}</span>
      <span>{{ label('上报时间|Reported') }}</span>
      <span>{{ coverage ? label('覆盖率门禁|Coverage gate') : t('workspace.actions') }}</span>
    </div>
    <article v-for="row in items" :key="row.id" class="record">
      <span class="badge" :class="row.task_status">{{ taskStatus(row) }}</span>
      <div>
        <strong><RecordLink :project :record="row.run_id" :stage="row.stage" /></strong>
        <CellText :text="pipeline(row)" />
      </div>
      <div>
        <CellText :text="taskTitle(row)" />
        <code>{{ row.stage }}</code>
      </div>
      <div v-if="'covered' in row">
        <strong>{{ percent(row) }}</strong> · {{ formats[row.format] }}
        <CellText :text="measurement(row)" />
      </div>
      <div v-else>
        <strong
          >{{ row.total }} {{ label(row.total === 1 ? '个用例|test' : '个用例|tests') }}</strong
        >
        <CellText
          :text="counts(row)"
          :detail="
            counts(row) +
            '\n' +
            label('用例总耗时|Total test time') +
            ' ' +
            duration(row.duration_ms)
          "
        />
      </div>
      <time :datetime="row.created_at">{{
        new Date(row.created_at).toLocaleString(locale, { hour12: false })
      }}</time>
      <div v-if="'covered' in row" class="gate">
        <span class="badge" :class="row.passed ? 'succeeded' : 'failed'">
          {{ label(row.passed ? '达标|Met' : '未达标|Not met') }}
        </span>
        <small>{{ label('最低|Min.') }} {{ row.min_coverage }}%</small>
      </div>
      <button
        v-else
        class="text"
        @click="show(row.id)"
        :aria-label="label('查看用例|View tests') + ' #' + row.run_id + ' · ' + row.stage"
      >
        {{ label('查看用例|View tests') }}<ChevronRight />
      </button>
    </article>
    <p v-if="showLogHint" class="log-hint">
      {{
        label(
          coverage
            ? '部分任务覆盖率达标，但任务执行失败。|Some tasks met the coverage threshold but still failed.'
            : '部分任务失败，但上报用例中没有失败或错误。|Some tasks failed without reporting failed tests or errors.',
        )
      }}
      {{ logHint }}
    </p>
  </section>
  <ListPager
    cursor
    :model-value="reports.pageNumber.value"
    :pages="reports.knownPages.value"
    @update:model-value="reports.load"
    :disabled="loading"
  />

  <Modal
    v-if="selected"
    class="test-detail"
    :busy="false"
    :title="label('测试用例|Test cases') + (details ? ' · #' + details.run_id : '')"
    :error="detailError"
    @close="close"
  >
    <button v-if="detailError" @click="retry++">{{ t('shell.retry') }}</button>
    <p v-else-if="!details" role="status">{{ t('runs.loading') }}</p>
    <template v-else>
      <p>
        <span class="badge" :class="details.task_status">{{ taskStatus(details) }}</span>
        {{ label('构建|Build') }}
        <RecordLink :project :record="details.run_id" :stage="details.stage" /> ·
        {{ pipeline(details) }} · {{ taskTitle(details) }} (<code>{{ details.stage }}</code
        >)
      </p>
      <p v-if="needsLog(details)">
        {{
          label(
            '任务失败，但上报用例中没有失败或错误。|The task failed without reporting failed tests or errors.',
          )
        }}
        <template v-if="permits(project, 'pipeline.view')">{{ logHint }}</template>
      </p>
      <p>
        {{ counts(details) }} · {{ label('用例总耗时|Total test time') }}
        <span class="duration">{{ duration(details.duration_ms) }}</span>
      </p>
      <div class="record-filters">
        <label class="search">
          <Search />
          <input
            type="search"
            v-model="keyword"
            maxlength="400"
            :placeholder="label('搜索用例或套件|Search test or suite')"
            :aria-label="label('搜索用例或套件|Search test or suite')"
          />
        </label>
        <select v-model="status" v-searchable :aria-label="label('测试状态|Test status')">
          <option value="">{{ label('全部状态|All statuses') }}</option>
          <option v-for="(title, key) in statuses" :key :value="key">
            {{ label(title) }}
          </option>
        </select>
      </div>
      <section class="card records-list cases" ref="casesList" v-if="pageRows.length">
        <div class="record labels">
          <span>{{ label('状态|Status') }}</span>
          <span>{{ label('用例 / 套件|Test / Suite') }}</span>
          <span>{{ label('耗时|Duration') }}</span>
        </div>
        <article class="record" v-for="(item, index) in pageRows" :key="index">
          <span
            class="badge"
            :class="
              item.status === 'passed' ? 'succeeded' : item.status === 'skipped' ? '' : 'failed'
            "
          >
            {{ label(statuses[item.status]) }}
          </span>
          <div>
            <CellText :text="item.name" />
            <CellText v-if="item.suite" :text="item.suite" />
          </div>
          <span class="duration">{{ duration(item.duration_ms) }}</span>
        </article>
      </section>
      <p v-else role="status">
        {{ label('未找到匹配用例|No matching tests') }}
      </p>
      <ListPager v-model="pageNumber" :pages="pageCount" />
    </template>
  </Modal>
</template>
<style scoped>
.reports {
  --columns: 98px minmax(82px, 1fr) minmax(83px, 1fr) minmax(118px, 1.55fr) minmax(90px, 0.9fr)
    108px;
  --narrow: minmax(0, 1fr) minmax(0, 1.35fr);
}
.log-hint {
  margin: 0;
  padding: 10px 16px;
  border-top: 1px solid var(--line);
  font-size: 13px;
}
.test-detail p .badge {
  display: inline-flex;
  margin-right: 6px;
}
.reports code,
.coverage .cell-wrap:last-child,
.cell-wrap + .cell-wrap,
strong + .cell-wrap {
  color: var(--muted);
  font-size: 12px;
}
.gate .badge {
  margin-left: auto;
}
.test-detail {
  width: min(780px, 96vw);
  max-height: 92dvh;
  padding: clamp(14px, 3vw, 24px);
}
.test-detail :deep(.bar) {
  flex-wrap: nowrap;
}
.cases {
  max-height: max(210px, 46dvh);
  overflow-y: auto;
  scrollbar-gutter: stable;
  --columns: 100px minmax(0, 1fr) 108px;
  --narrow: 86px minmax(0, 1fr);
}
.cases .labels {
  position: sticky;
  top: 0;
}
.record {
  font-variant-numeric: tabular-nums;
}
.duration {
  white-space: nowrap;
}
@container (max-width:680px) {
  .cases article > :last-child {
    grid-column: 2;
    justify-self: start;
    font-size: 12px;
    color: var(--muted);
  }
  .reports article > :nth-child(even) {
    text-align: right;
  }
}
</style>
