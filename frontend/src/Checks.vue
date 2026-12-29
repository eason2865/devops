<script setup lang="ts">
import { pipelineName } from './stages'
import { usePipelineFilter } from './usePipelineFilter'
import PipelineFilter from './PipelineFilter.vue'
import CellText from './CellText.vue'
import { permits } from './api'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { CircleCheck, CircleX, Download, FileCheck, Play, RefreshCw } from '@lucide/vue'
import { explain, mutation, type Project, type Run } from './api'
import { locale, t, translateError } from './i18n'
import { usePages } from './usePages'
import Modal from './Modal.vue'
import BuildSelector from './BuildSelector.vue'

interface Check {
  id: string
  run_id: string
  pipeline_id?: string
  pipeline_name?: string
  pipeline_version?: string
  created_by: string
  created_at: string
  artifact_digest: string
  digest_ok: boolean
  archive_ok: boolean
  html_ok: boolean
}

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project }>()
const text = (zh: string, en: string) => (locale.value === 'en' ? en : zh)
const path = computed(() => '/projects/' + props.project.id)
const canRun = computed(() => permits(props.project, 'checks.run'))
const assertions = computed(
  () =>
    [
      { key: 'digest_ok', label: text('SHA-256 摘要匹配', 'SHA-256 matches') },
      {
        key: 'archive_ok',
        label: text('ZIP 仅含可读取的 index.html', 'ZIP contains only a readable index.html'),
      },
      {
        key: 'html_ok',
        label: text('UTF-8 HTML 结构完整且非空', 'Nonempty UTF-8 HTML document'),
      },
    ] as const,
)
const passed = (row: Check) => assertions.value.every((a) => row[a.key] === true)
const result = (ok: boolean) => (ok === true ? text('通过', 'Passed') : text('未通过', 'Failed'))
const date = (value: string) =>
  value ? new Date(value).toLocaleString(locale.value, { hour12: false }) : '—'
const json = (row: Check) =>
  'data:application/json;charset=utf-8,' + encodeURIComponent(JSON.stringify(row, null, 2))

const { pipelineId, scoped } = usePipelineFilter()
const checks = usePages<Check>(() => scoped(path.value + '/checks'))
const { items: rows, loading, error, next, previous, pageNumber } = checks
const builds = usePages<Run>(
  () => scoped(path.value + '/runs?view=artifacts'),
  (run) => run.status === 'succeeded' && !!run.artifact_digest,
)
const {
  items: runs,
  loading: waiting,
  error: runError,
  next: more,
  previous: prior,
  pageNumber: buildPage,
} = builds
const open = ref(false)
const busy = ref(false)
const formError = ref('')
const runId = ref('')
const selected = computed(() => runs.value.find((r) => r.id === runId.value))
const receipt = ref<Check>()
let submit = mutation()
let scope = 0

