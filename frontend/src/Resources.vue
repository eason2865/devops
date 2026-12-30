<script setup lang="ts">
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'

import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { Plus, Pencil, RefreshCw, Search, Server, Network, ChevronRight } from '@lucide/vue'
import { page, mutation, explain, permits, type Project, ApiError } from './api'
import { label } from './navigation'
import { t, translateError } from './i18n'
import KubeContext from './KubeContext.vue'
import Modal from './Modal.vue'
import CellText from './CellText.vue'
defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; tool: string }>()
interface Entry {
  api_server?: string
  ca_sha256?: string
  id: string
  name: string
  kind: 'kubernetes' | 'vm'
  version: string
  address: string
  enabled: boolean
  resource_id?: string
  resource_name?: string
  target?: string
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
const writable = permits(props.project, 'project.manage')
const entries = ref<Entry[]>([]),
  resources = ref<Entry[]>([]),
  draft = ref<Entry>()
const keyword = ref(''),
  state = ref(''),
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
const targetFilter = ref('')
const expanded = ref('')
const links = ref<Entry[]>([])
const targetName = (e: Entry) =>
  label(e.target === 'production' ? '生产|Production' : '预发布|Staging')
const assigned = (e: Entry) => (env ? [e] : links.value.filter((x) => x.resource_id === e.id))
const disabledResource = (e: Entry) =>
  env && resources.value.some((r) => r.id === e.resource_id && !r.enabled)
watch([keyword, state, targetFilter], () => {
  expanded.value = ''
})
function clearFilters() {
  keyword.value = state.value = targetFilter.value = ''
}
const filtered = computed(() =>
  entries.value.filter(
    (e) =>
      (!state.value || String(e.enabled) === state.value) &&
      (!targetFilter.value ||
        (targetFilter.value === 'none'
          ? !assigned(e).length
          : assigned(e).some((x) => x.target === targetFilter.value))) &&
      [
        e.name,
        e.id,
        e.address,
        e.api_server,
        e.resource_name,
        e.namespace,
        e.target,
        e.kind,
        ...assigned(e).flatMap((x) => [x.name, x.namespace, targetName(x)]),
      ]
        .join(' ')
        .toLowerCase()
        .includes(keyword.value.trim().toLowerCase()),
  ),
)
const { pageNumber, pageCount, pageRows } = useLocalPages(
  () => filtered.value,
  [keyword, state, targetFilter],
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
    links.value = env ? data.items : options.items
  } catch (e) {
    if (!abort.signal.aborted) error.value = explain(e)
  } finally {
    busy.value = false
  }
}
onMounted(load)
onBeforeUnmount(() => abort.abort())
function edit(row?: Entry) {
  sealed.value = replacement.value = ''
  rotate.value = false
  ready.value = true
  issue.value = ''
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
async function save() {
  const x = draft.value
  if (!x || saving.value || !ready.value || (rotate.value && !sealed.value)) return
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
              resource_id: x.resource_id,
              namespace: selected.value?.kind === 'vm' ? '' : x.namespace.trim(),
              target: x.target,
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
      <label class="search"
        ><Search /><input
          type="search"
          v-model="keyword"
          :placeholder="label('搜索名称、地址或环境|Name, address or environment')"
      /></label>
      <select v-searchable v-model="targetFilter" :aria-label="label('环境类型|Environment type')">
        <option value="">{{ label('全部环境|All environments') }}</option>
        <option value="production">{{ label('生产|Production') }}</option>
        <option value="staging">{{ label('预发布|Staging') }}</option>
        <option v-if="!env" value="none">{{ label('未关联|Unassigned') }}</option>
      </select>
      <select v-searchable v-model="state" :aria-label="label('状态|Status')">
        <option value="">{{ label('全部状态|All statuses') }}</option>
        <option value="true">{{ label('启用|Enabled') }}</option>
        <option value="false">{{ label('停用|Disabled') }}</option>
      </select>
      <button
        :disabled="busy"
        :title="label('刷新|Refresh')"
        :aria-label="label('刷新|Refresh')"
        @click="load"
      >
        <RefreshCw />
      </button>
      <button v-if="writable" class="primary" :disabled="busy || !!error" @click="edit()">
        <Plus />{{
          label(
            env
              ? '新建环境|New environment'
              : kind === 'vm'
                ? '登记虚拟机|Add VM'
                : '登记集群|Add cluster',
          )
        }}
      </button>
    </div>
  </div>
  <p v-if="error" role="alert" class="error">{{ translateError(error) }}</p>
  <p v-else-if="busy" role="status">{{ t('shell.loading') }}</p>
  <template v-else>
    <p v-if="env && writable && !resources.some((r) => r.enabled)">
      {{ label('创建环境需要先登记并启用资源。|Register an enabled resource first.') }}
      <RouterLink :to="base + '/clusters'">Kubernetes</RouterLink> ·
      <RouterLink :to="base + '/vms'">VM</RouterLink>
    </p>
    <section v-if="filtered.length" class="card records-list inventory">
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
        <span>{{ label(env ? '环境类型|Target' : '关联环境|Environments') }}</span>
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
          <span v-if="env">{{ targetName(r) }}</span>
          <div v-else class="bindings">
            <CellText
              v-if="assigned(r).length"
              :text="
                assigned(r)[0].name +
                (assigned(r).length > 1 ? ' +' + (assigned(r).length - 1) : '')
              "
              :detail="
                assigned(r)
                  .map((x) => x.name + ' · ' + targetName(x))
                  .join('\n')
              "
            />
            <small v-else>{{ label('未关联环境|Unassigned') }}</small>
          </div>
          <div class="configuration">
            <span :class="['badge', r.enabled ? 'succeeded' : 'canceled']">{{
              label(r.enabled ? '启用|Enabled' : '停用|Disabled')
            }}</span>
            <small v-if="disabledResource(r)" class="danger">{{
              label('资源已停用|Resource disabled')
            }}</small>
          </div>
          <button class="text edit" v-if="writable" @click="edit(r)">
            <Pencil />{{ label('编辑|Edit') }}
          </button>
        </div>
        <section v-if="expanded === r.id" class="resource-details">
          <div>
            <small>{{ label('名称|Name') }}</small
            ><strong>{{ r.name }}</strong> · v{{ r.version }}
          </div>
          <div>
            <small>{{
              label(r.kind === 'vm' ? '主机地址|Host address' : '集群上下文|Context')
            }}</small
            ><code>{{ r.address }}</code>
          </div>
          <div v-if="r.api_server">
            <small>API Server</small><code>{{ r.api_server }}</code>
          </div>
          <div v-if="r.ca_sha256">
            <small>CA SHA-256</small><code>{{ r.ca_sha256 }}</code>
          </div>
          <div v-if="env && r.namespace">
            <small>{{ label('命名空间|Namespace') }}</small
            ><code>{{ r.namespace }}</code>
          </div>
          <div v-if="!env" class="associated">
            <small>{{ label('关联环境|Linked environments') }} · {{ assigned(r).length }}</small>
            <div v-for="x in linkedPage" :key="x.id" class="associated-row">
              <strong>{{ x.name }}</strong><span>{{ targetName(x) }}</span
              ><code>{{ x.namespace || x.address }}</code>
              <span>{{ label(x.enabled ? '启用|Enabled' : '停用|Disabled') }}</span>
            </div>
            <ListPager v-model="linkNumber" :pages="linkPages" />
          </div>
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
    <div class="inventory-links" v-if="!env">
      <RouterLink :to="base + '/environments'"
        >{{ label('环境配置|Environments') }} <ChevronRight
      /></RouterLink>
      <RouterLink
        v-if="kind === 'kubernetes' && permits(project, 'monitor.view')"
        :to="base + '/services'"
        >{{ label('项目服务状态|Project service health') }} <ChevronRight
      /></RouterLink>
    </div>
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
            >{{ label('环境类型|Target')
            }}<select v-searchable name="target" v-model="draft.target" :disabled="!!draft.id">
              <option value="staging">{{ label('预发布|Staging') }}</option>
              <option value="production">{{ label('生产|Production') }}</option>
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
              <option v-for="r in resources" :disabled="!r.enabled" :key="r.id" :value="r.id">
                {{ r.name }} · {{ r.address }} ({{ r.kind }})
              </option>
            </select></label
          >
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
            :disabled="!!draft.id"
            :placeholder="kind === 'vm' ? 'host.example.org' : 'docker-desktop'"
            v-model.trim="draft.address"
            maxlength="253"
        /></label>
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
        <label class="enable"
          ><input type="checkbox" name="enabled" v-model="draft.enabled" />{{
            label('启用|Enabled')
          }}</label
        >
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="saving" @click="draft = undefined">
          {{ t('workspace.cancel') }}</button><button
          class="primary"
          :disabled="
            saving ||
            !ready ||
            (rotate && !sealed) ||
            !draft.name.trim() ||
            (env ? !selected : !draft.address)
          "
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
.inventory-bar .actions {
  flex-wrap: wrap;
  max-width: 100%;
}
.inventory-bar .search {
  width: min(285px, 100%);
}
.inventory-bar select {
  width: auto;
  max-width: 100%;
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
.identity-name button svg,
.inventory-links svg {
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
.inventory-links {
  display: flex;
  gap: 16px;
  flex-wrap: wrap;
  margin-top: 14px;
  font-size: 13px;
}
.resource-details {
  display: grid;
  grid-template-columns: 1fr 1fr;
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
  .resource-details {
    grid-template-columns: 1fr;
  }
  .associated-row {
    grid-template-columns: 1fr auto;
  }
}
</style>
