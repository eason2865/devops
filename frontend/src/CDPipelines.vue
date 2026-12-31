<script lang="ts">
import type { HelmConfig, RolloutStrategy } from './rollout'
import type { ApprovalPolicy } from './approval'
import type { PublisherPolicy } from './publishers'

export interface Destination extends ApprovalPolicy, PublisherPolicy {
  id: string
  name: string
  version: string
  target: 'staging' | 'production'
}
export interface CDPipeline {
  can_edit?: boolean
  edit_restricted?: boolean
  can_request?: boolean
  request_restricted?: boolean
  rollout_strategy?: RolloutStrategy
  helm?: HelmConfig
  delivery_mode?: 'site' | 'stack' | 'image' | 'unsupported'
  destinations?: Destination[]
  id: string
  name: string
  version: string
  enabled: boolean
  environment_id: string
  environment_name: string
  environment_version: string
  target: 'staging' | 'production'
  ready: boolean
}
export interface DeliverySnapshot {
  rollout_strategy?: RolloutStrategy
  helm?: HelmConfig
  cd_path?: Destination[]
  source?: 'build' | 'external'
  permit_id?: string
  permit_evidence?: string
  permit_expires_at?: string
  pipeline_id?: string
  pipeline_name?: string
  pipeline_version?: string
  cd_id: string
  cd_name: string
  cd_version: string
  environment_id: string
  environment_name: string
  environment_version: string
}
</script>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  ArrowUp,
  ArrowDown,
  Trash2,
  CirclePower,
  ClipboardList,
  Copy,
  History,
  LockKeyhole,
  Shield,
  Pencil,
  Plus,
  RefreshCw,
  Rocket,
  Search,
} from '@lucide/vue'
import { ApiError, explain, mutation, permits, type Project } from './api'
import { actionErrors } from './errorMessages'
import { useSearchQuery } from './useSearchQuery'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'
import { usePages } from './usePages'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { approvalLabel } from './approval'
import { helmDraft, helmSummary, rolloutLabel, validHelm } from './rollout'
import HelmFields from './HelmFields.vue'
import PipelineStart, { type PipelinePreset } from './PipelineStart.vue'
import PipelineAccess from './PipelineAccess.vue'
import Modal from './Modal.vue'
import AdminList from './AdminList.vue'
import CellText from './CellText.vue'

