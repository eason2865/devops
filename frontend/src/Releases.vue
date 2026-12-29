<script setup lang="ts">
import CellText from './CellText.vue'
import { computed, inject, onBeforeUnmount, ref, watch } from 'vue'
import { routeLocationKey } from 'vue-router'
import { pipelineName } from './stages'
import type { CDPipeline, DeliverySnapshot } from './CDPipelines.vue'
import { ClipboardCheck, Plus, RefreshCw } from '@lucide/vue'
import {
  ApiError,
  explain,
  mutation,
  permits,
  request,
  type Project,
  type Run,
  type User,
} from './api'
import { locale, t, translateError } from './i18n'
import { usePages } from './usePages'
import Modal from './Modal.vue'
import BuildSelector from './BuildSelector.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; me: User; tool: string }>()
type Target = 'staging' | 'production'
type Decision = 'approved' | 'rejected'
type CheckStatus = 'passed' | 'unchecked' | 'failed' | 'unavailable'
interface Release extends DeliverySnapshot {
  cd_ready: boolean
  id: string
  run_id: string
  artifact_digest: string
  image?: string
  check_status: CheckStatus
  target: Target
  reason: string
  created_by: string
  created_at: string
  status: 'pending' | Decision
  reviewed_by: string
  reviewed_at: string
  review_note: string
}
const text = (zh: string, en: string) => (locale.value === 'en' ? en : zh)
const expanded = ref('')
const views = {
  releases: 'all',
  requests: 'mine',
  inbox: 'inbox',
  history: 'history',
} as const
const view = computed(() => views[props.tool as keyof typeof views])
const title = computed(
  () =>
    ({
      all: text('发布申请', 'Release requests'),
      mine: text('我的申请', 'My requests'),
      inbox: text('待我审批', 'Awaiting my review'),
      history: text('审批记录', 'Review history'),
    })[view.value],
)
const outcome = (s: Release['status']) =>
  ({
    pending: text('待审批', 'Pending'),
    approved: text('已批准', 'Approved'),
    rejected: text('已驳回', 'Rejected'),
  })[s]
const environment = (target: Target) =>
  target === 'production' ? text('生产', 'Production') : text('预发布', 'Staging')
const date = (value: string) =>
  value ? new Date(value).toLocaleString(locale.value, { hour12: false }) : '—'
const actor = (id: string) => (id === props.me.id ? t('members.self') : '#' + id)
const path = computed(() => '/projects/' + props.project.id)
const approver = computed(() => permits(props.project, 'release.approve'))
const canSeeReports = computed(() => permits(props.project, 'checks.view'))
const canCheck = computed(() => permits(props.project, 'checks.run'))
const canSeeBuilds = computed(() => permits(props.project, 'pipeline.view'))
const canList = computed(() =>
  view.value === 'inbox' ? approver.value : permits(props.project, 'release.view'),
)
const canCreate = computed(
  () => permits(props.project, 'release.create') && ['all', 'mine'].includes(view.value),
)
function checkLabel(status: CheckStatus) {
  switch (status) {
    case 'passed':
      return text('复检通过', 'Check passed')
    case 'failed':
      return text('最近一次复检未通过', 'The latest check failed.')
    case 'unchecked':
      return text('该制品尚未复检', 'This artifact has not been checked yet.')
    case 'unavailable':
      return text('原构建或制品已不可用。', 'The original build or artifact is unavailable.')
    default:
      return text(
        '无法确认制品状态，请刷新申请。',
        'Artifact status is unavailable. Refresh the request.',
      )
  }
}
const canReview = (item: Release) =>
  approver.value &&
  item.status === 'pending' &&
  !!item.created_by &&
  item.created_by !== props.me.id
const disclaimer = computed(() =>
  text(
    '审批只记录决定，不会触发部署。',
    'Approval records a decision and does not deploy the artifact.',
  ),
)

const route = inject(routeLocationKey, undefined)
const filter = ref('')
const choices = usePages<CDPipeline>(() => path.value + '/cd_pipelines')
const { items: lines } = choices
const cdId = ref('default')
const chosen = computed(() => lines.value.find((x) => x.id === cdId.value))
const readyLines = computed(() => lines.value.filter((x) => x.ready))
const deliveryName = (row: Release) =>
  !row.cd_id || row.cd_id === 'default' ? text('默认发布', 'Default release') : row.cd_name
