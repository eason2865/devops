<script setup lang="ts">
import RecordLink from './RecordLink.vue'
import ListPager from './ListPager.vue'
import type { PageTarget } from './useCursorPages'
import CellText from './CellText.vue'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useDeliveryFilters } from './usePipelineFilter'
import { useVisibleRefresh } from './useVisibleRefresh'
import DeliveryFilters from './DeliveryFilters.vue'
import { pipelineName } from './stages'
import type { CDPipeline, DeliverySnapshot } from './CDPipelines.vue'
import { helmSummary, rolloutLabel, validHelm } from './rollout'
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
import { useChoicePages } from './useChoicePages'
import { usePages, withSearch } from './usePages'
import { useRecordSearch } from './useSearchQuery'
import Modal from './Modal.vue'
import BuildSelector from './BuildSelector.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; me: User; tool: string }>()
type Target = 'staging' | 'production'
type Decision = 'approved' | 'rejected'
type CheckStatus = 'external' | 'passed' | 'unchecked' | 'failed' | 'unavailable'
interface Release extends DeliverySnapshot {
  cd_ready: boolean
  id: string
  run_id?: string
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
    case 'external':
      return text('外部镜像许可有效', 'External image permit active')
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

const { query, search } = useRecordSearch()
const { pipelineId, filter, scoped, scopeBuilds, showRelease } = useDeliveryFilters()
const choices = usePages<CDPipeline>(() => path.value + '/cd_pipelines')
const { items: lines } = choices
const cdId = ref('default')
const chosen = computed(() => lines.value.find((x) => x.id === cdId.value))
const stageId = ref('')
const stages = computed(() => chosen.value?.destinations ?? [])
const multi = computed(() => stages.value.length > 1)
const destination = computed(() => stages.value.find((step) => step.id === stageId.value))
const readyLines = computed(() => lines.value.filter((x) => x.ready))
// A named destination must never silently turn into a default release.
const unavailable = computed(
  () =>
    !!filter.value &&
    filter.value !== 'default' &&
    !readyLines.value.some((line) => line.id === filter.value),
)
const canOpen = computed(
  () =>
    canCreate.value &&
    !busy.value &&
    !choices.loading.value &&
    !choices.error.value &&
    !unavailable.value,
)
const deliveryName = (row: Release) =>
  !row.cd_id || row.cd_id === 'default' ? text('默认发布', 'Default release') : row.cd_name
const stamp = (row: Release) =>
  deliveryName(row) +
  (row.cd_id && row.cd_id !== 'default'
    ? ' · v' +
      row.cd_version +
      ' / ' +
      (row.cd_path && row.cd_path.length > 1
        ? row.cd_path.findIndex((s) => s.id === row.environment_id) +
          1 +
          '/' +
          row.cd_path.length +
          ' · '
        : '') +
      row.environment_name +
      ' · v' +
      row.environment_version
    : '')
const ciStamp = (row: Release) =>
  pipelineName(row.pipeline_id, row.pipeline_name) + ' · v' + (row.pipeline_version || '0')
const list = usePages<Release>(
  () => withSearch(scoped(path.value + '/releases?view=' + view.value), search.value),
  undefined,
  'records',
)
// A pending search may settle just after a request or review dialog opens.
watch(search, () => {
  expanded.value = ''
  list.reset()
  if (canList.value) void list.load()
})
watch([pipelineId, filter], () => {
  // Browser history may change the filter while a modal or download is in flight.
  resetActions()
  expanded.value = ''
  notice.value = undefined
  list.reset()
  if (canList.value) void list.load()
})
const { items, loading, error, stale } = list
const archiveMode = computed(() => {
  const mode = chosen.value?.delivery_mode
  return mode === 'site' || mode === 'stack' ? mode : ''
})
const builds = useChoicePages<Run & { check_status: CheckStatus }>(
  () =>
    scopeBuilds(
      path.value +
        '/runs?view=release' +
        (archiveMode.value ? '&delivery_mode=' + archiveMode.value : ''),
    ),
  (r) =>
    !r.runtime_sources &&
    r.status === 'succeeded' &&
    !!r.artifact_digest &&
    r.check_status === 'passed' &&
    (!archiveMode.value || r.template_ref === 'local-' + archiveMode.value + '@1'),
)
const { items: runs, loading: runsLoading, error: runsError } = builds

const modal = ref<'create' | 'review'>()
const selected = ref<Release>()
const runId = builds.selection
const run = computed(() => runs.value.find((r) => r.id === runId.value))
const target = ref<Target>('staging')
const source = ref<'build' | 'external'>('build')
const external = computed(
  () => !multi.value && source.value === 'external' && chosen.value?.target === 'production',
)
const images = useChoicePages<{
  id?: string
  image: string
  expires_at?: string
  evidence?: string
}>(
  () =>
    external.value
      ? path.value + '/cd_pipelines/' + cdId.value + '/images'
      : path.value + '/runs/' + runId.value + '/images',
  undefined,
  (item) => (external.value ? item.id : item.image),
)
const image = images.selection
const showImages = computed(() => images.items.value.length > 0 || images.remote.active)
const chosenImage = computed(() =>
  images.items.value.find((i) => (external.value ? i.id === image.value : i.image === image.value)),
)
watch([target, runId, source, cdId], () => {
  images.reset()
  if (modal.value === 'create' && target.value === 'production' && (external.value || runId.value))
    void images.load()
})
function refreshImages() {
  images.reset()
  void images.load()
}
function gatePassed(item: Release) {
  return item.source === 'external'
    ? item.check_status === 'external' && !!item.permit_id
    : item.check_status === 'passed'
}
function approvalStatus(item: Release) {
  return item.source === 'external' && !gatePassed(item)
    ? text('外部镜像许可已过期或撤销。', 'The external image permit has expired or was revoked.')
    : checkLabel(item.check_status)
}
function confirmStrategy(target: Target, rollout?: Release | CDPipeline) {
  const strategy = rollout?.rollout_strategy
  return target === 'production' && (strategy === 'rolling' || strategy === 'helm')
    ? { rollout_strategy: strategy }
    : {}
}
const requestHelm = computed(
  () => target.value === 'production' && chosen.value?.rollout_strategy === 'helm',
)
function approvable(item: Release) {
  return (
    item.cd_ready !== false &&
    gatePassed(item) &&
    (item.target === 'staging' || !!item.image) &&
    (item.rollout_strategy !== 'helm' || validHelm(item.helm))
  )
}
const comment = ref('')
const decision = ref<Decision>()
const length = computed(() => [...comment.value.trim()].length)
const busy = ref(false)
const downloading = ref('')
let downloadController: AbortController | undefined
const formError = ref('')
const notice = ref<Release>()
const hiddenByFilters = computed(
  () =>
    notice.value &&
    ((filter.value && filter.value !== (notice.value.cd_id || 'default')) ||
      (pipelineId.value && notice.value.source === 'external') ||
      (search.value &&
        !loading.value &&
        !items.value.some((item) => item.id === notice.value?.id))),
)
useVisibleRefresh(
  () =>
    canList.value &&
    list.pageNumber.value === 1 &&
    !loading.value &&
    !modal.value &&
    !expanded.value &&
    !downloading.value &&
    !busy.value &&
    (!error.value || stale.value)
      ? 30000
      : 0,
  () => void list.poll(),
)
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
    (external.value || (canSeeBuilds.value && !!run.value && !runsLoading.value)) &&
    (cdId.value === 'default' || chosen.value?.ready === true) &&
    (!multi.value || !!destination.value) &&
    (!requestHelm.value || validHelm(chosen.value?.helm)) &&
    (target.value === 'staging' || (!!chosenImage.value && !images.loading.value))
  )
})
let submit = mutation()
let generation = 0
function close() {
  images.reset()
  builds.reset()
  modal.value = undefined
  source.value = 'build'
  cdId.value = 'default'
  selected.value = undefined
  decision.value = undefined
  target.value = 'staging'
  runId.value = comment.value = formError.value = ''
}
function open(item?: Release) {
  if (item ? !canReview(item) : !canOpen.value) return
  notice.value = undefined
  selected.value = item
  modal.value = item ? 'review' : 'create'
  if (!item) {
    cdId.value = filter.value || 'default'
    changeLine()
  }
}
function changeLine() {
  stageId.value = stages.value[0]?.id ?? ''
  changeStage()
}
watch(
  () => (modal.value === 'create' && canSeeBuilds.value ? archiveMode.value : undefined),
  (mode) => {
    if (mode !== undefined) refreshBuilds()
  },
)
function changeStage() {
  target.value = destination.value?.target ?? chosen.value?.target ?? 'staging'
  source.value =
    !multi.value && !canSeeBuilds.value && target.value === 'production' ? 'external' : 'build'
  formError.value = ''
}
function refreshBuilds() {
  builds.reset()
  formError.value = ''
  void builds.load()
}
function refreshList(direction: PageTarget = 'refresh') {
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
          ...(decision.value === 'approved' ? confirmStrategy(item.target, item) : {}),
        })
      : await submit<Release>(url, {
          ...(external.value
            ? { source: 'external', permit_id: chosenImage.value?.id }
            : { run_id: runId.value }),
          ...(chosen.value
            ? {
                cd_id: chosen.value.id,
                cd_version: chosen.value.version,
                ...(multi.value ? { environment_id: stageId.value } : {}),
                environment_version: destination.value?.version ?? chosen.value.environment_version,
              }
            : {}),
          target: target.value,
          ...confirmStrategy(target.value, chosen.value),
          ...(target.value === 'production' ? { image: chosenImage.value?.image } : {}),
          reason: comment.value.trim(),
        })
    if (active !== generation) return
    notice.value = result
    close()
    list.reset()
    await list.load()
  } catch (err) {
    if (active !== generation) return
    if (err instanceof ApiError && err.code === 'promotion_required') {
      formError.value = text(
        '请按顺序在前序环境成功部署同一构建后再申请。',
        'Deploy the same build to each earlier environment in order before requesting this stage.',
      )
    } else if (err instanceof ApiError && err.code === 'unsupported_deployment') {
      formError.value = text(
        '构建制品与发布目标不兼容，请检查流水线和目标环境。',
        'The artifact is incompatible with the deployment target. Check the pipeline and environment.',
      )
    } else if (err instanceof ApiError && err.code === 'external_image_unavailable') {
      if (item) {
        close()
        await list.load()
        if (active === generation) error.value = explain(err)
      } else {
        refreshImages()
        formError.value = explain(err)
      }
    } else if (err instanceof ApiError && err.code === 'strategy_mismatch') {
      formError.value = text(
        '请刷新审批页并核对生产发布策略。',
        'Refresh the review page and verify the production rollout strategy.',
      )
    } else if (err instanceof ApiError && err.code === 'delivery_changed') {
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
              '该制品在此环境已有待审批计划。',
              'This artifact already has a pending request for this destination.',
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
function resetActions() {
  generation++
  downloadController?.abort()
  downloading.value = ''
  close()
  busy.value = false
  submit = mutation()
}
function reset() {
  resetActions()
  expanded.value = ''
  list.reset()
  choices.reset()
  notice.value = undefined
}
watch(
  [
    path,
    () => props.me.id,
    () => props.tool,
    () => props.project.roles.join(),
    () => props.project.permissions?.join(),
  ],
  () => {
    reset()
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
      <button
        :aria-label="text('刷新申请', 'Refresh requests')"
        :disabled="loading || busy"
        @click="refreshList()"
      >
        <RefreshCw />
      </button>
      <button v-if="canCreate" :disabled="!canOpen" class="primary" @click="open()">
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
    <DeliveryFilters
      v-model:search="query"
      :placeholder="text('#申请号、环境、理由', '#Request ID, environment, reason')"
      :project
      :lines
      :snapshots="items"
      :disabled="busy"
      v-model:pipeline="pipelineId"
      v-model:cd="filter"
    />
    <p v-if="choices.error.value" role="alert" class="error">
      {{ translateError(choices.error.value) }}
      <button @click="choices.load()">{{ t('shell.retry') }}</button>
    </p>
    <p v-else-if="canCreate && unavailable && !choices.loading.value" role="alert" class="error">
      {{
        text(
          '当前 CD 流水线或目标环境不可用。请切换流水线，或刷新后重试。',
          'This CD pipeline or destination is unavailable. Choose another pipeline or refresh.',
        )
      }}
    </p>
    <p v-if="notice" role="status" class="success">
      {{ text('申请', 'Request') }} #{{ notice.id }} · {{ outcome(notice.status) }}
      <button
        v-if="hiddenByFilters"
        type="button"
        class="text"
        @click="showRelease(filter ? notice.cd_id || 'default' : '', notice.source === 'external')"
      >
        {{ text('调整筛选以查看此申请', 'Adjust filters to see this request') }}
      </button>
    </p>
    <p v-if="error" class="error" role="alert">
      <span v-if="stale">{{ t('workspace.stale') }}</span>
      {{ translateError(error) }}
      <button :disabled="loading" @click="stale ? list.poll() : refreshList()">
        {{ t('shell.retry') }}
      </button>
    </p>
    <p v-if="loading && !items.length" role="status">{{ t('runs.loading') }}</p>
    <section v-else-if="!items.length && !error" class="card empty" role="status">
      <ClipboardCheck />
      <h2>
        {{
          search
            ? text('没有匹配的发布申请', 'No matching requests')
            : view === 'inbox'
              ? text('暂无待审批申请', 'No requests awaiting review')
              : text('暂无发布申请', 'No release requests')
        }}
      </h2>
      <button v-if="search" class="text" @click="query = ''">{{ t('projects.clear') }}</button>
      <p v-else-if="view === 'all' && !canCreate">
        {{
          text(
            '有发布权限的成员可提交通过复检的构建，或通过命名生产 CD 申请发布已获许可的外部镜像。',
            'Publishers can request a verified build or a permitted external image on a named production CD pipeline.',
          )
        }}
      </p>
    </section>
    <section v-if="items.length" class="card records-list release-list">
      <div class="record labels">
        <span>{{ text('状态', 'Status') }}</span><span>{{
          text('申请 / 环境', 'Request / Target')
        }}</span>
        <span>{{ text('来源', 'Source') }}</span><span>{{ text('申请理由', 'Reason') }}</span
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
          <CellText
            v-if="item.source === 'external'"
            :text="text('外部镜像', 'External OCI')"
            :detail="item.image"
          />
          <span v-else class="secondary"
            ><span class="mobile-label">{{ text('构建', 'Build') }} </span
            ><RecordLink :project :record="item.run_id"
          /></span>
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
              :disabled="stale"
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
          <template v-if="item.source === 'external'">
            <dt>{{ text('镜像许可', 'Image permit') }}</dt>
            <dd>
              #{{ item.permit_id }} · {{ item.permit_evidence }} · {{ text('到期', 'Expires') }}
              {{ date(item.permit_expires_at || '') }}
            </dd>
          </template>
          <template v-else>
            <dt>{{ text('来源 CI', 'Source CI') }}</dt>
            <dd>{{ ciStamp(item) }}</dd>
            <dt>{{ text('构建', 'Build') }}</dt>
            <dd>#{{ item.run_id }}</dd>
          </template>
          <dt>{{ text('发布流水线', 'CD pipeline') }}</dt>
          <dd>{{ stamp(item) }}</dd>
          <dt>{{ text('申请人', 'Requester') }}</dt>
          <dd>
            {{ actor(item.created_by) }}
            <small v-if="approver && item.created_by === me.id && item.status === 'pending'">{{
              text('不能审批自己的申请', 'You cannot review your own request.')
            }}</small>
          </dd>
          <dt>{{ t('runs.artifactDigest') }}</dt>
          <dd>
            <code>{{ item.artifact_digest }}</code>
          </dd>
          <template v-if="item.target === 'production'">
            <dt>{{ text('发布策略', 'Rollout strategy') }}</dt>
            <dd>
              {{ rolloutLabel(item.rollout_strategy) }}
              <code v-if="item.rollout_strategy === 'helm'" class="helm-preview">{{
                helmSummary(item.helm)
              }}</code>
            </dd>
            <dt>{{ text('生产镜像', 'Production image') }}</dt>
            <dd>
              <code>{{
                item.image || text('历史申请未绑定镜像', 'Legacy request without an image')
              }}</code>
            </dd>
          </template>
          <dt>{{ text('当前质量状态', 'Current check') }}</dt>
          <dd :class="{ danger: !gatePassed(item) }">
            {{ approvalStatus(item) }}
            <RouterLink
              v-if="item.source !== 'external' && canSeeReports"
              :to="path + '/reports'"
              >{{ text('质量报告', 'Quality reports') }}</RouterLink
            >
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
              <button type="button" :disabled="!!downloading || stale" @click="download(item)">
                {{
                  downloading === item.id ? text('正在下载…', 'Downloading…') : t('runs.download')
                }}
              </button>
            </dd>
          </template>
        </dl>
      </article>
    </section>
    <ListPager
      cursor
      :model-value="list.pageNumber.value"
      :pages="list.knownPages.value"
      @update:model-value="refreshList"
      :disabled="loading || busy"
    />
  </template>
  <Modal
    v-if="modal"
    :class="{ 'helm-dialog': selected?.rollout_strategy === 'helm' || requestHelm }"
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
          <span v-if="selected.source === 'external'"
            >{{ text('外部镜像许可', 'External image permit') }} #{{ selected.permit_id }} ·
            {{ selected.permit_evidence }} · {{ text('到期', 'Expires') }}
            {{ date(selected.permit_expires_at || '') }}</span
          >
          <span v-else>CI · {{ ciStamp(selected) }}</span>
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
            >{{ environment(selected.target) }}
            <template v-if="selected.run_id">
              · {{ text('构建', 'Build') }} #{{ selected.run_id }}</template
            >
            · {{ text('申请人', 'Requester') }} {{ actor(selected.created_by) }}</span
          >
          <div>
            <small>{{ t('runs.artifactDigest') }}</small><br /><code>{{
              selected.artifact_digest
            }}</code>
          </div>
          <div v-if="selected.target === 'production'">
            <span
              >{{ text('发布策略', 'Rollout strategy') }} ·
              {{ rolloutLabel(selected.rollout_strategy) }}</span
            ><br />
            <code v-if="selected.rollout_strategy === 'helm'" class="helm-preview">{{
              helmSummary(selected.helm)
            }}</code>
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
          <p :class="{ danger: !gatePassed(selected) }">
            {{ approvalStatus(selected) }}
            <template v-if="selected.check_status === 'unavailable'">
              {{
                text(
                  '目前只能驳回。请为可用的制品重新申请。',
                  'Only rejection is available. Request a release for an available artifact.',
                )
              }}
            </template>
            <template v-else-if="!gatePassed(selected)">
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
                {{ line.name }} ·
                {{ line.destinations?.map((s) => s.name).join(' → ') || line.environment_name }}
              </option>
            </select>
          </label>
          <template v-if="multi">
            <label
              >{{ text('发布阶段', 'Deployment stage') }}
              <select
                v-searchable
                name="environment_id"
                v-model="stageId"
                @change="changeStage"
                required
              >
                <option v-for="(step, i) in stages" :value="step.id" :key="step.id">
                  {{ i + 1 }} / {{ stages.length }} · {{ step.name }} · v{{ step.version }}
                </option>
              </select>
            </label>
            <small>{{
              text(
                '每个阶段单独审批。晋级前须在前序环境按顺序成功部署同一构建。',
                'Each stage requires approval. Deploy the same build to all previous environments in order before promotion.',
              )
            }}</small>
          </template>
          <small v-else-if="chosen"
            >{{ text('目标环境', 'Destination') }} · {{ chosen.environment_name }} · v{{
              chosen.environment_version
            }}</small
          >
          <label v-if="!multi && chosen?.target === 'production'"
            >{{ text('制品来源', 'Artifact source') }}
            <select v-searchable name="source" v-model="source">
              <option value="build" :disabled="!canSeeBuilds">
                {{ text('项目构建', 'Project build') }}
              </option>
              <option value="external">{{ text('外部 OCI 镜像', 'External OCI image') }}</option>
            </select>
          </label>
          <template v-if="!external">
            <small v-if="canSeeBuilds && archiveMode">{{
              archiveMode === 'site'
                ? text('此发布路径仅支持站点构建制品。', 'This path requires a site build.')
                : text(
                    '此发布路径仅支持 DevOps 服务构建制品。',
                    'This path requires a DevOps stack build.',
                  )
            }}</small>
            <p v-if="!canSeeBuilds" role="alert" class="error">
              {{
                text(
                  '缺少查看构建的权限。可选择命名生产 CD 发布已获许可的外部镜像。',
                  'You cannot view builds. Select a named production CD pipeline to release a permitted external image.',
                )
              }}
            </p>
            <BuildSelector
              v-else-if="runs.length || builds.remote.active"
              :remote="builds.remote"
              v-model="runId"
              :runs="runs"
              :selected="run"
              verified
            />
            <p v-else-if="runsLoading" role="status">{{ t('runs.loading') }}</p>
            <p v-else-if="runsError" class="error" role="alert">
              {{ translateError(runsError) }}
              <button type="button" @click="refreshBuilds()">
                {{ t('shell.retry') }}
              </button>
            </p>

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
                <button type="button" @click="refreshBuilds()">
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
          </template>
          <label v-if="!chosen"
            >{{ text('目标环境', 'Target environment') }}
            <select v-searchable name="target" v-model="target">
              <option value="staging">{{ environment('staging') }}</option>
              <option value="production">{{ environment('production') }}</option>
            </select>
          </label>
          <span v-if="target === 'production'">
            {{ text('发布策略', 'Rollout strategy') }} ·
            {{ rolloutLabel(chosen?.rollout_strategy) }}
            <code v-if="requestHelm" class="helm-preview">{{ helmSummary(chosen?.helm) }}</code>
          </span>
          <template v-if="target === 'production' && (external || runId)">
            <p v-if="!showImages && images.loading.value" role="status">{{ t('runs.loading') }}</p>
            <p v-else-if="!showImages && images.error.value" class="error" role="alert">
              {{ translateError(images.error.value) }}
              <button type="button" @click="refreshImages()">{{ t('shell.retry') }}</button>
            </p>
            <p v-else-if="!showImages" role="status">
              {{
                external
                  ? text(
                      '暂无有效许可。请联系运维人员为当前 CD 版本登记已验证的镜像摘要。',
                      'No active permits. Ask an operator to admit a verified digest for this CD revision.',
                    )
                  : text(
                      '请先为本次构建登记不可变 OCI 镜像。',
                      'Register an immutable OCI image for this build first.',
                    )
              }}
            </p>
            <label v-else>
              {{ text('生产镜像', 'Production image') }}
              <select
                :key="source"
                v-searchable="external ? images.remote : undefined"
                v-model="image"
                name="image"
                required
              >
                <option disabled value="">
                  {{ text('选择仓库与摘要', 'Select repository and digest') }}
                </option>
                <option
                  v-for="i in images.items.value"
                  :key="i.id || i.image"
                  :value="external ? i.id : i.image"
                >
                  {{ external ? '#' + i.id + ' · ' : '' }}{{ i.image }}
                </option>
              </select>
              <code v-if="chosenImage">{{ chosenImage.image }}</code>
              <small v-if="external && chosenImage"
                >{{ chosenImage.evidence }} · {{ text('许可到期', 'Permit expires') }}
                {{ date(chosenImage.expires_at || '') }}</small
              >
            </label>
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
.helm-dialog {
  width: min(710px, 94vw);
}
.helm-preview {
  display: block;
  margin: 6px 0;
  padding: 8px 12px;
  border-radius: 8px;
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
