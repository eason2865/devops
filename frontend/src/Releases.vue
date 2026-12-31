<script setup lang="ts">
import { waveTitle, type ServiceDraft } from './releasePlan'
import RecordLink from './RecordLink.vue'
import ListPager from './ListPager.vue'
import type { PageTarget } from './useCursorPages'
import CellText from './CellText.vue'
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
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
  page,
  permits,
  request,
  serverTime,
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
import ApprovalSummary from './ApprovalSummary.vue'
import PublisherSummary from './PublisherSummary.vue'
import { publisherDownloadIssue, publisherIssue, type PublisherPolicy } from './publishers'
import DeploymentWindow from './DeploymentWindow.vue'
import {
  admissionIssue,
  localWindowTime,
  utcOffset,
  useDeploymentWindow,
  type WindowBounds,
} from './deploymentWindow'
import { actionErrors, protectedTarget, staleBatch } from './errorMessages'
import {
  approvalBlock,
  approvalProgress,
  assigned,
  isSequential,
  levelLabel,
  reviewLevels,
  type ApprovalPolicy,
  type Review,
} from './approval'

defineOptions({ inheritAttrs: false })
const props = defineProps<{
  project: Project
  me: User
  tool: string
  serviceEditor?: { original?: ServiceDraft; reserved: ServiceDraft[] }
}>()
const emit = defineEmits<{ cancel: []; service: [service: ServiceDraft] }>()
const restoring = ref(false)
type Target = 'staging' | 'production'
type Decision = 'approved' | 'rejected'
type CheckStatus = 'external' | 'passed' | 'unchecked' | 'failed' | 'unavailable'
interface Release extends DeliverySnapshot, ApprovalPolicy, PublisherPolicy, WindowBounds {
  release_plan_id?: string
  release_plan_name?: string
  wave?: number
  wave_ready?: boolean
  reviews?: Review[]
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
  status: 'pending' | Decision | 'withdrawn' | 'expired'
  approval_deadline?: string
  closed_at?: string
  withdraw_reason?: string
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
    withdrawn: text('已撤回', 'Withdrawn'),
    expired: text('已过期', 'Expired'),
  })[s]
const environment = (target: Target) =>
  target === 'production' ? text('生产', 'Production') : text('预发布', 'Staging')
const date = (value?: string) =>
  value ? new Date(value).toLocaleString(locale.value, { hourCycle: 'h23' }) : '—'
