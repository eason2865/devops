<script setup lang="ts">
import { useListValue } from './useListState'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'

import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { Plus, Pencil, RefreshCw, Search, Server, Network, ChevronRight } from '@lucide/vue'
import { page, mutation, explain, permits, principalName, type Project, ApiError } from './api'
import { label } from './navigation'
import { locale, t, translateError } from './i18n'
import KubeContext from './KubeContext.vue'
import Modal from './Modal.vue'
import CellText from './CellText.vue'
import EnvironmentReceipt from './EnvironmentReceipt.vue'
import ResourceProbe from './ResourceProbe.vue'
import ApproverPicker from './ApproverPicker.vue'
import ApprovalSummary from './ApprovalSummary.vue'
import PublisherPicker from './PublisherPicker.vue'
import PublisherSummary from './PublisherSummary.vue'
import {
  publisherDraft,
  publisherDraftIssue,
  publisherFields,
  type PublisherPolicy,
} from './publishers'
import { approvalDraft, approvalDraftIssue, approvalFields } from './approvalDraft'
import { approvalLabel, type ApprovalPolicy } from './approval'
import {
  type ProbeResource,
  probeLabels,
  probeState,
  probeText,
  useProbeExpiry,
} from './resourceProbe'
defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; tool: string }>()
interface Entry extends ProbeResource, ApprovalPolicy, PublisherPolicy {
  name: string
  resource_id?: string
  resource_name?: string
  target?: string
  category?: string
  namespace: string
}
const env = props.tool === 'environments'
const kind = props.tool === 'clusters' ? 'kubernetes' : 'vm'
const title = computed(() =>
  label(
    env
      ? '环境配置|Environments'
      : kind === 'kubernetes'
        ? '集群管理|Clusters'
        : '虚拟机管理|Virtual machines',
  ),
)
const base = '/projects/' + props.project.id
const url = base + (env ? '/environments' : '/resources')
const writable = computed(() => permits(props.project, 'project.manage'))
const canObserve = computed(() => writable.value || permits(props.project, 'deployments.view'))
const hasProbes = computed(() => !env && canObserve.value)
const updateProbe = useProbeExpiry()
const createLabel = computed(() =>
  label(
    env ? '新建环境|New environment' : kind === 'vm' ? '登记虚拟机|Add VM' : '登记集群|Add cluster',
  ),
)
const entries = ref<Entry[]>([]),
  resources = ref<Entry[]>([]),
  draft = ref<Entry>()
const keyword = useListValue<string>('keyword', ''),
  state = useListValue<string>('state', ''),
  probeFilter = useListValue<string>('probe', ''),
  busy = ref(false),
  saving = ref(false),
  error = ref(''),
  issue = ref('')
const sealed = ref('')
const ready = ref(true)
const rotate = ref(false)
const replacement = ref('')
const submit = mutation()
const selected = computed(() => resources.value.find((e) => e.id === draft.value?.resource_id))
const productionHint =
  '生产通道仅支持 Kubernetes。VM 可用于非生产站点发布。|Production requires Kubernetes. VMs support non-production site deployments.'
const resourceOptions = computed(() =>
  resources.value.filter(
    (r) =>
      draft.value?.target !== 'production' ||
      r.kind === 'kubernetes' ||
      (draft.value.id && r.id === draft.value.resource_id),
  ),
)
watch(
  () => draft.value?.target,
  (target) => {
    const form = draft.value
    if (env && form && !form.id && target === 'production' && selected.value?.kind === 'vm') {
      form.resource_id = ''
      form.namespace = ''
    }
  },
)
const targetFilter = useListValue<string>('targetFilter', '')
const categoryFilter = useListValue<string>('categoryFilter', '')
const expanded = ref('')
const links = ref<Entry[]>([])
const presets: Record<string, string> = {
  development: '开发|Development',
  test: '测试|Test',
  integration: '集成|Integration',
  uat: '验收|UAT',
  staging: '预发布|Staging',
  production: '生产|Production',
}
const categoryOf = (e: Entry) => e.category || e.target || 'staging'
const isPreset = (key: string) => Object.hasOwn(presets, key)
const categoryName = (key: string) => (isPreset(key) ? label(presets[key]) : key)
const categories = computed(() => [
  ...new Set([...Object.keys(presets), ...links.value.map(categoryOf)]),
])
const categoryChoice = ref('')
const customCategory = ref('')
const chosenCategory = computed(() => categoryChoice.value || customCategory.value.trim())
const channel = (key: string) => (key === 'production' ? 'production' : 'staging')
function alignChannel() {
  if (draft.value && !draft.value.id && categoryChoice.value)
    draft.value.target = channel(categoryChoice.value)
}
function alignCategory() {
  const target = draft.value?.target
  if (target && categoryChoice.value && channel(categoryChoice.value) !== target)
    categoryChoice.value = target
}
const targetName = (e: Entry) =>
  label(
    e.target === 'production' ? '生产通道|Production channel' : '非生产通道|Non-production channel',
  )