function close() {
  builds.reset()
  open.value = false
  formError.value = runId.value = ''
}
function choose(direction: 'next' | 'previous' | 'refresh' = 'refresh') {
  if (!canRun.value || busy.value) return
  open.value = true
  formError.value = runId.value = ''
  void builds.load(direction)
}
async function execute() {
  if (!open.value || !canRun.value || busy.value || !selected.value) return
  const active = scope
  busy.value = true
  formError.value = ''
  try {
    const item = await submit<Check>(path.value + '/checks', {
      run_id: selected.value.id,
    })
    if (active !== scope) return
    close()
    receipt.value = item
    checks.reset()
    await checks.load()
  } catch (err) {
    if (active === scope) formError.value = explain(err)
  } finally {
    if (active === scope) busy.value = false
  }
}
function reset() {
  scope++
  close()
  checks.reset()
  receipt.value = undefined
  busy.value = false
  submit = mutation()
}
watch(
  [path, canRun, pipelineId, () => props.project.permissions.join()],
  () => {
    reset()
    void checks.load()
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>

<template>
  <div class="bar">
    <div>
      <h2>
        {{ text('质量报告', 'Quality reports') }}
      </h2>
      <p>
        {{
          text(
            '复检流水线生成的 ZIP 制品。摘要、归档和 HTML 结构三项检查须全部通过。',
            'Recheck ZIP artifacts from successful builds. All three checks must pass.',
          )
        }}
      </p>
    </div>
    <div class="actions">
      <button
        :aria-label="text('刷新复检记录', 'Refresh checks')"
        :disabled="loading || busy"
        @click="checks.load()"
      >
        <RefreshCw />
      </button>
      <button v-if="canRun" class="primary" :disabled="busy" @click="choose()">
        <Play />{{ text('发起复检', 'New check') }}
      </button>
    </div>
  </div>
  <PipelineFilter :project :snapshots="rows" v-model="pipelineId" :disabled="busy" />
  <p v-if="!canRun" class="read-only">
    {{
      text(
        '当前权限仅允许查看和导出报告。',
        'Your permissions allow viewing and exporting reports only.',
      )
    }}
  </p>
  <p v-if="receipt" role="status" :class="passed(receipt) ? 'success' : 'error'">
    {{ text('复检', 'Check') }} #{{ receipt.id }} · {{ text('构建', 'Build') }} #{{
      receipt.run_id
    }}
    ·
    {{ result(passed(receipt)) }}
  </p>
  <p v-if="error" class="error" role="alert">
    {{ translateError(error) }}
    <button @click="checks.load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-else-if="loading" role="status">{{ t('runs.loading') }}</p>
  <section v-else-if="!rows.length" class="card empty" role="status">
    <FileCheck />
    <h2>{{ text('暂无复检记录', 'No checks yet') }}</h2>
    <p v-if="canRun">
      {{
        text('选择成功构建，开始第一次复检。', 'Choose a successful build to run the first check.')
      }}
    </p>
  </section>
  <section v-else class="card records-list checks">
    <div class="record labels">
      <span>{{ text('结果', 'Result') }}</span><span>{{
        text('复检 / 构建', 'Check / Build')
      }}</span
      ><span>{{ text('检查项', 'Checks') }}</span> <span>{{ text('时间', 'Time') }}</span><span>{{
        t('workspace.actions')
      }}</span>
    </div>
    <article v-for="row in rows" :key="row.id" class="record" :aria-labelledby="'check-' + row.id">
      <span class="badge" :class="passed(row) ? 'succeeded' : 'failed'">
        <component :is="passed(row) ? CircleCheck : CircleX" />{{ result(passed(row)) }}
      </span>
      <strong :id="'check-' + row.id"
        ><span class="mobile-label">{{ text('复检', 'Check') }} </span>#{{ row.id }} /
        <span class="mobile-label">{{ text('构建', 'Build') }} </span>#{{ row.run_id }}
        <CellText
          class="check-line"
          :text="
            pipelineName(row.pipeline_id, row.pipeline_name) +
            (row.pipeline_version ? ' · v' + row.pipeline_version : '')
          "
      /></strong>
      <CellText
        class="checks-detail"
        :text="assertions.filter((a) => row[a.key]).length + ' / 3 ' + text('通过', 'passed')"
        :detail="
          [
            ...assertions.map((a) => a.label + ' · ' + result(row[a.key])),
            text('执行人', 'Run by') + ' #' + row.created_by,
            row.artifact_digest,
          ].join('\n')
        "
      />
      <time :datetime="row.created_at">{{ date(row.created_at) }}</time>
      <a
        :href="json(row)"
        :download="'check-' + project.id + '-' + row.id + '.json'"
        :aria-describedby="'check-' + row.id"
        ><Download />{{ text('导出 JSON', 'Export JSON') }}</a
      >
    </article>
  </section>
  <div v-if="previous || next" class="actions">
    <button :disabled="!previous || loading" @click="checks.load('previous')">
      {{ t('workspace.previous') }}
    </button>
    <span class="page-index" aria-current="page">{{ t('workspace.page', { n: pageNumber }) }}</span>
    <button :disabled="!next || loading" @click="checks.load('next')">
      {{ t('workspace.next') }}
    </button>
  </div>

  <Modal
    v-if="open && canRun"
    :title="text('发起 ZIP 复检', 'New ZIP check')"
    :busy
    :error="formError"
    @close="close"
  >
    <form @submit.prevent="execute">
      <fieldset :disabled="busy">
        <strong>{{ project.name }} · {{ project.slug }}</strong>
        <p v-if="waiting" role="status">{{ t('runs.loading') }}</p>
        <p v-else-if="runError" class="error" role="alert">
          {{ translateError(runError) }}
          <button type="button" @click="choose()">
            {{ t('shell.retry') }}
          </button>
        </p>
        <BuildSelector v-else-if="runs.length" v-model="runId" :runs="runs" :selected="selected" />
        <p v-else role="status">
          {{ text('暂无生成制品的成功构建。', 'No successful builds with artifacts yet.') }}
          <RouterLink v-if="permits(project, 'pipeline.view')" :to="scoped(path + '/runs')">{{
            t('shell.runs')
          }}</RouterLink>
        </p>
        <div v-if="prior || more" class="actions">
          <button type="button" :disabled="!prior || waiting" @click="choose('previous')">
            {{ t('workspace.previous') }}
          </button>
          <span class="page-index" aria-current="page">{{
            t('workspace.page', { n: buildPage })
          }}</span>
          <button type="button" :disabled="!more || waiting" @click="choose('next')">
            {{ t('workspace.next') }}
          </button>
        </div>
        <small>{{
          text(
            '每次复检都会生成独立报告，原构建结果不变。',
            'Each check creates a separate report and leaves the original build result unchanged.',
          )
        }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="close">
          {{ t('workspace.cancel') }}
        </button>
        <button class="primary" :disabled="busy || !selected">
          {{ text('执行复检', 'Run check') }}
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.read-only {
  margin: 0 0 16px;
}
.record strong {
  min-width: 0;
  max-width: 100%;
}
.check-line {
  display: block;
  font-size: 12px;
  font-weight: 450;
  color: var(--muted);
}
.checks {
  --columns: 1fr 1.2fr 1fr 1.75fr 1fr;
  --narrow: minmax(94px, 1fr) minmax(0, 1.5fr);
}
@container (max-width:680px) {
  .record strong {
    justify-self: end;
    text-align: end;
  }
  .record time {
    justify-self: end;
  }
  .record a {
    grid-column: 1/-1;
    font-size: 13px;
  }
}
select {
  min-width: 0;
  max-width: 100%;
}
</style>