const stamp = (row: Release) =>
  deliveryName(row) +
  (row.cd_id && row.cd_id !== 'default'
    ? ' · v' + row.cd_version + ' / ' + row.environment_name + ' · v' + row.environment_version
    : '')
const ciStamp = (row: Release) =>
  pipelineName(row.pipeline_id, row.pipeline_name) + ' · v' + (row.pipeline_version || '0')
const list = usePages<Release>(
  () =>
    path.value +
    '/releases?view=' +
    view.value +
    (filter.value ? '&cd_id=' + encodeURIComponent(filter.value) : ''),
)
function applyFilter() {
  expanded.value = ''
  list.reset()
  void list.load()
}
const { items, loading, error, next, previous } = list
const builds = usePages<Run & { check_status: CheckStatus }>(
  () => path.value + '/runs?view=release',
  (r) => r.status === 'succeeded' && !!r.artifact_digest && r.check_status === 'passed',
)
const {
  items: runs,
  loading: runsLoading,
  error: runsError,
  next: moreRuns,
  previous: priorRuns,
} = builds

const modal = ref<'create' | 'review'>()
const selected = ref<Release>()
const runId = ref('')
const run = computed(() => runs.value.find((r) => r.id === runId.value))
const target = ref<Target>('staging')
const image = ref('')
const images = usePages<{ image: string }>(() => path.value + '/runs/' + runId.value + '/images')
watch([target, runId], () => {
  images.reset()
  image.value = ''
  if (target.value === 'production' && runId.value) void images.load()
})
function changeImages(direction: 'next' | 'previous' | 'refresh') {
  image.value = ''
  void images.load(direction)
}
function approvable(item: Release) {
  return (
    item.cd_ready !== false &&
    item.check_status === 'passed' &&
    (item.target === 'staging' || !!item.image)
  )
}
const comment = ref('')
const decision = ref<Decision>()
const length = computed(() => [...comment.value.trim()].length)
const busy = ref(false)
const downloading = ref('')
let downloadController: AbortController | undefined
const formError = ref('')
const notice = ref<{ id: string; status: Release['status'] }>()
const ready = computed(() => {
  if (busy.value || length.value < 1 || length.value > 500) return false
  if (modal.value === 'review')
    return (
      !!selected.value &&
      canReview(selected.value) &&
      (decision.value === 'rejected' ||
        (decision.value === 'approved' && approvable(selected.value)))
    )
  return (
    modal.value === 'create' &&
    canCreate.value &&
    canSeeBuilds.value &&
    !!run.value &&
    (cdId.value === 'default' || chosen.value?.ready === true) &&
    (target.value === 'staging' || images.items.value.some((i) => i.image === image.value)) &&
    !runsLoading.value
  )
})
let submit = mutation()
let generation = 0
function close() {
  images.reset()
  builds.reset()
  modal.value = undefined
  cdId.value = 'default'
  selected.value = undefined
  decision.value = undefined
  target.value = 'staging'
  runId.value = comment.value = formError.value = ''
}
function open(item?: Release) {
  if (item ? !canReview(item) : !canCreate.value) return
  notice.value = undefined
  selected.value = item
  modal.value = item ? 'review' : 'create'
  if (!item && canSeeBuilds.value) {
    cdId.value = readyLines.value.some((x) => x.id === filter.value) ? filter.value : 'default'
    changeLine()
    changeBuildPage('refresh')
  }
}
function changeLine() {
  target.value = chosen.value?.target ?? 'staging'
  formError.value = ''
}
function changeBuildPage(direction: 'next' | 'previous' | 'refresh') {
  runId.value = ''
  formError.value = ''
  void builds.load(direction)
}
function refreshList(direction: 'next' | 'previous' | 'refresh' = 'refresh') {
  notice.value = undefined
  void list.load(direction)
  if (direction === 'refresh' && permits(props.project, 'release.view')) void choices.load('poll')
}
async function download(item: Release) {
  if (
    item.cd_ready === false ||
    downloading.value ||
    item.check_status !== 'passed' ||
    !permits(props.project, 'release.download')
  )
    return
  const active = generation
  downloadController = new AbortController()
  downloading.value = item.id
  error.value = ''
  try {
    const zip = await request<Blob>(path.value + '/releases/' + item.id + '/download', {
      signal: downloadController.signal,
    })
    if (active !== generation) return
    const link = document.createElement('a')
    link.href = URL.createObjectURL(zip)
    link.download = 'release-' + props.project.id + '-' + item.id + '.zip'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 1000)
  } catch (err) {
    if (active !== generation) return
    if (err instanceof ApiError && [403, 404, 409].includes(err.status)) await list.load()
    if (active === generation && !error.value) error.value = explain(err)
  } finally {
    if (active === generation) downloading.value = ''
  }
}
async function save() {
  if (!ready.value) return
  const active = generation
  const item = selected.value
  const url = path.value + '/releases'
  busy.value = true
  formError.value = ''
  try {
    const result = item
      ? await submit<Release>(url + '/' + item.id + '/review', {
          decision: decision.value,
          note: comment.value.trim(),
        })
      : await submit<Release>(url, {
          run_id: runId.value,
          ...(chosen.value
            ? {
                cd_id: chosen.value.id,
                cd_version: chosen.value.version,
                environment_version: chosen.value.environment_version,
              }
            : {}),
          target: target.value,
          ...(target.value === 'production' ? { image: image.value } : {}),
          reason: comment.value.trim(),
        })
    if (active !== generation) return
    notice.value = { id: result.id, status: result.status }
    close()
    list.reset()
    await list.load()
  } catch (err) {
    if (active !== generation) return
    if (err instanceof ApiError && err.code === 'delivery_changed') {
      close()
      await Promise.all([list.load(), choices.load()])
      if (active === generation)
        error.value = text(
          '发布流水线或环境已变更，请重新申请。',
          'The CD pipeline or destination changed. Submit a new release request.',
        )
    } else if (item && err instanceof ApiError && [403, 404, 409].includes(err.status)) {
      close()
      await list.load()
      if (active === generation && !error.value) error.value = explain(err)
    } else {
      formError.value =
        err instanceof ApiError && err.code === 'duplicate_plan'
          ? text(
              '该构建在同一环境类型已有待审批计划。',
              'This build already has a pending request for this environment type.',
            )
          : explain(err)
      if (
        !item &&
        err instanceof ApiError &&
        ['check_required', 'check_failed', 'missing_artifact', 'bundle_expired'].includes(
          err.code ?? '',
        )
      ) {
        runId.value = ''
        builds.reset()
        await builds.load()
      }
    }
  } finally {
    if (active === generation) busy.value = false
  }
}
function reset() {
  generation++
  downloadController?.abort()
  downloading.value = ''
  close()
  expanded.value = ''
  list.reset()
  choices.reset()
  busy.value = false
  notice.value = undefined
  submit = mutation()
}
watch(
  [
    path,
    () => props.me.id,
    () => props.tool,
    () => route?.query.cd_id,
    () => props.project.roles.join(),
    () => props.project.permissions?.join(),
  ],
  () => {
    reset()
    const id = route?.query.cd_id
    filter.value = typeof id === 'string' && /^(default|[1-9][0-9]{0,18})$/.test(id) ? id : ''
    if (canList.value) {
      void list.load()
      if (permits(props.project, 'release.view') || canCreate.value) void choices.load()
    }
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>

<template>
  <div class="bar">
    <div>
      <h2>{{ title }}</h2>
      <p>{{ disclaimer }}</p>
    </div>
    <div v-if="canList" class="actions">
      <select
        v-searchable
        v-if="lines.length || filter"
        class="cd-select"
        :aria-label="text('筛选 CD 流水线', 'Filter CD pipelines')"
        name="cd_filter"
        v-model="filter"
        @change="applyFilter"
      >
        <option value="">{{ text('全部 CD 流水线', 'All CD pipelines') }}</option>
        <option value="default">{{ text('默认发布', 'Default release') }}</option>
        <option v-for="line in lines" :key="line.id" :value="line.id">{{ line.name }}</option>
      </select>
      <button
        :aria-label="text('刷新申请', 'Refresh requests')"
        :disabled="loading || busy"
        @click="refreshList()"
      >
        <RefreshCw />
      </button>
      <button
        v-if="canCreate"
        :disabled="busy || choices.loading.value"
        class="primary"
        @click="open()"
      >
        <Plus />{{ text('新建发布申请', 'New request') }}
      </button>
    </div>
  </div>
  <section v-if="!canList" class="card empty">
    {{
      view === 'inbox'
        ? text('缺少发布审批权限。', 'Release approval permission is required.')
        : text('缺少查看发布申请的权限。', 'Permission to view release requests is required.')
    }}
  </section>
  <template v-else>
    <p v-if="choices.error.value" role="alert" class="error">
      {{ translateError(choices.error.value) }}
      <button @click="choices.load()">{{ t('shell.retry') }}</button>
    </p>
    <p v-if="notice" role="status" class="success">
      {{ text('申请', 'Request') }} #{{ notice.id }} · {{ outcome(notice.status) }}
    </p>
    <p v-if="error" class="error" role="alert">
      {{ translateError(error) }} <button @click="refreshList()">{{ t('shell.retry') }}</button>
    </p>
    <p v-if="loading" role="status">{{ t('runs.loading') }}</p>
    <section v-else-if="!items.length && !error" class="card empty" role="status">
      <ClipboardCheck />
      <h2>
        {{
          view === 'inbox'
            ? text('暂无待审批申请', 'No requests awaiting review')
            : text('暂无发布申请', 'No release requests')
        }}
      </h2>
      <p v-if="view === 'all' && !canCreate">
        {{
          text(
            '有发布权限的成员可为通过复检的成功构建发起申请。',
            'Publishers can request a release after a successful build passes its artifact check.',
          )
        }}
      </p>
    </section>
    <section v-if="items.length" class="card records-list release-list">
      <div class="record labels">
        <span>{{ text('状态', 'Status') }}</span><span>{{
          text('申请 / 环境', 'Request / Target')
        }}</span>
        <span>{{ text('构建', 'Build') }}</span><span>{{ text('申请理由', 'Reason') }}</span
        ><span>{{ text('申请时间', 'Created') }}</span
        ><span>{{ t('workspace.actions') }}</span>
      </div>
      <article v-for="item in items" :key="item.id">
        <div class="record">
          <span
            class="badge"
            :class="{ succeeded: item.status === 'approved', failed: item.status === 'rejected' }"
            >{{ outcome(item.status) }}</span
          >
          <strong :id="'request-' + item.id"
            >#{{ item.id }} · {{ environment(item.target) }}
            <small><CellText :text="deliveryName(item)" :detail="stamp(item)" /></small>
            <small v-if="item.cd_ready === false" class="danger">{{
              text('配置已变更', 'Configuration changed')
            }}</small></strong
          >
          <span class="secondary"
            ><span class="mobile-label">{{ text('构建', 'Build') }} </span>#{{ item.run_id }}</span
          >
          <CellText
            class="reason"
            :text="item.reason"
            :detail="
              [
                text('申请人', 'Requester') + ' ' + actor(item.created_by),
                item.reason,
                item.review_note,
              ]
                .filter(Boolean)
                .join('\n')
            "
          />
          <time :datetime="item.created_at">{{ date(item.created_at) }}</time>
          <div class="actions">
            <button
              v-if="canReview(item)"
              class="text"
              :aria-describedby="'request-' + item.id"
              @click="open(item)"
            >
              {{ text('审核', 'Review') }}
            </button>
            <button
              class="text"
              :aria-expanded="expanded === item.id"
              :aria-describedby="'request-' + item.id"
              @click="expanded = expanded === item.id ? '' : item.id"
            >
              {{ expanded === item.id ? text('收起', 'Less') : text('详情', 'Details') }}
            </button>
          </div>
        </div>
        <dl v-if="expanded === item.id">
          <dt>{{ text('来源 CI', 'Source CI') }}</dt>
          <dd>{{ ciStamp(item) }}</dd>
          <dt>{{ text('发布流水线', 'CD pipeline') }}</dt>
          <dd>{{ stamp(item) }}</dd>
          <dt>{{ text('申请人', 'Requester') }}</dt>
          <dd>
            {{ actor(item.created_by) }}
            <small v-if="approver && item.created_by === me.id && item.status === 'pending'">{{
              text('不能审批自己的申请', 'You cannot review your own request.')
            }}</small>
          </dd>
          <dt>{{ text('构建', 'Build') }}</dt>
          <dd>#{{ item.run_id }}</dd>
          <dt>{{ t('runs.artifactDigest') }}</dt>
          <dd>
            <code>{{ item.artifact_digest }}</code>
          </dd>
          <template v-if="item.target === 'production'">
            <dt>{{ text('生产镜像', 'Production image') }}</dt>
            <dd>
              <code>{{
                item.image || text('历史申请未绑定镜像', 'Legacy request without an image')
              }}</code>
            </dd>
          </template>
          <dt>{{ text('当前质量状态', 'Current check') }}</dt>
          <dd :class="{ danger: item.check_status !== 'passed' }">
            {{ checkLabel(item.check_status) }}
            <RouterLink v-if="canSeeReports" :to="path + '/reports'">{{
              text('质量报告', 'Quality reports')
            }}</RouterLink>
          </dd>
          <dt>{{ text('申请理由', 'Reason') }}</dt>
          <dd>{{ item.reason }}</dd>
          <template v-if="item.status !== 'pending'">
            <dt>{{ text('审批人', 'Reviewer') }}</dt>
            <dd>{{ actor(item.reviewed_by) }} · {{ date(item.reviewed_at) }}</dd>
            <dt>{{ text('审批意见', 'Review note') }}</dt>
            <dd>{{ item.review_note }}</dd>
          </template>
          <template
            v-if="
              item.status === 'approved' &&
              item.target === 'staging' &&
              item.cd_ready !== false &&
              item.check_status === 'passed' &&
              permits(project, 'release.download')
            "
          >
            <dt>{{ text('预发布制品', 'Staging ZIP') }}</dt>
            <dd>
              <button type="button" :disabled="!!downloading" @click="download(item)">
                {{
                  downloading === item.id ? text('正在下载…', 'Downloading…') : t('runs.download')
                }}
              </button>
            </dd>
          </template>
        </dl>
      </article>
    </section>
    <div v-if="next || previous" class="actions">
      <button :disabled="loading || !previous" @click="refreshList('previous')">
        {{ t('workspace.previous') }}
      </button>
      <span class="page-index" aria-current="page">{{
        t('workspace.page', { n: list.pageNumber.value })
      }}</span>
      <button :disabled="loading || !next" @click="refreshList('next')">
        {{ t('workspace.next') }}
      </button>
    </div>
  </template>
  <Modal
    v-if="modal"
    :title="
      selected
        ? text('审核申请', 'Review request') + ' #' + selected.id
        : text('新建发布申请', 'New request')
    "
    :busy
    :error="formError"
    @close="close"
  >
    <form @submit.prevent="save">
      <fieldset :disabled="busy">
        <strong>{{ project.name }} · {{ project.slug }}</strong>
        <template v-if="selected">
          <span>CI · {{ ciStamp(selected) }}</span>
          <span>CD · {{ stamp(selected) }}</span>
          <p v-if="selected.cd_ready === false" role="alert" class="error">
            {{
              text(
                '配置已变更，只能驳回并重新申请。',
                'The destination changed. Reject this request and submit a new one.',
              )
            }}
          </p>
          <span
            >{{ environment(selected.target) }} · {{ text('构建', 'Build') }} #{{
              selected.run_id
            }}
            · {{ text('申请人', 'Requester') }} {{ actor(selected.created_by) }}</span
          >
          <div>
            <small>{{ t('runs.artifactDigest') }}</small><br /><code>{{
              selected.artifact_digest
            }}</code>
          </div>
          <div v-if="selected.target === 'production'">
            <small>{{ text('生产镜像', 'Production image') }}</small><br />
            <code v-if="selected.image">{{ selected.image }}</code>
            <span v-else class="error">{{
              text(
                '请驳回未绑定镜像的历史申请并重新申请。',
                'Reject this legacy request and resubmit with an image.',
              )
            }}</span>
          </div>
          <p>{{ text('申请理由', 'Reason') }} · {{ selected.reason }}</p>
          <p :class="{ danger: selected.check_status !== 'passed' }">
            {{ checkLabel(selected.check_status) }}
            <template v-if="selected.check_status === 'unavailable'">
              {{
                text(
                  '目前只能驳回。请为可用的制品重新申请。',
                  'Only rejection is available. Request a release for an available artifact.',
                )
              }}
            </template>
            <template v-else-if="selected.check_status !== 'passed'">
              {{
                text(
                  '目前只能驳回。复检通过后刷新申请即可批准。',
                  'Only rejection is available. Refresh after the artifact passes its check to approve.',
                )
              }}
            </template>
          </p>
          <fieldset>
            <legend>{{ text('审批决定', 'Decision') }}</legend>
            <div class="choices">
              <label
                ><input
                  v-model="decision"
                  name="decision"
                  type="radio"
                  value="approved"
                  :disabled="!approvable(selected)"
                  required
                />{{ text('批准', 'Approve') }}</label
              >
              <label
                ><input
                  v-model="decision"
                  name="decision"
                  type="radio"
                  value="rejected"
                  required
                />{{ text('驳回', 'Reject') }}</label
              >
            </div>
          </fieldset>
        </template>
        <template v-else>
          <label
            >{{ text('发布流水线', 'CD pipeline') }}
            <select v-searchable name="cd_id" v-model="cdId" @change="changeLine">
              <option value="default">{{ text('默认发布', 'Default release') }}</option>
              <option v-for="line in readyLines" :value="line.id" :key="line.id">
                {{ line.name }} · {{ line.environment_name }}
              </option>
            </select>
          </label>
          <small v-if="chosen"
            >{{ text('目标环境', 'Destination') }} · {{ chosen.environment_name }} · v{{
              chosen.environment_version
            }}</small
          >
          <p v-if="!canSeeBuilds" role="alert" class="error">
            {{
              text(
                '缺少查看构建的权限，请联系项目维护者。',
                'You need permission to view builds. Contact a project maintainer.',
              )
            }}
          </p>
          <p v-else-if="runsLoading" role="status">{{ t('runs.loading') }}</p>
          <p v-else-if="runsError" class="error" role="alert">
            {{ translateError(runsError) }}
            <button type="button" @click="changeBuildPage('refresh')">
              {{ t('shell.retry') }}
            </button>
          </p>
          <BuildSelector
            v-else-if="runs.length"
            v-model="runId"
            :runs="runs"
            :selected="run"
            verified
          />
          <div v-else class="no-candidates" role="status">
            {{
              text(
                '暂无可选构建。仅可申请最近一次复检通过的成功构建。',
                'No eligible builds. A successful build must also pass its latest artifact check.',
              )
            }}
            <div class="actions">
              <RouterLink :to="path + '/runs'">{{ t('shell.runs') }}</RouterLink>
              <RouterLink v-if="canSeeReports" :to="path + '/reports'">{{
                text('质量报告', 'Quality reports')
              }}</RouterLink>
              <button type="button" @click="changeBuildPage('refresh')">
                {{ text('刷新构建', 'Refresh builds') }}
              </button>
            </div>
            <small v-if="!canSeeReports">
              {{
                text(
                  '当前账号不能查看质量报告，请联系有复检权限的成员。',
                  'You cannot view quality reports. Ask a member with check permission for help.',
                )
              }}
            </small>
            <small v-else-if="!canCheck">
              {{
                text(
                  '你可以查看报告。请联系有复检权限的成员发起检查。',
                  'You can view reports. Ask a member with check permission to run the check.',
                )
              }}
            </small>
          </div>
          <div v-if="priorRuns || moreRuns" class="actions">
            <button
              type="button"
              :disabled="runsLoading || !priorRuns"
              @click="changeBuildPage('previous')"
            >
              {{ t('workspace.previous') }}
            </button>
            <span class="page-index" aria-current="page">{{
              t('workspace.page', { n: builds.pageNumber.value })
            }}</span>
            <button
              type="button"
              :disabled="runsLoading || !moreRuns"
              @click="changeBuildPage('next')"
            >
              {{ t('workspace.next') }}
            </button>
          </div>
          <label
            >{{ text('目标环境', 'Target environment') }}
            <select v-searchable name="target" v-model="target" :disabled="!!chosen">
              <option value="staging">{{ environment('staging') }}</option>
              <option value="production">{{ environment('production') }}</option>
            </select>
          </label>
          <template v-if="target === 'production' && runId">
            <p v-if="images.loading.value" role="status">{{ t('runs.loading') }}</p>
            <p v-else-if="images.error.value" class="error" role="alert">
              {{ translateError(images.error.value) }}
              <button type="button" @click="changeImages('refresh')">{{ t('shell.retry') }}</button>
            </p>
            <p v-else-if="!images.items.value.length" role="status">
              {{
                text(
                  '请先为本次构建登记不可变 OCI 镜像。',
                  'Register an immutable OCI image for this build first.',
                )
              }}
            </p>
            <label v-else>
              {{ text('生产镜像', 'Production image') }}
              <select v-searchable v-model="image" name="image" required>
                <option disabled value="">
                  {{ text('选择仓库与摘要', 'Select repository and digest') }}
                </option>
                <option v-for="i in images.items.value" :key="i.image" :value="i.image">
                  {{ i.image }}
                </option>
              </select>
              <code v-if="image">{{ image }}</code>
            </label>
            <div v-if="images.previous.value || images.next.value" class="actions">
              <button
                type="button"
                :disabled="images.loading.value || !images.previous.value"
                @click="changeImages('previous')"
              >
                {{ t('workspace.previous') }}
              </button>
              <span class="page-index" aria-current="page">{{
                t('workspace.page', { n: images.pageNumber.value })
              }}</span>
              <button
                type="button"
                :disabled="images.loading.value || !images.next.value"
                @click="changeImages('next')"
              >
                {{ t('workspace.next') }}
              </button>
            </div>
          </template>
        </template>
        <label
          >{{ selected ? text('审批意见', 'Review note') : text('申请理由', 'Reason') }}
          <textarea
            :name="selected ? 'note' : 'reason'"
            rows="3"
            v-model="comment"
            required
            aria-describedby="length-help"
            :aria-invalid="length > 500"
          />
        </label>
        <small id="length-help" :class="{ danger: length > 500 }">{{
          t('runs.reasonLimit', { count: length })
        }}</small>
        <small>{{ disclaimer }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="close">{{ t('workspace.cancel') }}</button>
        <button :class="decision === 'rejected' ? 'destructive' : 'primary'" :disabled="!ready">
          {{
            !selected
              ? text('提交申请', 'Submit request')
              : decision === 'approved'
                ? text('确认批准', 'Confirm approval')
                : decision === 'rejected'
                  ? text('确认驳回', 'Confirm rejection')
                  : text('提交决定', 'Submit decision')
          }}
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.cd-select {
  max-width: min(240px, 100%);
  width: auto;
}
.record strong small {
  display: block;
  font-weight: 400;
  margin-top: 3px;
}
.release-list {
  --columns: 1fr 1.3fr 0.6fr 1.8fr 1.5fr auto;
}
.release-list:has([aria-describedby]:first-child:not(:last-child)) {
  --columns: 1fr 1.25fr 0.6fr 1.4fr 1.55fr 124px;
}
.record > :last-child {
  min-width: 64px;
  justify-content: end;
}
article dl {
  background: var(--subtle);
}
@container (max-width:680px) {
  .record strong {
    justify-self: end;
  }
  .record .reason {
    grid-column: 1/-1;
    grid-row: 3;
  }
  .record time {
    justify-self: end;
  }
  .record .actions {
    grid-column: 1/-1;
  }
}
article dl {
  grid-template-columns: minmax(80px, 115px) minmax(0, 1fr);
  align-items: start;
}
dd,
code {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
textarea {
  width: 100%;
  min-width: 0;
  resize: vertical;
  color: inherit;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 8px;
  font: inherit;
  padding: 10px;
}
select {
  min-width: 0;
  max-width: 100%;
}
form .actions {
  flex-wrap: wrap;
}
.no-candidates {
  display: grid;
  gap: 8px;
}
.no-candidates .actions {
  justify-content: flex-start;
}
@media (max-width: 480px) {
  article dl {
    display: block;
  }
  dd + dt {
    margin-top: 8px;
  }
}
</style>
