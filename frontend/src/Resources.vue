<script setup lang="ts">
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'

import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { Plus, Pencil, RefreshCw, Search, Server, Network } from '@lucide/vue'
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
const filtered = computed(() =>
  entries.value.filter(
    (e) =>
      (!state.value || String(e.enabled) === state.value) &&
      [e.name, e.id, e.address, e.resource_name, e.namespace, e.target, e.kind]
        .join(' ')
        .toLowerCase()
        .includes(keyword.value.trim().toLowerCase()),
  ),
)
const { pageNumber, pageCount, pageRows } = useLocalPages(() => filtered.value, [keyword, state])
const abort = new AbortController()
async function load() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const [data, options] = await Promise.all([
      page<Entry>(url, '', abort.signal),
      env && writable ? page<Entry>(base + '/resources', '', abort.signal) : undefined,
    ])
    entries.value = data.items.filter((item) => env || item.kind === kind)
    resources.value = options?.items ?? []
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
  <div class="bar">
    <h2>
      {{ title }} <span class="count">{{ filtered.length }}</span>
    </h2>
    <div class="actions">
      <label class="search"
        ><Search /><input
          type="search"
          v-model="keyword"
          :placeholder="label('搜索名称或地址|Search name or address')"
      /></label>
      <select v-searchable v-model="state" :aria-label="label('状态|Status')">
        <option value="">{{ label('全部状态|All statuses') }}</option>
        <option value="true">{{ label('启用|Enabled') }}</option>
        <option value="false">{{ label('停用|Disabled') }}</option>
      </select>
      <button :disabled="busy" :title="t('shell.retry')" @click="load">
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
        <span>{{ label('名称|Name') }}</span><span>{{
          label(env ? '部署目标|Resource' : kind === 'vm' ? '主机地址|Host' : '集群上下文|Context')
        }}</span
        ><span v-if="env">{{ label('类型|Target') }}</span
        ><span>{{ label('状态|Status') }}</span
        ><span>{{ t('workspace.actions') }}</span>
      </div>
      <article v-for="r in pageRows" :key="r.id" class="record">
        <div>
          <strong><CellText :text="r.name" /></strong><small>#{{ r.id }} · v{{ r.version }}</small>
        </div>
        <div>
          <CellText :text="env ? r.resource_name || r.address : r.address" />
          <small v-if="!env && kind === 'kubernetes'"
            ><CellText
              :text="
                r.api_server
                  ? label('已加密|Encrypted') + ' · ' + r.api_server
                  : label('部署机上下文|Local context')
              " /></small
          ><small v-if="env"><CellText :text="r.namespace || r.address" /></small>
        </div>
        <span v-if="env">{{
          label(r.target === 'production' ? '生产|Production' : '预发布|Staging')
        }}</span>
        <span
          ><span :class="['badge', r.enabled ? 'succeeded' : 'canceled']">{{
            label(r.enabled ? '启用|Enabled' : '停用|Disabled')
          }}</span></span
        >
        <button class="text" v-if="writable" @click="edit(r)">
          <Pencil />{{ label('编辑|Edit') }}</button
        ><span v-else>—</span>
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
      <button v-if="entries.length" @click="keyword = state = ''">
        {{ label('清除筛选|Clear filters') }}
      </button>
    </section>
    <ListPager v-model="pageNumber" :pages="pageCount" />
    <p class="secondary" v-if="!env">
      {{
        label(
          '启用状态决定资源能否用于环境配置。运行健康情况请查看服务状态。|Enabled resources can be assigned to environments. See Service health for observed workloads.',
        )
      }}
    </p>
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
  --columns: 1.3fr 1.5fr 1fr auto;
}
.inventory:has(.labels > :nth-child(5)) {
  --columns: 1.3fr 1.5fr 1fr 1fr auto;
}
small {
  display: block;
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
.bar select {
  width: auto;
  max-width: 100%;
}
@container (max-width:680px) {
  .inventory .record {
    grid-template-columns: 1fr 1fr;
  }
  .record > :nth-child(even) {
    text-align: right;
  }
}
</style>