const actor = (id: string) => (id === props.me.id ? t('members.self') : '#' + id)
const path = computed(() => '/projects/' + props.project.id)
const approver = computed(() => permits(props.project, 'release.approve'))
const canSeeReports = computed(() => permits(props.project, 'checks.view'))
const canCheck = computed(() => permits(props.project, 'checks.run'))
const canSeeBuilds = computed(() => permits(props.project, 'pipeline.view'))
const canList = computed(
  () =>
    !props.serviceEditor &&
    (view.value === 'inbox' ? approver.value : permits(props.project, 'release.view')),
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
const voted = (item: Release) => item.reviews?.some((review) => review.reviewed_by === props.me.id)
const lostReviewMembership = (item: Release) =>
  props.project.explicit_member === false &&
  item.approval_mode !== 'project' &&
  item.approvers?.some((person) => person.id === props.me.id)
const canReview = (item: Release) =>
  approver.value &&
  item.status === 'pending' &&
  !!item.created_by &&
  item.created_by !== props.me.id &&
  !lostReviewMembership(item) &&
  assigned(item, props.me.id) &&
  !voted(item)
function reviewReason(item: Release) {
  if (voted(item)) return text('你已审核此申请', 'You have already reviewed this request.')
  if (lostReviewMembership(item))
    return text(
      '你仍在审批人名单中，请重新加入项目后再审批。',
      'You are still listed as an approver. Rejoin the project before reviewing.',
    )
  if (isSequential(item)) {
    const levels = reviewLevels(item)
    if (!levels.length) return ''
    const index = levels.findIndex((level) => level.approver_ids.includes(props.me.id))
    if (index >= 0)
      return (
        levelLabel(index + 1) +
        ' · ' +
        (levels[index].passed
          ? text('该级已完成审批。', 'This level has already been approved.')
          : text('请等待前一级审批通过。', 'Wait for the previous level to approve.'))
      )
  }
  return text('你不是该申请的指定审批人', 'You are not a designated approver for this request.')
}
const canWithdraw = (item: Release) =>
  canCreate.value && item.status === 'pending' && item.created_by === props.me.id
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
const availableLines = computed(() =>
  lines.value.filter(
    (x) =>
      x.ready &&
      (!props.serviceEditor ||
        (x.id !== 'default' &&
          !props.serviceEditor.reserved.some((item) => item.input.cd_id === x.id))),
  ),
)
const readyLines = computed(() => availableLines.value.filter((line) => line.can_request !== false))
const denied = computed(() => chosen.value?.can_request === false)
const denialMessage = computed(() => translateError(actionErrors.cd_request_forbidden))
const environmentId = computed(() => destination.value?.id ?? chosen.value?.environment_id)
const duplicate = computed(() =>
  props.serviceEditor?.reserved.some((item) => item.input.environment_id === environmentId.value),
)
// Also remember 409s when the policy changes after the directory loaded.
const protectedChannels = ref(new Set<Target>())
const blockedChannels = computed(() => {
  const result = new Set(protectedChannels.value)
  const targets = choices.metadata.value.protected_targets
  if (Array.isArray(targets)) {
    for (const lane of targets) if (lane === 'staging' || lane === 'production') result.add(lane)
    return result
  }
  // Older directories only expose policies via linked stages.
  for (const line of lines.value.filter((item) => item.ready))
    for (const step of line.destinations ?? [])
      if (
        step.publishers?.length ||
        isSequential(step) ||
        (step.approval_mode && step.approval_mode !== 'project')
      )
        result.add(step.target)
  return result
})
function defaultBlocked(item: Release) {
  return (
    (!item.cd_id || item.cd_id === 'default') &&
    (item.cd_ready === false || blockedChannels.value.has(item.target))
  )
}
const requestHint = computed(() =>
  duplicate.value
    ? text(
        '此环境已在计划中，请选择其他环境。',
        'This destination is already in the plan. Choose another one.',
      )
    : cdId.value === 'default' && blockedChannels.value.has(target.value)
      ? translateError(protectedTarget)
      : publisherIssue(destination.value, props.me.id, props.project) ||
        approvalBlock(destination.value, props.me.id),
)
// A named destination must never silently turn into a default release.
const unavailable = computed(
  () =>
    !!filter.value &&
    filter.value !== 'default' &&
    !readyLines.value.some((line) => line.id === filter.value),
)
const unavailableMessage = computed(() =>
  lines.value.some((line) => line.id === filter.value && line.can_request === false)
    ? denialMessage.value
    : text(
        '当前 CD 流水线或目标环境不可用。请切换流水线，或刷新后重试。',
        'This CD pipeline or destination is unavailable. Choose another pipeline or refresh.',
      ),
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
  (item) =>
    view.value !== 'inbox' ||
    (!isSequential(item) && !lostReviewMembership(item)) ||
    canReview(item),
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

const modal = ref<'create' | 'review' | 'withdraw'>()
const selected = ref<Release>()
const {
  enabled: limitDeployment,
  from: deployFrom,
  until: deployUntil,
  now,
  zone,
  issue: windowIssue,
  fields: windowFields,
  sync: syncWindow,
} = useDeploymentWindow(() => (selected.value ? [...items.value, selected.value] : items.value))
const timeoutPreset = ref('')
const timeoutCustom = ref('')
const timeoutMinutes = computed(() => {
  if (!timeoutPreset.value) return undefined
  const minutes =
    timeoutPreset.value === 'custom' ? timeoutCustom.value.trim() : timeoutPreset.value
  const value = Number(minutes)
  return /^\d+$/.test(minutes) && value >= 1 && value <= 43200 ? value : null
})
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
  (err) => {
    if (external.value && err instanceof ApiError && err.code === 'cd_request_forbidden')
      denyCurrentRequest(err)
  },
)
const image = images.selection
const showImages = computed(() => images.items.value.length > 0 || images.remote.active)
const chosenImage = computed(() =>
  images.items.value.find((i) => (external.value ? i.id === image.value : i.image === image.value)),
)
watch([target, runId, source, cdId], () => {
  if (restoring.value) return
  images.reset()
  if (modal.value === 'create' && target.value === 'production' && (external.value || runId.value))
    void images.load()
})
function refreshImages() {
  images.reset()
  void images.load()
}
function denyCurrentRequest(err: ApiError) {
  lines.value = lines.value.map((line) =>
    line.id === cdId.value ? { ...line, can_request: false } : line,
  )
  formError.value = explain(err)
}
async function refreshAccess() {
  if (busy.value || !denied.value) return
  const active = generation
  busy.value = true
  try {
    // Only update access. Never silently rebase a draft onto a new CD or environment version.
    const result = await page<CDPipeline>(path.value + '/cd_pipelines')
    if (active !== generation) return
    const current = result.items.find((line) => line.id === cdId.value)
    if (current?.can_request !== true) {
      formError.value = actionErrors.cd_request_forbidden
      return
    }
    lines.value = lines.value.map((line) =>
      line.id === current.id ? { ...line, can_request: true } : line,
    )
    formError.value = ''
    if (external.value && images.error.value) refreshImages()
  } catch (err) {
    if (active === generation) formError.value = explain(err)
  } finally {
    if (active === generation) busy.value = false
  }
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
    !defaultBlocked(item) &&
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
const closedRequest = ref('')
const refreshNotices = () => window.dispatchEvent(new Event('notice-refresh'))
const deadlineCheck = ref<'checking' | 'failed'>()
let deadlineController: AbortController | undefined

// A request may move to another page or leave the current search while the
// dialog is open. Check just that ID, independently of the list and cursor.
async function verifyDeadline() {
  const item = selected.value
  if (!item || deadlineCheck.value === 'checking' || busy.value) return
  deadlineController = new AbortController()
  const { signal } = deadlineController
  deadlineCheck.value = 'checking'
  formError.value = ''
  try {
    const pathForID = withSearch(path.value + '/releases?view=' + view.value, '#' + item.id)
    const result = await page<Release>(pathForID, '', signal)
    if (signal.aborted) return
    const current = result.items.find((row) => row.id === item.id)
    if (current?.status === 'pending' && (canReview(current) || canWithdraw(current))) {
      selected.value = current
      deadlineCheck.value = undefined
      return
    }
    const active = generation
    close()
    refreshNotices()
    await list.load()
    if (active === generation && !error.value) {
      if (current?.status === 'pending')
        error.value = text(
          '该申请已移出待审批列表。',
          'This request is no longer awaiting your review.',
        )
      else closedRequest.value = item.id
    }
  } catch (err) {
    if (signal.aborted) return
    deadlineCheck.value = 'failed'
    formError.value = explain(err)
  }
}

watch([items, modal, selected, busy, loading, stale, deadlineCheck], (_, __, onCleanup) => {
  if (busy.value || deadlineCheck.value || (!modal.value && (loading.value || stale.value))) return
  // A different row reaching its deadline must not interrupt an open draft.
  const rows = modal.value ? (selected.value ? [selected.value] : []) : items.value
  const deadlines = rows.flatMap((row) =>
    row.status === 'pending' && row.approval_deadline ? [Date.parse(row.approval_deadline)] : [],
  )
  const delay = Math.min(...deadlines) - serverTime()
  if (!Number.isFinite(delay)) return
  const timer = window.setTimeout(
    async () => {
      if (selected.value) return verifyDeadline()
      const active = generation
      await list.poll()
      if (active === generation) refreshNotices()
    },
    Math.min(2_147_483_647, delay > 0 ? Math.ceil(delay) : 3000),
  )
  onCleanup(() => window.clearTimeout(timer))
})
const hiddenByFilters = computed(
  () =>
    notice.value &&
    view.value !== 'inbox' &&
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
    (!expanded.value ||
      items.value.some((item) => item.id === expanded.value && item.release_plan_id)) &&
    !downloading.value &&
    !busy.value &&
    (!error.value || stale.value)
      ? 30000
      : 0,
  () => void list.poll(),
)
const ready = computed(() => {
  if (busy.value || restoring.value || length.value < 1 || length.value > 500) return false
  if (deadlineCheck.value) return false
  if (modal.value === 'withdraw') return !!selected.value && canWithdraw(selected.value)
  if (modal.value === 'review')
    return (
      !!selected.value &&
      canReview(selected.value) &&
      (decision.value === 'rejected' ||
        (decision.value === 'approved' && approvable(selected.value)))
    )
  return (
    modal.value === 'create' &&
    (!props.serviceEditor || !!environmentId.value) &&
    !requestHint.value &&
    !windowIssue.value &&
    timeoutMinutes.value !== null &&
    canCreate.value &&
    (external.value || (canSeeBuilds.value && !!run.value && !runsLoading.value)) &&
    ((!props.serviceEditor && cdId.value === 'default') ||
      (!!chosen.value && readyLines.value.includes(chosen.value))) &&
    (!multi.value || !!destination.value) &&
    (!requestHelm.value || validHelm(chosen.value?.helm)) &&
    (target.value === 'staging' || (!!chosenImage.value && !images.loading.value))
  )
})
let submit = mutation()
let generation = 0
function close() {
  deadlineController?.abort()
  deadlineCheck.value = undefined
  images.reset()
  builds.reset()
  modal.value = undefined
  source.value = 'build'
  cdId.value = 'default'
  selected.value = undefined
  decision.value = undefined
  timeoutPreset.value = timeoutCustom.value = ''
  limitDeployment.value = false
  target.value = 'staging'
  runId.value = comment.value = formError.value = ''
}
// A plan item uses the normal request editor, but its only output is an
// in-memory input. All requests are committed by a single plan submission.
async function openService() {
  const active = generation
  const original = props.serviceEditor?.original
  modal.value = 'create'
  restoring.value = true
  cdId.value = ''
  try {
    await choices.load()
    if (active !== generation || !original || choices.error.value || !readyLines.value.length)
      return
    const input = original.input
    comment.value = input.reason
    if (input.approval_timeout_minutes) {
      timeoutPreset.value = 'custom'
      timeoutCustom.value = String(input.approval_timeout_minutes)
    }
    if (input.deploy_from && input.deploy_until) {
      limitDeployment.value = true
      await nextTick()
      if (active !== generation) return
      deployFrom.value = localWindowTime(Date.parse(input.deploy_from))
      deployUntil.value = localWindowTime(Date.parse(input.deploy_until))
    }
    const line = readyLines.value.find((row) => row.id === input.cd_id)
    if (lines.value.some((row) => row.id === input.cd_id && row.can_request === false)) {
      formError.value = actionErrors.cd_request_forbidden
      return
    }
    if (
      !line ||
      !(line.destinations?.length
        ? line.destinations.some((step) => step.id === input.environment_id)
        : line.environment_id === input.environment_id)
    ) {
      formError.value = text(
        '原 CD 或目标环境已变更，请重新选择。',
        'The CD pipeline or destination changed. Choose again.',
      )
      return
    }
    cdId.value = input.cd_id
    stageId.value = input.environment_id
    changeStage()
    if (input.permit_id && !multi.value && target.value === 'production') source.value = 'external'
    if (input.run_id && canSeeBuilds.value) await builds.restore(input.run_id, '#' + input.run_id)
    if (active !== generation) return
    if (input.image && target.value === 'production' && (external.value || runId.value))
      await images.restore(
        input.permit_id || input.image,
        input.permit_id ? '#' + input.permit_id + ' ' + (input.image.split('@')[1] || '') : '',
      )
    if (active !== generation || denied.value) return
    if ((input.run_id && !run.value) || (input.image && !chosenImage.value))
      formError.value = text(
        '原制品不可用，请重新选择。',
        'The previous artifact is unavailable. Choose another one.',
      )
    else if (
      line.version !== input.cd_version ||
      (destination.value?.version ?? line.environment_version) !== input.environment_version
    )
      formError.value = text(
        'CD 或环境已更新，请核对配置后保存。',
        'The pipeline or destination changed. Review the new settings before saving.',
      )
  } finally {
    await nextTick()
    if (active === generation) restoring.value = false
  }
}
function open(item?: Release) {
  if (item ? stale.value || !(canReview(item) || canWithdraw(item)) : !canOpen.value) return
  closedRequest.value = ''
  notice.value = undefined
  selected.value = item
  modal.value = !item ? 'create' : canWithdraw(item) ? 'withdraw' : 'review'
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
  () =>
    modal.value === 'create' &&
    canSeeBuilds.value &&
    (!props.serviceEditor || (chosen.value && !external.value))
      ? archiveMode.value
      : undefined,
  (mode) => {
    if (mode !== undefined && !restoring.value) refreshBuilds()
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
  closedRequest.value = ''
  notice.value = undefined
  void list.load(direction)
  if (direction === 'refresh') {
    protectedChannels.value.clear()
    if (permits(props.project, 'release.view')) void choices.load('poll')
  }
}
const downloadRestriction = (item: Release) =>
  publisherDownloadIssue(item, props.me.id, props.project)
const staleAdmissions = ref(new Set<string>())
const waveIssue = (item: Release) =>
  staleAdmissions.value.has(item.id)
    ? translateError(staleBatch)
    : item.release_plan_id && item.wave_ready !== true
      ? translateError('请先完成发布计划审批和前序批次部署')
      : ''
const downloadIssue = computed(() => {
  const item = items.value.find((row) => row.id === expanded.value)
  return item ? downloadRestriction(item) || waveIssue(item) || admissionIssue(item, now.value) : ''
})
async function download(item: Release) {
  syncWindow()
  if (
    downloadRestriction(item) ||
    waveIssue(item) ||
    admissionIssue(item, now.value) ||
    item.cd_ready === false ||
    defaultBlocked(item) ||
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
    if (err instanceof ApiError && err.code === 'protected_target')
      protectedChannels.value.add(item.target)
    if (err instanceof ApiError && err.code === 'batch_stale') staleAdmissions.value.add(item.id)
    if (err instanceof ApiError && [403, 404, 409].includes(err.status)) await list.load()
    if (active === generation && !error.value) error.value = explain(err)
  } finally {
    if (active === generation) downloading.value = ''
  }
}
async function save() {
  syncWindow()
  if (!ready.value) return
  const active = generation
  const item = selected.value
  const url = path.value + '/releases'
  busy.value = true
  formError.value = ''
  try {
    let result: Release
    if (!item) {
      const input = {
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
        approval_timeout_minutes: timeoutMinutes.value,
        ...windowFields.value,
        reason: comment.value.trim(),
      }
      if (props.serviceEditor) {
        const line = chosen.value
        if (line && environmentId.value)
          emit('service', {
            cdName: line.name,
            environmentName: destination.value?.name ?? line.environment_name,
            input: {
              ...input,
              cd_id: line.id,
              environment_id: environmentId.value,
              cd_version: line.version,
              environment_version: destination.value?.version ?? line.environment_version,
              approval_timeout_minutes: timeoutMinutes.value ?? undefined,
            },
          })
        return
      }
      result = await submit<Release>(url, input)
    } else if (modal.value === 'withdraw') {
      result = await submit<Release>(url + '/' + item.id + '/withdraw', {
        reason: comment.value.trim(),
      })
    } else {
      result = await submit<Release>(url + '/' + item.id + '/review', {
        decision: decision.value,
        note: comment.value.trim(),
        ...(decision.value === 'approved' ? confirmStrategy(item.target, item) : {}),
      })
    }
    if (active !== generation) return
    notice.value = result
    if (item) refreshNotices()
    close()
    if (!item) list.reset()
    await list.load()
  } catch (err) {
    if (active !== generation) return
    if (!item && err instanceof ApiError && err.code === 'cd_request_forbidden') {
      denyCurrentRequest(err)
    } else if (err instanceof ApiError && err.code === 'protected_target') {
      protectedChannels.value.add(item?.target ?? target.value)
      decision.value = undefined
    } else if (err instanceof ApiError && err.code === 'promotion_required') {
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
    } else if (err instanceof ApiError && err.code === 'release_busy') {
      formError.value = explain(err)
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
      refreshNotices()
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
  closedRequest.value = ''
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
  staleAdmissions.value.clear()
  protectedChannels.value.clear()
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
    if (props.serviceEditor && canCreate.value && permits(props.project, 'release.view'))
      void openService()
    else if (canList.value) {
      void list.load()
      if (permits(props.project, 'release.view') || canCreate.value) void choices.load()
    }
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>

<template>
  <div v-if="!serviceEditor" class="bar">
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
  <section v-if="!canList && !serviceEditor" class="card empty">
    {{
      view === 'inbox'
        ? text('缺少发布审批权限。', 'Release approval permission is required.')
        : text('缺少查看发布申请的权限。', 'Permission to view release requests is required.')
    }}
  </section>
  <template v-else-if="canList">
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
      {{ unavailableMessage }}
    </p>
    <p v-if="closedRequest" role="alert">
      {{ text('申请', 'Request') }} #{{ closedRequest }}
      {{ text('已结束。', 'is closed.') }}
    </p>
    <p v-if="notice" role="status" class="success">
      {{ text('申请', 'Request') }} #{{ notice.id }} ·
      <template v-if="notice.status === 'pending' && voted(notice)">
        {{
          text(
            '已记录同意意见，等待其他审批人',
            'Your approval was recorded. Waiting for other reviewers',
          )
        }}
        · {{ approvalProgress(notice) }}
      </template>
      <template v-else>{{
        notice.status === 'pending' ? text('已提交', 'Submitted') : outcome(notice.status)
      }}</template>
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
            <small v-if="item.release_plan_id">
              <RouterLink :to="path + '/release_plans?q=%23' + item.release_plan_id"
                >{{ waveTitle(item.wave || 1) }} · {{ item.release_plan_name }}</RouterLink
              >
            </small>
            <small v-if="item.approval_mode && item.approval_mode !== 'project'">{{
              approvalProgress(item)
            }}</small>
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
                item.withdraw_reason,
              ]
                .filter(Boolean)
                .join('\n')
            "
          />
          <div class="timestamps">
            <time :datetime="item.created_at">{{ date(item.created_at) }}</time>
            <small v-if="item.approval_deadline && item.status === 'pending'">
              {{ text('审批截止', 'Due') }}
              <time :datetime="item.approval_deadline">{{ date(item.approval_deadline) }}</time>
            </small>
            <DeploymentWindow :item :now :zone compact />
          </div>
          <div class="actions">
            <button
              v-if="canReview(item) || canWithdraw(item)"
              :disabled="stale || loading"
              class="text"
              :aria-describedby="'request-' + item.id"
              @click="open(item)"
            >
              {{ canWithdraw(item) ? text('撤回', 'Withdraw') : text('审核', 'Review') }}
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
          <template v-if="item.release_plan_id">
            <dt>{{ text('发布计划', 'Release plan') }}</dt>
            <dd>
              <RouterLink :to="path + '/release_plans?q=%23' + item.release_plan_id"
                >#{{ item.release_plan_id }} · {{ item.release_plan_name }} ·
                {{ waveTitle(item.wave || 1) }}</RouterLink
              >
              <small>{{
                waveIssue(item) ||
                text(
                  '批次已放行，仍须满足部署权限和窗口要求。',
                  'Wave unlocked. Permissions and deployment windows still apply.',
                )
              }}</small>
            </dd>
          </template>
          <dt>{{ text('发布流水线', 'CD pipeline') }}</dt>
          <dd>
            {{ stamp(item) }}
            <PublisherSummary :policy="item" />
            <DeploymentWindow :item :now :zone />
            <small
              v-if="
                defaultBlocked(item) && (item.status === 'pending' || item.status === 'approved')
              "
              class="danger"
            >
              {{ translateError(protectedTarget) }}
            </small>
          </dd>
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
          <template v-if="item.approval_mode || item.reviews?.length">
            <dt>{{ text('审批方式', 'Approval policy') }}</dt>
            <dd>
              <ApprovalSummary :policy="item" />
              <small
                v-if="
                  approver &&
                  item.status === 'pending' &&
                  item.created_by !== me.id &&
                  !canReview(item)
                "
              >
                {{ reviewReason(item) }}
              </small>
            </dd>
          </template>
          <template v-if="item.approval_deadline">
            <dt>{{ text('审批截止', 'Approval deadline') }}</dt>
            <dd>{{ date(item.approval_deadline) }}</dd>
          </template>
          <template v-if="item.status === 'withdrawn'">
            <dt>{{ text('撤回时间', 'Withdrawn at') }}</dt>
            <dd>{{ date(item.closed_at) }}</dd>
            <dt>{{ text('撤回理由', 'Withdrawal reason') }}</dt>
            <dd>{{ item.withdraw_reason }}</dd>
          </template>
          <template v-else-if="item.status === 'expired'">
            <dt>{{ text('申请结果', 'Outcome') }}</dt>
            <dd>
              {{ text('审批超时，需重新申请。', 'Approval timed out. Submit a new request.') }}
            </dd>
          </template>
          <template
            v-else-if="
              !item.reviews?.length && (item.status === 'approved' || item.status === 'rejected')
            "
          >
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
              !defaultBlocked(item) &&
              item.check_status === 'passed' &&
              (permits(project, 'release.download') || item.publishers?.length)
            "
          >
            <dt>{{ text('预发布制品', 'Staging ZIP') }}</dt>
            <dd>
              <button
                v-if="!downloadRestriction(item)"
                type="button"
                :disabled="!!downloading || stale || !!downloadIssue"
                :aria-describedby="downloadIssue ? 'download-help' : undefined"
                @click="download(item)"
              >
                {{
                  downloading === item.id ? text('正在下载…', 'Downloading…') : t('runs.download')
                }}
              </button>
              <small v-if="downloadIssue" id="download-help" role="status">
                {{ downloadIssue }}
              </small>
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
    :class="{
      'helm-dialog': (modal === 'review' && selected?.rollout_strategy === 'helm') || requestHelm,
    }"
    :title="
      selected
        ? (modal === 'withdraw'
            ? text('撤回申请', 'Withdraw request')
            : text('审核申请', 'Review request')) +
          ' #' +
          selected.id
        : serviceEditor
          ? serviceEditor.original
            ? text('编辑服务', 'Edit service')
            : text('添加服务', 'Add service')
          : text('新建发布申请', 'New request')
    "
    :busy
    :error="formError"
    @close="serviceEditor ? emit('cancel') : close()"
  >
    <p v-if="serviceEditor && restoring" role="status">{{ t('runs.loading') }}</p>
    <p
      v-else-if="serviceEditor && (choices.error.value || (!readyLines.length && !denied))"
      role="alert"
      class="error"
    >
      {{
        choices.error.value
          ? translateError(choices.error.value)
          : availableLines.length
            ? text(
                '没有其他具备申请权限的 CD，请联系项目维护者。',
                'You cannot request a release for any remaining CD pipeline. Contact a project maintainer.',
              )
            : text(
                '没有其他可用的 CD，请先为不同环境启用不同的命名 CD。',
                'No other CD pipelines available. Enable separate named pipelines for distinct destinations.',
              )
      }}
      <button type="button" @click="openService">{{ t('shell.retry') }}</button>
    </p>
    <form v-else @submit.prevent="save">
      <fieldset :disabled="busy">
        <strong>{{ project.name }} · {{ project.slug }}</strong>
        <button
          v-if="deadlineCheck === 'failed'"
          class="retry-deadline"
          type="button"
          @click="verifyDeadline"
        >
          {{ text('重新核验审批状态', 'Check request status again') }}
        </button>
        <small v-else-if="deadlineCheck === 'checking'" role="status">
          {{ text('正在核验审批状态…', 'Checking request status…') }}
        </small>
        <span v-if="selected?.approval_deadline">
          {{ text('审批截止', 'Approval deadline') }} ·
          {{ date(selected.approval_deadline) }}
        </span>
        <strong v-if="selected?.release_plan_id"
          >{{ text('发布计划', 'Release plan') }} #{{ selected.release_plan_id }} ·
          {{ selected.release_plan_name }} · {{ waveTitle(selected.wave || 1) }}</strong
        >
        <PublisherSummary v-if="selected" :policy="selected" />
        <DeploymentWindow v-if="selected" :item="selected" :now :zone />
        <template v-if="selected && modal === 'withdraw'">
          <span>CD · {{ stamp(selected) }} · {{ environment(selected.target) }}</span>
          <span v-if="selected.run_id">{{ text('构建', 'Build') }} #{{ selected.run_id }}</span>
          <code v-else>{{ selected.image }}</code>
          <p>{{ text('申请理由', 'Reason') }} · {{ selected.reason }}</p>
          <ApprovalSummary :policy="selected" />
        </template>
        <template v-else-if="selected">
          <span v-if="selected.source === 'external'"
            >{{ text('外部镜像许可', 'External image permit') }} #{{ selected.permit_id }} ·
            {{ selected.permit_evidence }} · {{ text('到期', 'Expires') }}
            {{ date(selected.permit_expires_at || '') }}</span
          >
          <span v-else>CI · {{ ciStamp(selected) }}</span>
          <span>CD · {{ stamp(selected) }}</span>
          <p v-if="defaultBlocked(selected)" role="alert" class="error">
            {{ translateError(protectedTarget) }}
            {{
              text(
                '此申请只能驳回或由申请人撤回。',
                'Reject this request or ask the requester to withdraw it.',
              )
            }}
          </p>
          <p v-else-if="selected.cd_ready === false" role="alert" class="error">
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
          <ApprovalSummary :policy="selected" />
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
          <p v-if="lostReviewMembership(selected)" role="alert" class="error">
            {{ reviewReason(selected) }}
          </p>
          <fieldset :disabled="lostReviewMembership(selected)">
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
              <option v-if="serviceEditor" disabled value="">
                {{ text('选择 CD 流水线', 'Choose a CD pipeline') }}
              </option>
              <option v-else value="default">{{ text('默认发布', 'Default release') }}</option>
              <option v-if="denied" disabled :value="cdId">
                {{ chosen?.name }} · {{ text('无申请权限', 'Cannot request') }}
              </option>
              <option v-for="line in readyLines" :value="line.id" :key="line.id">
                {{ line.name }} ·
                {{ line.destinations?.map((s) => s.name).join(' → ') || line.environment_name }}
              </option>
            </select>
          </label>
          <button v-if="denied" type="button" name="refresh_cd_access" @click="refreshAccess">
            <RefreshCw />{{ text('重新检查权限', 'Recheck access') }}
          </button>
        </template>
        <template v-if="!selected && !denied && (!serviceEditor || chosen)">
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
          <PublisherSummary :policy="destination" />
          <ApprovalSummary
            v-if="destination || !requestHint"
            :policy="destination"
            :requester="me.id"
          />
          <small v-if="requestHint" role="alert" class="error">{{ requestHint }}</small>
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
            <p v-if="!showImages && images.loading.value" role="status">
              {{ t('runs.loading') }}
            </p>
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
          <div class="approval-timeout">
            <label>
              {{ text('审批时限', 'Approval timeout') }}
              <select v-searchable name="approval_timeout" v-model="timeoutPreset">
                <option value="">
                  {{
                    limitDeployment
                      ? text('至窗口结束', 'Until window closes')
                      : text('不限时', 'No deadline')
                  }}
                </option>
                <option value="30">{{ text('30 分钟', '30 minutes') }}</option>
                <option value="60">{{ text('1 小时', '1 hour') }}</option>
                <option value="1440">{{ text('24 小时', '24 hours') }}</option>
                <option value="4320">{{ text('3 天', '3 days') }}</option>
                <option value="custom">{{ text('自定义', 'Custom') }}</option>
              </select>
            </label>
            <label v-if="timeoutPreset === 'custom'">
              {{ text('分钟', 'Minutes') }}
              <input
                name="approval_timeout_minutes"
                required
                type="text"
                inputmode="numeric"
                placeholder="1–43200"
                v-model="timeoutCustom"
                :aria-invalid="timeoutMinutes === null"
                aria-describedby="timeout-help"
              />
            </label>
          </div>
          <small
            v-if="timeoutPreset"
            id="timeout-help"
            :class="{ danger: timeoutMinutes === null }"
          >
            {{
              timeoutMinutes === null
                ? text(
                    '请输入 1 至 43200 的整数分钟。',
                    'Enter a whole number of minutes between 1 and 43,200.',
                  )
                : text(
                    '提交后开始计时，超时未审批的申请将自动过期。',
                    'The timeout starts at submission. Pending requests expire when it ends.',
                  )
            }}
          </small>
          <label class="deployment-toggle">
            <input type="checkbox" name="deployment_window" v-model="limitDeployment" />
            {{ text('限制部署窗口', 'Set a deployment window') }}
          </label>
          <div v-if="limitDeployment" class="deployment-times">
            <small id="window-zone">{{ text('本地时间', 'Local time') }} · {{ zone }}</small>
            <label>
              {{ text('开始时间', 'Start') }}{{ deployFrom ? ' · ' + utcOffset(deployFrom) : '' }}
              <input
                type="datetime-local"
                name="deploy_from"
                v-model="deployFrom"
                required
                step="1"
                aria-describedby="window-zone window-help"
                :aria-invalid="!!windowIssue"
              />
            </label>
            <label>
              {{ text('结束时间（不含）', 'End (exclusive)')
              }}{{ deployUntil ? ' · ' + utcOffset(deployUntil) : '' }}
              <input
                type="datetime-local"
                name="deploy_until"
                v-model="deployUntil"
                required
                step="1"
                aria-describedby="window-zone window-help"
                :aria-invalid="!!windowIssue"
              />
            </label>
            <small v-if="windowIssue" id="window-help" role="alert" class="danger">{{
              windowIssue
            }}</small>
            <small v-else id="window-help">
              {{
                text(
                  '窗口最长 720 小时。可提前审批，最晚在窗口结束时截止。仅限窗口内领取预发布制品或开始生产部署，不会自动执行。',
                  'Up to 720 hours. You can approve early. Reviews end when the window closes or earlier. Fetch staging artifacts or start production deployments manually within the window.',
                )
              }}
            </small>
          </div>
        </template>
        <label
          >{{
            modal === 'withdraw'
              ? text('撤回理由', 'Withdrawal reason')
              : selected
                ? text('审批意见', 'Review note')
                : text('申请理由', 'Reason')
          }}
          <textarea
            :name="modal === 'review' ? 'note' : 'reason'"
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
        <small v-if="modal === 'withdraw'">{{
          text(
            '撤回后这条申请将关闭。如需发布，请重新申请。',
            'Withdrawal closes this request. Submit a new one to release later.',
          )
        }}</small>
        <small v-else-if="!limitDeployment">{{ disclaimer }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="serviceEditor ? emit('cancel') : close()">
          {{ t('workspace.cancel') }}
        </button>
        <button
          :class="decision === 'rejected' || modal === 'withdraw' ? 'destructive' : 'primary'"
          :disabled="!ready"
        >
          {{
            !selected
              ? serviceEditor
                ? text('保存到计划', 'Save to plan')
                : text('提交申请', 'Submit request')
              : modal === 'withdraw'
                ? text('确认撤回', 'Confirm withdrawal')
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
  --columns: minmax(90px, 1fr) 1.3fr 0.6fr 1.8fr 1.5fr 66px;
}
.release-list:has([aria-describedby]:first-child:not(:last-child)) {
  --columns: minmax(90px, 1fr) 1.25fr 0.6fr 1.4fr 1.7fr var(--action-width, 98px);
}
.release-list:lang(en) {
  --action-width: 152px;
}
.timestamps {
  display: grid;
  min-width: 0;
}
.deployment-toggle {
  display: flex;
  align-items: center;
}
.deployment-times {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 230px), 1fr));
  gap: 8px;
  min-width: 0;
}
.deployment-times small {
  grid-column: 1/-1;
  overflow-wrap: anywhere;
}
.deployment-times label {
  min-width: 0;
}
#download-help {
  display: block;
  margin-top: 4px;
}
.approval-timeout {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: minmax(0, 1fr);
  gap: 12px;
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
  .timestamps {
    justify-self: end;
    text-align: end;
  }
  .record .actions {
    grid-column: 1/-1;
  }
}
article dl {
  grid-template-columns: minmax(80px, 128px) minmax(0, 1fr);
  align-items: start;
}
dd,
code,
fieldset > :is(span, p, strong) {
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