const assigned = (e: Entry) => (env ? [e] : links.value.filter((x) => x.resource_id === e.id))
// Project runtime data is scoped to the console cluster. A namespace or
// context name alone cannot link those observations to a registered resource.
const activeResource = computed(() => {
  const row = entries.value.find((entry) => entry.id === expanded.value)
  if (!row || !canObserve.value) return
  if (!env) return row
  return resources.value.find(
    (r) =>
      r.id === row.resource_id &&
      r.kind === row.kind &&
      r.address === row.address &&
      r.api_server === row.api_server &&
      r.ca_sha256 === row.ca_sha256,
  )
})
const observedEnvironments = computed(() => {
  const row = entries.value.find((entry) => entry.id === expanded.value)
  const resource = activeResource.value
  if (!row || !resource || !permits(props.project, 'deployments.view')) return []
  return assigned(row).filter(
    (e) =>
      e.resource_id === resource.id &&
      e.kind === resource.kind &&
      e.address === resource.address &&
      e.api_server === resource.api_server &&
      e.ca_sha256 === resource.ca_sha256,
  )
})
const disabledResource = (e: Entry) =>
  env && resources.value.some((r) => r.id === e.resource_id && !r.enabled)
const requiresResource = computed(() => env && !resources.value.some((r) => r.enabled))
const full = computed(() => (env ? entries.value : resources.value).length >= 100)
const filters = [keyword, state, targetFilter, categoryFilter, probeFilter]
watch(filters, () => {
  expanded.value = ''
})
function clearFilters() {
  for (const filter of filters) filter.value = ''
}
function matchesAssignment(e: Entry) {
  if (targetFilter.value === 'none') return !assigned(e).length
  if (!categoryFilter.value && !targetFilter.value) return true
  return assigned(e).some(
    (x) =>
      (!targetFilter.value || x.target === targetFilter.value) &&
      (!categoryFilter.value || categoryOf(x) === categoryFilter.value),
  )
}
const filtered = computed(() =>
  entries.value.filter(
    (e) =>
      (!state.value || String(e.enabled) === state.value) &&
      (!hasProbes.value || !probeFilter.value || probeState(e) === probeFilter.value) &&
      matchesAssignment(e) &&
      [
        e.name,
        e.id,
        e.address,
        e.api_server,
        e.resource_name,
        e.namespace,
        e.target,
        e.kind,
        ...assigned(e).flatMap((x) => [
          x.name,
          x.namespace,
          x.target,
          targetName(x),
          categoryOf(x),
          categoryName(categoryOf(x)),
          ...(env
            ? [
                approvalLabel(x.approval_mode),
                ...(x.approvers ?? []).map(principalName),
                ...(x.publishers ?? []).map(principalName),
              ]
            : []),
        ]),
      ]
        .join(' ')
        .toLowerCase()
        .includes(keyword.value.trim().toLowerCase()),
  ),
)
const { pageNumber, pageCount, pageRows } = useLocalPages(
  () => filtered.value,
  filters,
  20,
  'resources',
)
const {
  pageRows: linkedPage,
  pageNumber: linkNumber,
  pageCount: linkPages,
} = useLocalPages(() => links.value.filter((x) => x.resource_id === expanded.value), [expanded], 8)
const abort = new AbortController()
async function load() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const [data, options] = await Promise.all([
      page<Entry>(url, '', abort.signal),
      page<Entry>(base + (env ? '/resources' : '/environments'), '', abort.signal),
    ])
    entries.value = data.items.filter((item) => env || item.kind === kind)
    resources.value = env ? options.items : data.items
    for (const resource of resources.value) updateProbe(resource, resource.probe)
    links.value = env ? data.items : options.items
  } catch (e) {
    if (!abort.signal.aborted) error.value = explain(e)
  } finally {
    busy.value = false
  }
}
onMounted(load)
onBeforeUnmount(() => abort.abort())
const review = ref(approvalDraft())
const publishing = ref(publisherDraft())
function edit(row?: Entry) {
  if (env) {
    review.value = approvalDraft(row)
    publishing.value = publisherDraft(row)
  }
  sealed.value = replacement.value = ''
  rotate.value = false
  ready.value = true
  issue.value = ''
  const key = row ? categoryOf(row) : 'staging'
  categoryChoice.value = isPreset(key) ? key : ''
  customCategory.value = isPreset(key) ? '' : key
  draft.value = row
    ? { ...row }
    : {
        id: '',
        name: '',
        address: '',
        kind,
        enabled: true,
        namespace: '',
        version: '',
        resource_id: '',
        target: 'staging',
      }
}
function toggleImport() {
  rotate.value = !rotate.value
  sealed.value = replacement.value = ''
  ready.value = !rotate.value
}
const formHint = computed(() => {
  const x = draft.value
  if (!x) return ''
  if (!x.name.trim()) return label('请填写名称。|Enter a name.')
  if (
    entries.value.some((r) => r.id !== x.id && r.name.toLowerCase() === x.name.trim().toLowerCase())
  )
    return label('名称已占用，请换一个名称。|This name is already in use. Choose another name.')
  if (env) {
    const key = chosenCategory.value
    if (!key || [...key].length > 32 || /[\p{Cc}\u2028\u2029]/u.test(key))
      return label(
        '自定义环境类型需填写 1 至 32 个可见字符。|Enter 1 to 32 visible characters for the custom type.',
      )
    if (
      !categoryChoice.value &&
      (isPreset(key.toLowerCase()) ||
        ['prod', '生产环境'].includes(key.toLowerCase()) ||
        Object.values(presets).some((s) => s.split('|')[0] === key))
    )
      return label('该名称已是预设类型，请直接选择。|Choose this built-in type from the list.')
    const policyIssue =
      approvalDraftIssue(review.value) || publisherDraftIssue(publishing.value, review.value)
    if (policyIssue) return policyIssue
    if (!selected.value) return label('请选择部署资源。|Choose a deployment resource.')
    if (x.target === 'production' && selected.value.kind === 'vm' && (!x.id || x.enabled))
      return label(
        '原环境不受支持，请停用后新建 Kubernetes 生产环境。|Disable this legacy environment and create a Kubernetes production environment.',
      )
    if (x.enabled && !selected.value.enabled)
      return label('请先启用关联的部署资源。|Enable the linked resource first.')
    if (
      selected.value.kind === 'kubernetes' &&
      !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(x.namespace)
    )
      return label(
        '请填写命名空间，仅限小写字母、数字和中间的连字符。|Enter a namespace using lowercase letters, digits and internal hyphens.',
      )
  } else {
    if (entries.value.some((r) => r.id !== x.id && r.address === x.address.trim()))
      return label(
        kind === 'vm'
          ? '主机地址已登记。|This host address is already registered.'
          : '集群上下文已登记。|This cluster context is already registered.',
      )
    if (
      x.id &&
      (!x.enabled || (rotate.value && !x.api_server)) &&
      assigned(x).some((e) => e.enabled)
    )
      return label('请先停用引用此资源的环境。|Disable environments using this resource first.')
    if (kind === 'vm' && !/^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,252}$/.test(x.address))
      return label(
        '请填写主机名或 IP 地址，请勿包含协议或路径。|Enter a hostname or IP address without a scheme or path.',
      )
    if (kind === 'kubernetes' && !/^[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,252}$/.test(x.address))
      return label(
        '请导入 Kubeconfig 并选择上下文，或填写已有上下文名称。|Import a kubeconfig and select a context, or enter an existing context name.',
      )
    if (!ready.value || (rotate.value && !sealed.value))
      return label(
        '请选择有效的集群上下文并完成凭据加密。|Choose a valid context and complete credential encryption.',
      )
  }
  return ''
})
function policyChanges(entry: Entry) {
  const fields = approvalFields(review.value)
  // Permit disabling an unchanged environment even if a reviewer lost access.
  if (!entry.enabled && entry.id) {
    const saved = approvalFields(approvalDraft(entry))
    if (JSON.stringify(saved) === JSON.stringify(fields)) return {}
  }
  return fields
}
async function save() {
  const x = draft.value
  if (!x || saving.value || formHint.value) return
  saving.value = true
  issue.value = ''
  try {
    await submit(
      url + (x.id ? '/' + x.id : ''),
      {
        name: x.name.trim(),
        enabled: x.enabled,
        ...(x.id ? { version: x.version } : {}),
        ...(env
          ? {
              ...policyChanges(x),
              ...publisherFields(publishing.value, x),
              resource_id: x.resource_id,
              namespace: selected.value?.kind === 'vm' ? '' : x.namespace.trim(),
              target: x.target,
              category: chosenCategory.value,
            }
          : {
              address: x.address.trim(),
              kind,
              ...(sealed.value ? { sealed_config: sealed.value } : {}),
            }),
      },
      x.id ? 'PATCH' : 'POST',
    )
    draft.value = undefined
    await load()
  } catch (e) {
    const reasons: Record<string, string> = {
      unsupported_deployment: productionHint,
      resource_used: '请先停用引用此资源的环境|Disable environments using this resource first.',
      environment_used: '请先停用引用此环境的 CD 流水线|Disable the linked CD pipelines first.',
      resource_conflict:
        '名称或地址已存在、版本过期或数量达到上限（100）。请刷新后重试。|Check for duplicates, a stale version or the 100 item limit. Refresh and retry.',
      invalid_resource:
        '请检查名称和地址，禁止填写凭据。|Check the name and address. Do not enter credentials.',
      invalid_environment:
        '请检查资源、命名空间及环境信息。|Check the resource, namespace and environment.',
    }
    issue.value =
      e instanceof ApiError && e.code && reasons[e.code] ? label(reasons[e.code]) : explain(e)
  } finally {
    saving.value = false
  }
}
</script>
<template>
  <div class="bar inventory-bar">
    <h2>
      {{ title }} <span class="count">{{ filtered.length }}</span>
    </h2>
    <div class="actions">
      <button
        :disabled="busy"
        :title="label('刷新|Refresh')"
        :aria-label="label('刷新|Refresh')"
        @click="load"
      >
        <RefreshCw />
      </button>
      <button
        v-if="writable"
        class="primary"
        :title="createLabel"
        :aria-label="createLabel"
        :disabled="busy || !!error || requiresResource || full"
        @click="edit()"
      >
        <Plus /><span>{{ createLabel }}</span>
      </button>
    </div>
  </div>
  <div class="record-filters inventory-filters" :class="{ monitored: hasProbes }">
    <label
      ><Search /><input
        type="search"
        v-model="keyword"
        :aria-label="label('搜索名称、地址或环境|Search by name, address or environment')"
        :placeholder="label('搜索名称、地址或环境|Name, address or environment')"
    /></label>
    <select
      v-searchable
      v-model="categoryFilter"
      :disabled="targetFilter === 'none'"
      :aria-label="label('环境类型|Environment type')"
    >
      <option value="">{{ label('全部环境类型|All types') }}</option>
      <option v-for="key in categories" :key="key" :value="key">{{ categoryName(key) }}</option>
    </select>
    <select
      v-searchable
      v-model="targetFilter"
      :aria-label="label('部署通道|Deployment channel')"
      @change="targetFilter === 'none' && (categoryFilter = '')"
    >
      <option value="">{{ label('全部部署通道|All channels') }}</option>
      <option value="production">{{ label('生产|Production') }}</option>
      <option value="staging">{{ label('非生产|Non-production') }}</option>
      <option v-if="!env" value="none">{{ label('未关联|Unassigned') }}</option>
    </select>
    <select v-searchable v-model="state" :aria-label="label('配置状态|Configuration status')">
      <option value="">{{ label('全部配置状态|All configurations') }}</option>
      <option value="true">{{ label('启用|Enabled') }}</option>
      <option value="false">{{ label('停用|Disabled') }}</option>
    </select>
    <select
      v-if="hasProbes"
      v-searchable
      v-model="probeFilter"
      :aria-label="label('探测状态|Probe status')"
    >
      <option value="">{{ label('全部探测状态|All probes') }}</option>
      <option v-for="(text, status) in probeLabels" :key="status" :value="status">
        {{ label(text) }}
      </option>
    </select>
  </div>
  <p v-if="error" role="alert" class="error">{{ translateError(error) }}</p>
  <p v-else-if="busy" role="status">{{ t('shell.loading') }}</p>
  <template v-else>
    <p v-if="writable && full">
      {{
        label(
          env
            ? '已达到项目环境上限（100）。|Project limit reached (100 environments).'
            : '集群和虚拟机合计已达项目上限（100）。|Project limit reached (100 clusters and VMs combined).',
        )
      }}
    </p>
    <p v-else-if="writable && requiresResource">
      {{ label('创建环境需要先登记并启用资源。|Register an enabled resource first.') }}
      <RouterLink :to="base + '/clusters'">Kubernetes</RouterLink> ·
      <RouterLink :to="base + '/vms'">VM</RouterLink>
    </p>
    <section
      v-if="filtered.length"
      class="card records-list inventory"
      :class="{ monitored: hasProbes }"
    >
      <div class="record labels">
        <span>{{ label('名称|Name') }}</span>
        <span>{{
          label(
            env
              ? '部署目标|Resource'
              : kind === 'vm'
                ? '主机地址|Host address'
                : '集群上下文|Context',
          )
        }}</span>
        <span>{{ label(env ? '环境类型|Environment type' : '关联环境|Environments') }}</span>
        <span v-if="hasProbes">{{ label('最近探测|Last probe') }}</span>
        <span>{{ label('配置状态|Configuration') }}</span>
        <span v-if="writable">{{ t('workspace.actions') }}</span>
      </div>
      <article v-for="r in pageRows" :key="r.id">
        <div class="record" :class="{ readonly: !writable }">
          <div class="identity-name">
            <button
              class="text"
              :title="r.name"
              :aria-expanded="expanded === r.id"
              @click="expanded = expanded === r.id ? '' : r.id"
            >
              <ChevronRight /><span>{{ r.name }}</span>
            </button>
            <small>{{ r.kind === 'kubernetes' ? 'Kubernetes' : 'VM' }} · #{{ r.id }}</small>
          </div>
          <div class="address">
            <CellText :text="env ? r.resource_name || r.address : r.address" />
            <small v-if="!env && kind === 'kubernetes'">
              <CellText
                :text="
                  r.api_server
                    ? label('已加密|Encrypted') + ' · ' + r.api_server
                    : label('部署机上下文|Local context')
                "
              />
            </small>
            <small v-if="env"><CellText :text="r.namespace || r.address" /></small>
          </div>
          <div v-if="env">
            <CellText :text="categoryName(categoryOf(r))" />
            <small>{{ targetName(r) }}</small>
            <small v-if="r.approval_mode && r.approval_mode !== 'project'">
              <CellText
                :text="approvalLabel(r.approval_mode)"
                :detail="r.approvers?.map(principalName).join(' · ')"
              />
            </small>
            <small v-if="r.publishers?.length">
              <CellText
                :text="label('指定发布人|Designated publishers') + ' · ' + r.publishers.length"
                :detail="r.publishers.map(principalName).join(' · ')"
              />
            </small>
          </div>
          <div v-else class="bindings">
            <CellText
              v-if="assigned(r).length"
              :text="
                assigned(r)[0].name +
                (assigned(r).length > 1 ? ' +' + (assigned(r).length - 1) : '')
              "
              :detail="
                assigned(r)
                  .map((x) => [x.name, categoryName(categoryOf(x)), targetName(x)].join(' · '))
                  .join('\n')
              "
            />
            <small v-else>{{ label('未关联环境|Unassigned') }}</small>
          </div>
          <div v-if="hasProbes" class="probe-cell" :data-label="label('最近探测|Last probe')">
            <span :class="probeState(r)">{{ probeText(r) }}</span>
            <span
              v-if="r.enabled && r.probe?.node_count != null"
              :title="label('就绪节点 / 总数|Ready nodes / total')"
            >
              · {{ r.probe.ready_count }}/{{ r.probe.node_count }}</span
            >
            <time
              v-if="r.enabled && r.probe"
              :datetime="r.probe.observed_at"
              :title="new Date(r.probe.observed_at).toLocaleString(locale)"
            >
              {{
                new Date(r.probe.observed_at).toLocaleString(locale, {
                  month: 'short',
                  day: 'numeric',
                  hour: '2-digit',
                  minute: '2-digit',
                  hour12: false,
                })
              }}
            </time>
          </div>
          <div class="configuration">
            <span :class="['badge', r.enabled ? 'succeeded' : 'canceled']">{{
              label(r.enabled ? '已启用|Enabled' : '已停用|Disabled')
            }}</span>
            <small v-if="r.target === 'production' && r.kind === 'vm'" class="danger">{{
              label('不支持生产发布|Production unsupported')
            }}</small>
            <small v-else-if="disabledResource(r)" class="danger">{{
              label('资源已停用|Resource disabled')
            }}</small>
          </div>
          <button class="text edit" v-if="writable" @click="edit(r)">
            <Pencil />{{ label('编辑|Edit') }}
          </button>
        </div>
        <section v-if="expanded === r.id" class="resource-details">
          <ResourceProbe
            v-if="activeResource"
            :resource="activeResource"
            :project-id="project.id"
            :manage="writable"
            @snapshot="activeResource && updateProbe(activeResource, $event)"
          />
          <div>
            <small>{{ label('名称|Name') }}</small><strong>{{ r.name }}</strong> · v{{ r.version }}
          </div>
          <div>
            <small>{{
              label(r.kind === 'vm' ? '主机地址|Host address' : '集群上下文|Context')
            }}</small><code>{{ r.address }}</code>
          </div>
          <div>
            <small>{{ label('部署凭据|Deployment credentials') }}</small>
            {{
              label(
                r.kind === 'vm'
                  ? '由部署机管理 SSH 凭据|SSH credentials on the deployment host'
                  : r.api_server
                    ? '已加密保存生产凭据|Encrypted production credentials'
                    : '部署机上的同名上下文|Matching context on the deployment host',
              )
            }}
          </div>
          <div v-if="r.api_server">
            <small>API Server</small><code>{{ r.api_server }}</code>
          </div>
          <div v-if="r.ca_sha256">
            <small>CA SHA-256</small><code>{{ r.ca_sha256 }}</code>
          </div>
          <div v-if="env">
            <small>{{ label('审批方式|Approval policy') }}</small>
            <ApprovalSummary :policy="r" />
          </div>
          <div v-if="env">
            <small>{{ label('发布权限|Publishing access') }}</small>
            <PublisherSummary v-if="r.publishers?.length" :policy="r" />
            <span v-else>{{ label('按项目权限|Project permissions') }}</span>
          </div>
          <div v-if="env && r.namespace">
            <small>{{ label('命名空间|Namespace') }}</small><code>{{ r.namespace }}</code>
          </div>
          <div v-if="!env" class="associated">
            <small>{{ label('关联环境|Linked environments') }} · {{ assigned(r).length }}</small>
            <span v-if="!assigned(r).length">{{
              label(
                '尚未绑定环境，无法关联部署回执。|Link an environment to see its deployment reports.',
              )
            }}</span>
            <div v-for="x in linkedPage" :key="x.id" class="associated-row">
              <strong>{{ x.name }}</strong>
              <div>
                {{ categoryName(categoryOf(x)) }}<small>{{ targetName(x) }}</small>
              </div>
              <code>{{ x.namespace || x.address }}</code>
              <span>{{ label(x.enabled ? '启用|Enabled' : '停用|Disabled') }}</span>
            </div>
            <ListPager v-model="linkNumber" :pages="linkPages" />
          </div>
          <EnvironmentReceipt
            v-if="observedEnvironments.length"
            :project-id="project.id"
            :environments="observedEnvironments"
          />
        </section>
      </article>
    </section>
    <section class="card empty" v-else>
      <Network v-if="env" /><Server v-else />
      <h2>
        {{
          label(
            entries.length
              ? '没有匹配项|No matches'
              : env
                ? '尚未配置环境|No environments'
                : kind === 'vm'
                  ? '尚未登记虚拟机|No VMs registered'
                  : '尚未登记集群|No clusters registered',
          )
        }}
      </h2>
      <button v-if="entries.length" @click="clearFilters">
        {{ label('清除筛选|Clear filters') }}
      </button>
    </section>
    <ListPager v-model="pageNumber" :pages="pageCount" />
  </template>
  <Modal
    v-if="draft"
    :class="{
      'cluster-import': !env && kind === 'kubernetes' && (!draft.id || rotate),
    }"
    :title="title + ' · ' + label(draft.id ? '编辑|Edit' : '新增|Add')"
    :busy="saving"
    :error="issue"
    @close="draft = undefined"
  >
    <form @submit.prevent="save">
      <fieldset :disabled="saving">
        <label
          >{{ label('名称|Name')
          }}<input name="name" required autofocus v-model="draft.name" maxlength="64"
        /></label>
        <template v-if="env">
          <label
            >{{ label('环境类型|Environment type') }}
            <select v-searchable name="category" v-model="categoryChoice" @change="alignChannel">
              <option
                v-for="(value, key) in presets"
                :key="key"
                :value="key"
                :disabled="!!draft.id && channel(key) !== draft.target"
              >
                {{ label(value) }}
              </option>
              <option value="">{{ label('自定义|Custom') }}</option>
            </select></label
          >
          <label v-if="!categoryChoice"
            >{{ label('自定义类型|Custom type') }}
            <input
              name="custom_category"
              required
              v-model="customCategory"
              :placeholder="label('1 至 32 个字符|1 to 32 characters')"
            />
          </label>
          <label
            >{{ label('部署通道|Deployment channel')
            }}<select
              v-searchable
              name="target"
              v-model="draft.target"
              :disabled="!!draft.id"
              @change="alignCategory"
            >
              <option value="staging">
                {{ label('非生产 (staging)|Non-production (staging)') }}
              </option>
              <option value="production">
                {{ label('生产 (production)|Production (production)') }}
              </option>
            </select></label
          >
          <label
            >{{ label('部署资源|Resource')
            }}<select
              v-searchable
              name="resource_id"
              v-model="draft.resource_id"
              :disabled="!!draft.id"
              required
            >
              <option value="" disabled>
                {{ label('请选择资源|Choose resource') }}
              </option>
              <option v-for="r in resourceOptions" :disabled="!r.enabled" :key="r.id" :value="r.id">
                {{ r.name }} · {{ r.address }} ({{ r.kind }})
              </option>
            </select></label
          >
          <small v-if="draft.target === 'production'">
            {{ label(productionHint) }}
            <RouterLink
              v-if="!resourceOptions.some((r) => r.kind === 'kubernetes' && r.enabled)"
              :to="base + '/clusters'"
            >
              {{ label('集群管理|Clusters') }}
            </RouterLink>
          </small>
          <label v-if="selected?.kind === 'kubernetes'"
            >{{ label('命名空间|Namespace')
            }}<input
              name="namespace"
              :disabled="!!draft.id"
              v-model="draft.namespace"
              maxlength="63"
              required
              pattern="[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?"
          /></label>
          <PublisherPicker :project-id="project.id" v-model="publishing" />
          <ApproverPicker :project-id="project.id" v-model="review" />
          <small v-if="publishing.restricted || review.mode !== 'project'">{{
            label(
              '启用后，同一通道须使用绑定环境的 CD 流水线。|Once enabled, this channel requires a CD pipeline bound to an environment.',
            )
          }}</small>
          <small v-if="draft.id">{{
            label(
              '保存后不可更改部署通道、资源和命名空间。|The deployment channel, resource and namespace are fixed after creation.',
            )
          }}</small>
        </template>
        <KubeContext
          v-else-if="kind === 'kubernetes' && !draft.id"
          v-model="draft.address"
          :project="project.id"
          v-model:sealed="sealed"
          v-model:ready="ready"
        />
        <label v-else
          >{{ label(kind === 'vm' ? '主机地址|Host address' : 'kubectl 上下文|kubectl context')
          }}<input
            name="address"
            required
            autocapitalize="off"
            autocomplete="off"
            :spellcheck="false"
            :disabled="!!draft.id"
            :placeholder="kind === 'vm' ? 'host.example.org' : 'docker-desktop'"
            v-model.trim="draft.address"
            maxlength="253"
        /></label>
        <small v-if="!env && kind === 'vm' && /[:_]/.test(draft.address)" class="danger">
          {{
            label(
              '内置 Ansible 驱动不接受含端口、冒号或下划线的地址。|The built-in Ansible driver rejects addresses with ports, colons or underscores.',
            )
          }}
        </small>
        <template v-if="!env && kind === 'kubernetes' && draft.id">
          <small v-if="draft.api_server" class="identity"
            >{{ draft.api_server }} · CA SHA-256 {{ draft.ca_sha256 }}</small
          >
          <button type="button" @click="toggleImport">
            {{
              label(
                rotate
                  ? '取消导入|Cancel import'
                  : draft.api_server
                    ? '更新部署凭据|Replace credentials'
                    : '导入部署凭据|Import credentials',
              )
            }}
          </button>
          <KubeContext
            v-if="rotate"
            v-model="replacement"
            :project="project.id"
            :original="draft.address"
            :server="draft.api_server"
            :ca="draft.ca_sha256"
            v-model:sealed="sealed"
            v-model:ready="ready"
          />
        </template>
        <small v-if="!env">
          {{
            label(
              kind === 'vm'
                ? 'VM 仅支持非生产站点发布。使用 Ansible 时请填写主机名或 IPv4 地址，SSH 凭据由部署机管理。|VMs support non-production site deployments. For Ansible, use a hostname or IPv4 address. Manage SSH credentials on the deployment host.'
                : '登记集群只保存配置。操作员需在部署机验证集群地址和权限。|Registration saves the configuration. Verify cluster access on the deployment host.',
            )
          }}
        </small>
        <small v-if="!env && draft.id">{{
          label(
            '地址保存后不可修改。更换目标请登记新资源。|The address is fixed. Register a new resource to change the destination.',
          )
        }}</small>
        <label class="enable"
          ><input type="checkbox" name="enabled" v-model="draft.enabled" />{{
            label(
              env
                ? '启用|Enabled'
                : '允许环境引用此配置|Allow environments to use this configuration',
            )
          }}</label
        >
      </fieldset>
      <small v-if="formHint" class="form-hint" role="status" id="resource-hint">{{
        formHint
      }}</small>
      <div class="actions">
        <button type="button" :disabled="saving" @click="draft = undefined">
          {{ t('workspace.cancel') }}</button><button
          class="primary"
          :aria-describedby="formHint ? 'resource-hint' : undefined"
          :disabled="saving || !!formHint"
        >
          {{ label('保存|Save') }}
        </button>
      </div>
    </form></Modal
  >