interface Environment extends ApprovalPolicy, PublisherPolicy {
  delivery_mode?: CDPipeline['delivery_mode']
  id: string
  name: string
  enabled: boolean
  target: 'staging' | 'production'
}
defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project }>()
const path = computed(() => '/projects/' + props.project.id)
const canEdit = computed(
  () => permits(props.project, 'pipeline.edit') && permits(props.project, 'release.view'),
)
const canManageAccess = computed(
  () => permits(props.project, 'project.manage') && permits(props.project, 'release.view'),
)
const lists = [
  { action: 'cd_edit', flag: 'edit_restricted', title: '编辑权限|Edit access', name: '编辑|Edit' },
  {
    action: 'cd_request',
    flag: 'request_restricted',
    title: '申请权限|Request access',
    name: '申请|Request',
  },
] as const
const access = ref<{ pipeline: CDPipeline; action: (typeof lists)[number]['action'] }>()
const mayEdit = (item: CDPipeline) => canEdit.value && item.can_edit !== false
function accessSaved() {
  saved.value =
    access.value?.action === 'cd_edit'
      ? '已更新编辑权限。|Edit access updated.'
      : '已更新申请权限。|Request access updated.'
  access.value = undefined
  void lines.load('poll')
}
watch(canManageAccess, (allowed) => {
  if (!allowed) access.value = undefined
})
const lines = usePages<CDPipeline>(() => path.value + '/cd_pipelines')
const targets = usePages<Environment>(() => path.value + '/environments')
const { items, loading, error } = lines
const search = useSearchQuery()
const status = ref('')
function clearFilters() {
  search.value = ''
  status.value = ''
}
function state(item: CDPipeline) {
  return item.ready ? 'ready' : item.enabled ? 'blocked' : 'disabled'
}
const filtered = computed(() =>
  items.value.filter(
    (item) =>
      (!status.value || status.value === state(item)) &&
      [
        item.name,
        itinerary(item),
        item.target,
        environment(item.target),
        '#' + item.id,
        item.target === 'production' ? rolloutLabel(item.rollout_strategy) : '',
        item.helm?.release ?? '',
        item.helm?.chart ?? '',
      ].some((s) => s.toLowerCase().includes(search.value.trim().toLowerCase())),
  ),
)
const { pageRows, pageNumber, pageCount } = useLocalPages(
  () => filtered.value,
  [path, search, status],
)
function itinerary(item: CDPipeline) {
  return item.destinations?.map((e) => e.name).join(' → ') || item.environment_name
}
const starting = ref(false)
const draft = ref<{ name: string; enabled: boolean }>()
const strategy = ref<RolloutStrategy>()
const helm = ref(helmDraft())
type Step = { key: number; id: string; target?: Environment['target'] }
const steps = ref<Step[]>([])
let serial = 0
function stage(id = '', target?: Step['target']): Step {
  return { key: ++serial, id, target }
}
function kindOf(step: Step) {
  return targets.items.value.find((e) => e.id === step.id)?.target ?? step.target
}
const production = computed(() => {
  const last = steps.value.at(-1)
  return !!last?.id && kindOf(last) === 'production'
})
const useHelm = computed(() => production.value && strategy.value === 'helm')
function available(i: number) {
  const entry = steps.value[i]
  return targets.items.value.filter(
    (e) =>
      e.id === entry.id ||
      (e.enabled &&
        e.delivery_mode !== 'unsupported' &&
        !(entry.target && entry.target !== e.target) &&
        (e.target !== 'production' || i === steps.value.length - 1) &&
        !steps.value.some((s) => s.id === e.id)),
  )
}
function addStage() {
  const last = steps.value.at(-1)
  const index = steps.value.length - (last && kindOf(last) === 'production' ? 1 : 0)
  steps.value.splice(index, 0, stage())
}
function movable(i: number, move: number) {
  const here = steps.value[i],
    there = steps.value[i + move]
  return !!there && kindOf(here) !== 'production' && kindOf(there) !== 'production'
}
function shift(i: number, move: number) {
  if (movable(i, move)) steps.value.splice(i + move, 0, steps.value.splice(i, 1)[0])
}
function start(preset: PipelinePreset) {
  starting.value = false
  edit()
  steps.value =
    preset.id === 'promote'
      ? [stage('', 'staging'), stage('', 'production')]
      : [stage('', preset.target)]
}
const original = ref<CDPipeline>()
const busy = ref(false)
const formError = ref('')
const saved = ref('')
const revoked = ref(false)
async function refreshAccess() {
  const current = original.value
  if (!current) return
  await lines.load('poll')
  if (current !== original.value) return
  const row = items.value.find((item) => item.id === current.id)
  if (error.value) formError.value = error.value
  else if (!row || row.version !== current.version)
    formError.value = label(
      '流水线已更新，请关闭后重新编辑。|The pipeline changed. Close and edit again.',
    )
  else if (mayEdit(row)) {
    revoked.value = false
    formError.value = ''
  } else formError.value = actionErrors.cd_edit_forbidden
}
let generation = 0
let submit = mutation()
const enabledTargets = computed(() =>
  targets.items.value.filter((x) => x.enabled && x.delivery_mode !== 'unsupported'),
)
function modeName(mode: CDPipeline['delivery_mode']) {
  switch (mode) {
    case 'unsupported':
      return label('目标不兼容|Incompatible target')
    case 'site':
      return label('站点制品|Site archive')
    case 'stack':
      return label('DevOps 服务制品|DevOps stack')
    case 'image':
      return label('生产镜像|Production image')
    default:
      return ''
  }
}
const incompatibility = computed(() => {
  const modes = new Set(
    steps.value.map((step) => targets.items.value.find((e) => e.id === step.id)?.delivery_mode),
  )
  if (modes.has('unsupported'))
    return label(
      '生产通道仅支持 Kubernetes，请更换目标环境或停用原流水线。|Production requires Kubernetes. Change the destination or disable the old pipeline.',
    )
  if (modes.has('site') && modes.has('stack'))
    return label(
      '站点制品和 DevOps 服务制品无法使用同一构建，请调整非生产环境。|Site and DevOps stack deployments need different builds. Choose compatible non-production environments.',
    )
  return ''
})
const { error: choicesError, loading: waiting } = targets
const valid = computed(() => {
  const d = draft.value
  return (
    !!d &&
    !!d.name.trim() &&
    !incompatibility.value &&
    (!production.value || !!strategy.value) &&
    (!useHelm.value || validHelm(helm.value)) &&
    !!steps.value.length &&
    steps.value.every(
      (step, index) =>
        !!step.id &&
        (!d.enabled || enabledTargets.value.some((x) => x.id === step.id)) &&
        (index === steps.value.length - 1 || kindOf(step) !== 'production'),
    )
  )
})
function environment(kind: string) {
  return kind === 'production' ? label('生产|Production') : label('非生产|Non-production')
}
function close() {
  starting.value = false
  revoked.value = false
  steps.value = []
  draft.value = undefined
  original.value = undefined
  formError.value = ''
  targets.reset()
}
function reset() {
  generation++
  close()
  busy.value = false
  lines.reset()
  access.value = undefined
  saved.value = ''
  submit = mutation()
}
function edit(item?: CDPipeline, copy = false) {
  if (!canEdit.value || (item && !copy && !mayEdit(item))) return
  original.value = copy ? undefined : item
  // Older API replicas omit this field even for a rolling production pipeline.
  strategy.value = item?.target === 'production' ? item.rollout_strategy : 'canary'
  helm.value = helmDraft(item?.helm)
  saved.value = ''
  const suffix = copy ? label(' 副本| copy') : ''
  draft.value = {
    name: [...(item?.name ?? '')].slice(0, 64 - suffix.length).join('') + suffix,
    enabled: item?.enabled ?? true,
  }
  if (item)
    steps.value = item.destinations?.length
      ? item.destinations.map((e) => stage(e.id))
      : [stage(item.environment_id)]
  void targets.load()
}
async function save(toggle?: CDPipeline) {
  const d = toggle
    ? {
        name: toggle.name,
        environment_id: toggle.environment_id,
        enabled: !toggle.enabled,
      }
    : draft.value && {
        ...draft.value,
        environment_id: steps.value.at(-1)?.id,
        ...(production.value ? { rollout_strategy: strategy.value } : {}),
        ...(useHelm.value ? { helm: helm.value } : {}),
        ...(steps.value.length > 1 || (original.value?.destinations?.length || 0) > 1
          ? { prerequisite_ids: steps.value.slice(0, -1).map((s) => s.id) }
          : {}),
      }
  if (!d || busy.value || !canEdit.value || (!toggle && !valid.value)) return
  const editing = toggle ?? original.value
  if (revoked.value || (editing && !mayEdit(editing))) return
  const current = generation
  busy.value = true
  formError.value = ''
  saved.value = ''
  try {
    await submit(
      path.value + '/cd_pipelines' + (editing ? '/' + editing.id : ''),
      { ...d, name: d.name.trim(), ...(editing ? { version: editing.version } : {}) },
      editing ? 'PATCH' : 'POST',
    )
    if (current !== generation) return
    close()
    saved.value = '发布流水线已保存。|CD pipeline saved.'
    await lines.load()
  } catch (e) {
    if (current !== generation) return
    if (e instanceof ApiError && e.code === 'cd_edit_forbidden') {
      if (!toggle) {
        revoked.value = true
        formError.value = explain(e)
      }
      await lines.load('poll')
      if (toggle && current === generation && !error.value) error.value = explain(e)
      return
    }
    const message =
      e instanceof ApiError && e.code === 'cd_name_taken'
        ? label('名称已存在，请更换名称。|Choose another name.')
        : e instanceof ApiError && e.code === 'cd_limit'
          ? label('每项目最多 64 条发布流水线。|A project can have up to 64 CD pipelines.')
          : e instanceof ApiError && e.code === 'unsupported_deployment'
            ? label(
                '目标或制品不兼容，请检查各阶段环境。|Incompatible target or artifact. Check the environments in this pipeline.',
              )
            : e instanceof ApiError && e.status === 409
              ? label(
                  '配置已变化或不可用，请重新选择。|The configuration changed or is unavailable. Review your selection.',
                )
              : explain(e)
    if (toggle) {
      error.value = message
      return
    }
    formError.value = message
  } finally {
    if (current === generation) busy.value = false
  }
}
watch(
  [path, canEdit],
  () => {
    reset()
    void lines.load()
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>
<template>
  <div class="bar">
    <div>
      <h2>{{ label('CD 流水线|CD pipelines') }}</h2>
    </div>
    <div class="actions">
      <button :disabled="loading || busy" :aria-label="t('runs.refresh')" @click="lines.load()">
        <RefreshCw />
      </button>
      <button v-if="canEdit" :disabled="busy" class="primary" @click="starting = true">
        <Plus />{{ label('新建 CD 流水线|New CD pipeline') }}
      </button>
    </div>
  </div>
  <div class="cd-filters" v-if="items.length">
    <label class="search">
      <Search /><input
        type="search"
        maxlength="100"
        :aria-label="label('搜索流水线或环境|Search pipeline or environment')"
        :placeholder="label('搜索流水线或环境|Search pipeline or environment')"
        v-model="search"
      />
    </label>
    <select v-searchable v-model="status" :aria-label="label('状态|Status')">
      <option value="">{{ label('全部状态|All statuses') }}</option>
      <option value="ready">{{ label('已启用|Enabled') }}</option>
      <option value="blocked">{{ label('环境不可用|Destination unavailable') }}</option>
      <option value="disabled">{{ label('已停用|Disabled') }}</option>
    </select>
  </div>
  <p v-if="saved" role="status" class="success">
    {{ label(saved) }}
  </p>
  <p v-if="error" role="alert" class="error">
    {{ translateError(error) }} <button @click="lines.load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-if="loading" role="status">{{ t('runs.loading') }}</p>
  <div v-else-if="!items.length && !error" class="card empty">
    <Rocket />
    <h2>{{ label('尚未配置命名 CD 流水线|No named CD pipelines') }}</h2>
    <p>
      {{
        label(
          '可直接申请默认发布，或先启用项目环境并创建 CD 流水线。|Use the default release or enable a project environment to create a CD pipeline.',
        )
      }}
    </p>
  </div>
  <div v-else-if="items.length && !filtered.length" class="card empty">
    {{ label('没有匹配的流水线|No matching pipelines') }}
    <button class="text" @click="clearFilters">
      {{ label('清除筛选|Clear filters') }}
    </button>
  </div>
  <AdminList
    v-else-if="items.length"
    class="cd-list"
    title="CD 流水线|CD pipelines"
    :columns="['名称|Name', '目标环境|Destination', '状态|Status', '权限|Access', '操作|Actions']"
  >
    <article v-for="item in pageRows" :key="item.id" role="row">
      <div role="cell" class="name">
        <CellText :text="item.name" /><small>#{{ item.id }} · v{{ item.version }}</small>
      </div>
      <div role="cell" class="target">
        <CellText
          :text="itinerary(item)"
          :detail="
            item.rollout_strategy === 'helm'
              ? itinerary(item) + '\n' + helmSummary(item.helm)
              : undefined
          "
        /><small
          ><template v-if="(item.destinations?.length ?? 0) > 1"
            >{{ item.destinations?.length }} {{ label('个阶段|stages') }} · </template
          >{{ environment(item.target) }} · v{{ item.environment_version
          }}<template v-if="item.target === 'production' && item.delivery_mode !== 'unsupported'">
            · {{ rolloutLabel(item.rollout_strategy) }}</template
          ><template v-else-if="item.delivery_mode">
            · {{ modeName(item.delivery_mode) }}</template
          ></small
        >
      </div>
      <span role="cell" class="state"
        ><span
          class="badge"
          :class="item.ready ? 'succeeded' : item.enabled ? 'failed' : 'canceled'"
          >{{
            item.ready
              ? label('已启用|Enabled')
              : item.enabled
                ? label('环境不可用|Destination unavailable')
                : label('已停用|Disabled')
          }}</span
        ></span
      >
      <div role="cell" class="access">
        <template v-if="canManageAccess">
          <button
            v-for="list in lists"
            :key="list.action"
            class="text"
            :name="list.action + '_access'"
            :aria-label="label(list.title) + ' ' + item.name"
            :title="
              label(list.title) +
              ' · ' +
              label(
                item[list.flag]
                  ? '仅限指定成员|Selected members only'
                  : '按项目权限|Project permissions',
              )
            "
            :disabled="busy"
            @click="access = { pipeline: item, action: list.action }"
          >
            <LockKeyhole v-if="item[list.flag]" />
            <Shield v-else />
            {{ label(list.name) }}
          </button>
        </template>
        <template v-else>
          <small v-if="item.edit_restricted">{{
            label(
              canEdit && !mayEdit(item) ? '无编辑权限|Cannot edit' : '编辑受限|Restricted edits',
            )
          }}</small>
          <small v-if="item.request_restricted">{{
            label(
              permits(project, 'release.create') && item.can_request === false
                ? '无申请权限|Cannot request'
                : '申请受限|Restricted requests',
            )
          }}</small>
          <small v-if="!item.edit_restricted && !item.request_restricted">{{
            label('按项目权限|Project permissions')
          }}</small>
        </template>
      </div>
      <div role="cell" class="actions">
        <RouterLink
          v-if="permits(project, 'release.view')"
          :to="{ path: path + '/releases', query: { cd_id: item.id } }"
          :aria-label="label('发布申请|Release requests') + ' ' + item.name"
          :title="label('发布申请|Release requests')"
          ><ClipboardList /><span>{{ label('发布申请|Requests') }}</span></RouterLink
        >
        <RouterLink
          v-if="permits(project, 'deployments.view')"
          :to="{ path: path + '/deployments', query: { cd_id: item.id } }"
          :aria-label="label('部署记录|Deployments') + ' ' + item.name"
          :title="label('部署记录|Deployments')"
          ><History /><span>{{ label('记录|History') }}</span></RouterLink
        >
        <button
          v-if="mayEdit(item)"
          class="text"
          :disabled="busy"
          :aria-label="label('编辑|Edit') + ' ' + item.name"
          :title="label('编辑|Edit')"
          @click="edit(item)"
        >
          <Pencil />
        </button>
        <button
          v-if="canEdit"
          class="text"
          :disabled="busy"
          :aria-label="label('复制|Copy') + ' ' + item.name"
          :title="label('复制|Copy')"
          @click="edit(item, true)"
        >
          <Copy />
        </button>
        <button
          v-if="mayEdit(item) && (item.enabled || item.delivery_mode !== 'unsupported')"
          class="text"
          :disabled="busy"
          :aria-label="
            (item.enabled ? label('停用|Disable') : label('启用|Enable')) + ' ' + item.name
          "
          :title="item.enabled ? label('停用|Disable') : label('启用|Enable')"
          @click="save(item)"
        >
          <CirclePower />
        </button>
      </div>
    </article>
  </AdminList>
  <ListPager v-model="pageNumber" :pages="pageCount" :disabled="loading || busy" />
  <PipelineAccess
    v-if="access && canManageAccess"
    :project-id="project.id"
    :pipeline="access.pipeline"
    :action="access.action"
    @close="access = undefined"
    @saved="accessSaved"
  />
  <PipelineStart v-if="starting" @close="starting = false" @choose="start" />
  <Modal
    v-if="draft"
    :class="{ 'helm-editor': useHelm }"
    :busy
    :error="formError"
    :title="
      original ? label('编辑 CD 流水线|Edit CD pipeline') : label('新建 CD 流水线|New CD pipeline')
    "
    @close="close"
  >
    <form @submit.prevent="save()">
      <button
        v-if="revoked"
        type="button"
        name="refresh_cd_access"
        :disabled="loading || busy"
        @click="refreshAccess"
      >
        <RefreshCw />{{ label('重新检查权限|Recheck access') }}
      </button>
      <p v-if="choicesError" class="error" role="alert">
        {{ translateError(choicesError) }}
        <button type="button" @click="targets.load()">{{ t('shell.retry') }}</button>
      </p>
      <p v-else-if="waiting" role="status">{{ t('runs.loading') }}</p>
      <fieldset v-else :disabled="busy || revoked">
        <small v-if="!original">{{
          label(
            '新流水线沿用项目权限，复制时不继承编辑和申请名单。|New pipelines use project permissions. Editor and requester lists are not copied.',
          )
        }}</small>
        <label
          >{{ label('流水线名称|Pipeline name')
          }}<input required maxlength="64" name="name" v-model="draft.name"
        /></label>
        <div class="stage-bar">
          <strong>{{ label('发布阶段|Deployment stages') }}</strong>
          <button v-if="steps.length < 100" class="text" type="button" @click="addStage">
            <Plus />{{ label('添加阶段|Add stage') }}
          </button>
        </div>
        <ol class="cd-path">
          <li v-for="(step, i) in steps" :key="step.key">
            <span>{{ i + 1 }}</span>
            <label>
              <select
                v-searchable
                v-model="step.id"
                :aria-label="label('阶段|Stage') + ' ' + (i + 1)"
                :name="i === steps.length - 1 ? 'environment_id' : 'prerequisite_' + i"
                required
              >
                <option value="" disabled>
                  {{
                    step.target === 'production'
                      ? label('选择生产环境|Select production')
                      : step.target === 'staging' || i < steps.length - 1
                        ? label('选择非生产环境|Select non-production')
                        : label('选择已启用的环境|Select an enabled environment')
                  }}
                </option>
                <option v-for="e in available(i)" :key="e.id" :value="e.id">
                  {{ e.name }} · {{ environment(e.target)
                  }}<template v-if="e.delivery_mode"> · {{ modeName(e.delivery_mode) }}</template
                  ><template v-if="e.approval_mode && e.approval_mode !== 'project'">
                    · {{ approvalLabel(e.approval_mode) }}</template
                  ><template v-if="e.publishers?.length">
                    · {{ label('指定发布人|Designated publishers') }}
                    {{ e.publishers.length }}</template
                  >{{ e.enabled ? '' : label('（已停用）| (disabled)') }}
                </option>
              </select>
            </label>
            <div class="controls">
              <button
                v-if="movable(i, -1)"
                class="icon"
                type="button"
                :aria-label="label('上移|Move up') + ' ' + (i + 1)"
                @click="shift(i, -1)"
              >
                <ArrowUp />
              </button>
              <button
                v-if="movable(i, 1)"
                class="icon"
                type="button"
                :aria-label="label('下移|Move down') + ' ' + (i + 1)"
                @click="shift(i, 1)"
              >
                <ArrowDown />
              </button>
              <button
                v-if="steps.length > 1 || step.target"
                class="icon"
                type="button"
                :aria-label="label('移除阶段|Remove stage') + ' ' + (i + 1)"
                @click="steps.length > 1 ? steps.splice(i, 1) : (steps = [stage()])"
              >
                <Trash2 />
              </button>
            </div>
          </li>
        </ol>
        <small v-if="incompatibility" class="error" role="alert">{{ incompatibility }}</small>
        <small
          v-else-if="
            steps.some(
              (s, i) =>
                !available(i).length || (!!s.id && !enabledTargets.some((e) => e.id === s.id)),
            )
          "
        >
          {{ label('缺少可用的目标环境。|No matching environment is available.') }}
          <RouterLink :to="path + '/environments'">{{ label('环境配置|Environments') }}</RouterLink>
        </small>
        <small v-if="steps.length > 1">{{
          label(
            '同一构建逐级申请、审批和部署。生产环境只能放在最后。|Request, approve and deploy the same build at each stage. Production must come last.',
          )
        }}</small>
        <fieldset v-if="production && !incompatibility" class="strategy">
          <legend>{{ label('生产发布策略|Production rollout') }}</legend>
          <div>
            <label v-for="mode in ['canary', 'rolling', 'helm'] as const" :key="mode">
              <input
                type="radio"
                name="rollout_strategy"
                v-model="strategy"
                :value="mode"
                required
              />
              {{ rolloutLabel(mode) }}
            </label>
          </div>
          <small v-if="!strategy" role="status">{{
            label(
              '未获取到原发布策略。请关闭后刷新列表，或明确选择策略。|The original strategy is unavailable. Close and refresh the list or select a strategy.',
            )
          }}</small>
          <small v-else-if="!useHelm">{{
            strategy === 'rolling'
              ? label(
                  '在单个 Deployment 上逐批替换 Pod。|Replace pods gradually on a single Deployment.',
                )
              : label(
                  '先验证金丝雀 Deployment，再更新稳定版本。|Verify the canary Deployment before updating the stable one.',
                )
          }}</small>
        </fieldset>
        <HelmFields v-if="useHelm && !incompatibility" v-model="helm" />
        <label class="enable"
          ><input type="checkbox" name="enabled" v-model="draft.enabled" />{{
            label('启用此流水线|Enable this pipeline')
          }}</label
        >
        <small v-if="original">{{
          label(
            '保存将更新版本，旧版发布申请需重新提交。|Saving changes the version. Submit new requests for this pipeline.',
          )
        }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="close">
          {{ t('workspace.cancel') }}</button><button
          type="submit"
          class="primary"
          :disabled="busy || revoked || waiting || !!choicesError || !valid"
        >
          {{ t('workspace.save') }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.helm-editor {
  width: min(710px, 94vw);
}
.stage-bar,
.cd-path li,
.controls {
  display: flex;
  align-items: center;
}
.stage-bar {
  justify-content: space-between;
}
.cd-path {
  padding: 0;
  margin: 0;
  display: grid;
  gap: 10px;
  list-style: none;
}
.cd-path li {
  gap: 6px;
  min-width: 0;
}
.cd-path li > span {
  color: var(--link);
  font-weight: 600;
  min-width: 1.3em;
}
.cd-path label {
  min-width: 0;
  flex: 1;
}
.controls .icon {
  width: 30px;
  height: 34px;
  padding: 4px;
}
@media (max-width: 420px) {
  .cd-path li {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
  }
  .controls {
    grid-column: 2;
    justify-content: flex-end;
  }
}

.cd-list {
  --columns: minmax(0, 1fr) minmax(0, 1.3fr) minmax(84px, 0.75fr) minmax(148px, 0.85fr)
    minmax(162px, 1.6fr);
  --compact-columns: minmax(0, 1fr) auto;
  --compact-areas: 'name state' 'target target' 'access access' 'actions actions';
}
.access {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0 4px;
}
.state .badge {
  max-width: 100%;
  white-space: normal;
  overflow-wrap: anywhere;
}
small {
  display: block;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.strategy {
  gap: 6px;
}
.strategy > div {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 20px;
}
.strategy label,
.enable {
  display: flex;
  align-items: center;
  gap: 8px;
}
.enable input {
  width: auto;
}
.cd-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 14px;
}
.cd-filters .search {
  min-width: 0;
  width: min(100%, 320px);
}
.cd-filters select {
  max-width: 100%;
  width: auto;
}
.cd-list .name {
  font-weight: 600;
}
.cd-list .name small {
  font-weight: 400;
}
.cd-list .actions {
  flex-wrap: wrap;
  gap: 6px;
}
.actions a {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  color: var(--link);
  padding: 6px 3px;
}
.actions a svg {
  width: 16px;
  height: 16px;
}
@container admin-list (660px < width < 1040px) {
  .actions a span {
    display: none;
  }
  .actions a {
    padding: 6px;
  }
}
@container admin-list (max-width:660px) {
  .name {
    grid-area: name;
  }
  .target {
    grid-area: target;
  }
  .access {
    grid-area: access;
  }
  .state {
    grid-area: state;
    justify-self: end;
  }
  article .actions {
    grid-area: actions;
    gap: 0;
  }
}
</style>