</template>
<style scoped>
.cluster-import {
  width: min(760px, 94vw);
}
.identity {
  overflow-wrap: anywhere;
}
.inventory {
  --columns: 1.25fr 1.55fr 1fr minmax(104px, 0.8fr) 75px;
}
.inventory:has(.readonly) {
  --columns: 1.25fr 1.55fr 1fr minmax(104px, 0.8fr);
}
.inventory.monitored {
  --fields: 1.25fr 1.45fr 1fr minmax(130px, 1.05fr) minmax(90px, 0.75fr);
  --columns: var(--fields) 66px;
}
.inventory.monitored:has(.readonly) {
  --columns: var(--fields);
}
.probe-cell {
  color: var(--muted);
  font-size: 12px;
}
.probe-cell time {
  display: block;
  font-size: inherit;
}
.probe-cell .ok {
  color: var(--link);
}
.probe-cell .failed,
.probe-cell .degraded {
  color: light-dark(#a31b32, #ffabb6);
  background: none;
  font-weight: 600;
}
.probe-cell .stale {
  color: light-dark(#8d500d, #ffcd86);
}
.inventory-bar,
.inventory-bar .actions {
  flex-wrap: nowrap;
  gap: 8px;
}
.inventory-bar .actions {
  flex: none;
}
.inventory-filters select {
  max-width: min(220px, 100%);
  text-overflow: ellipsis;
}
.form-hint {
  margin-top: 12px;
}
@media (max-width: 1200px) {
  .inventory-filters.monitored {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
  .inventory-filters.monitored label {
    max-width: none;
    grid-column: 1/-1;
  }
  .inventory-filters.monitored select {
    width: 100%;
    max-width: none;
    min-width: 0;
  }
}
@media (max-width: 680px) {
  .inventory-filters.monitored {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 480px) {
  .inventory-bar .primary span {
    display: none;
  }
  .inventory-filters select {
    flex: 1 1 124px;
    max-width: 100%;
  }
}
.inventory .record {
  font-size: 13px;
}
.identity-name button {
  max-width: 100%;
  padding: 0;
  min-height: 26px;
  gap: 5px;
}
.identity-name button span {
  min-width: 0;
  white-space: normal;
  overflow-wrap: anywhere;
  text-align: left;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.identity-name button svg {
  width: 15px;
  height: 15px;
}
.identity-name button[aria-expanded='true'] svg {
  transform: rotate(90deg);
}
.identity-name small {
  padding-left: 20px;
}
small {
  display: block;
  font-size: 12px;
}
.resource-details {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  overflow-wrap: anywhere;
  gap: 10px 20px;
  padding: 14px 20px;
  background: var(--canvas);
  border-top: 1px solid var(--line);
  font-size: 13px;
}
.resource-details code {
  font-size: 12px;
}
.associated {
  grid-column: 1/-1;
}
.associated-row {
  display: grid;
  grid-template-columns: 1.4fr 1fr 1.3fr auto;
  gap: 8px;
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--line);
}
.enable {
  display: flex;
  align-items: center;
  gap: 8px;
}
.enable input {
  width: 16px;
  height: 16px;
}
@container (max-width:680px) {
  .inventory .configuration {
    max-width: 105px;
    grid-column: 2;
    grid-row: 1;
    justify-self: end;
    text-align: right;
  }
  .inventory .address {
    grid-column: 1/-1;
  }
  .inventory .edit {
    grid-column: 2;
    grid-row: 3;
  }
  .probe-cell {
    grid-column: 1/-1;
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .probe-cell::before {
    content: attr(data-label);
  }
  .resource-details {
    grid-template-columns: 1fr;
  }
  .associated-row {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
