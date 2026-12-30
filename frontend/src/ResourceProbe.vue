<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { Search } from '@lucide/vue'
import { ApiError, explain, request } from './api'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { type ProbeResource, type ProbeSummary, probeText } from './resourceProbe'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'
import CellText from './CellText.vue'

const pressure = {
  memory: '内存压力|Memory pressure',
  disk: '磁盘压力|Disk pressure',
  pid: '进程数压力|PID pressure',
  network: '网络不可用|Network unavailable',
}
interface ClusterNode {
  name: string
  ready: 'true' | 'false' | 'unknown'
  unschedulable: boolean
  pressure: (keyof typeof pressure)[]
  os: string
  arch: string
  kubelet: string
  cpu_millis: number
  memory_mib: number
}
interface Details extends ProbeSummary {
  kubernetes?: { version: string; nodes: ClusterNode[] }
  vm?: {
    port: number
    os: string
    arch: string
    kernel: string
    cpus: number
    memory_mib: number
    disk_total_mib: number
    disk_free_mib: number
  }
}
const failures: Record<string, string> = {
  timeout:
    '连接超时，请检查网络和目标负载。|Connection timed out. Check the network and target load.',
  unreachable:
    '无法连接，请检查目标地址和端口。|Cannot connect. Check the target address and port.',
  permission_denied:
    '探测权限不足，请核对操作机凭据和目标权限。|Access denied. Check operator credentials and target permissions.',
  identity_mismatch:
    '目标身份不匹配，请核对登记信息和操作机配置。|Identity mismatch. Verify the registration and operator configuration.',
  invalid_response:
    '无法识别返回的数据，请检查目标和工具版本。|Invalid response. Check the target and tool versions.',
  tool_unavailable:
    '操作机缺少探测工具，请检查安装和路径。|Probe tool unavailable. Check the installation and search path.',
  too_many_nodes:
    '超过 80 个节点或 64 KiB 上报限制，请在集群查看详情。|Report exceeds 80 nodes or 64 KiB. Inspect the cluster directly.',
}
const props = defineProps<{
  resource: ProbeResource
  projectId: string
  manage: boolean
}>()
const emit = defineEmits<{ snapshot: [probe: ProbeSummary | undefined] }>()
const endpoint = '/projects/' + props.projectId + '/resources/' + props.resource.id + '/probe'
const controller = new AbortController()
const vm = ref<Details['vm']>()
const cluster = ref<Details['kubernetes']>()
const probe = computed(() => props.resource.probe)
const inventory = computed(() =>
  JSON.stringify(
    {
      project_id: props.projectId,
      resource_id: props.resource.id,
      version: props.resource.version,
      kind: props.resource.kind,
      address: props.resource.address,
      ...(props.resource.kind === 'vm'
        ? {
            user: 'operator',
            port: 22,
            known_hosts: '/private/known_hosts',
            identity_file: '/private/id_ed25519',
          }
        : {}),
    },
    null,
    2,
  ),
)
const issue = ref('')
const loading = ref(false)
const changed = ref(false)
async function load() {
  const row = props.resource
  if (loading.value || !row.enabled || !row.probe) return
  loading.value = true
  issue.value = ''
  try {
    const data = await request<ProbeResource & { project_id: string; probe?: Details }>(endpoint, {
      signal: controller.signal,
    })
    if (controller.signal.aborted) return
    if (
      data.project_id !== props.projectId ||
      data.id !== row.id ||
      data.version !== row.version ||
      data.address !== row.address ||
      data.api_server !== row.api_server ||
      data.ca_sha256 !== row.ca_sha256 ||
      data.kind !== row.kind ||
      data.enabled !== row.enabled
    ) {
      changed.value = true
      emit('snapshot', undefined)
      return
    }
    if (!data.probe) {
      emit('snapshot', undefined)
      return
    }
    const { kubernetes, vm: machine, ...summary } = data.probe
    cluster.value = kubernetes
    vm.value = machine
    emit('snapshot', summary)
  } catch (e) {
    if (controller.signal.aborted) return
    if (e instanceof ApiError && [403, 404].includes(e.status)) {
      changed.value = true
      emit('snapshot', undefined)
    } else issue.value = explain(e)
  } finally {
    loading.value = false
  }
}
onMounted(load)
onBeforeUnmount(() => controller.abort())
const query = ref('')
const issuesOnly = ref(false)
const nodeIssues = (node: ClusterNode) => [
  ...(node.unschedulable ? [label('禁止调度|Scheduling disabled')] : []),
  ...node.pressure.map((p) => label(pressure[p])),
]
const critical = (node: ClusterNode) =>
  node.ready !== 'true' || node.unschedulable || node.pressure.length > 0
const filtered = computed(() =>
  (cluster.value?.nodes ?? []).filter(
    (node) =>
      (!issuesOnly.value || critical(node)) &&
      [node.name, node.os, node.arch, node.kubelet, ...nodeIssues(node)]
        .join(' ')
        .toLowerCase()
        .includes(query.value.toLowerCase().trim()),
  ),
)
const { pageRows, pageCount, pageNumber } = useLocalPages(
  () => filtered.value,
  [query, issuesOnly],
  8,
)
const size = (mib: number) =>
  mib < 1024
    ? mib + ' MiB'
    : (mib / 1024).toLocaleString(locale.value, { maximumFractionDigits: 2 }) + ' GiB'
</script>

<template>
  <section class="probe">
    <div class="headline">
      <strong>{{ label('资源探测|Resource probe') }}</strong>
      <span v-if="!changed">{{ probeText(resource) }}</span>
      <template v-if="resource.enabled && probe && !changed">
        <time :datetime="probe.observed_at">{{
          new Date(probe.observed_at).toLocaleString(locale, { hour12: false })
        }}</time>
        <small>{{ label('上报人|Reported by') }} #{{ probe.reporter_id }}</small>
      </template>
    </div>
    <p v-if="changed" role="alert">
      {{
        label(
          '资源或权限已变更，请刷新列表后重试。|Resource or access changed. Refresh the list and try again.',
        )
      }}
    </p>
    <p v-else-if="!resource.enabled">
      {{
        label(
          '资源已停用，无法上报探测结果。|This resource is disabled. Probe reporting is paused.',
        )
      }}
    </p>
    <p v-else-if="loading" role="status">{{ t('shell.loading') }}</p>
    <div v-else-if="issue" role="alert" class="error">
      {{ translateError(issue) }}
      <button type="button" class="text" @click="load">{{ t('shell.retry') }}</button>
    </div>
    <p v-else-if="!probe">
      {{
        label(
          '当前配置尚无探测结果。部署回执只反映当时的操作结果。|No probe for this configuration yet. Deployment reports describe past operations only.',
        )
      }}
    </p>
    <template v-else>
      <p v-if="probe.status === 'stale'" class="warning">
        {{
          label(
            '超过 5 分钟未更新，下方为历史数据。请检查上报任务并刷新列表。|No update in 5 minutes. These are historical results. Check the reporting job and refresh the list.',
          )
        }}
      </p>
      <p v-if="probe.error" class="danger">
        {{
          label(
            failures[probe.error] ||
              '探测失败，请检查操作机。|Probe failed. Check the operator host.',
          )
        }}
      </p>
      <dl v-else-if="vm" class="machine">
        <div>
          <dt>{{ label('操作系统|OS') }}</dt>
          <dd>{{ vm.os }} · {{ vm.arch }}</dd>
        </div>
        <div>
          <dt>{{ label('内核版本|Kernel') }}</dt>
          <dd>{{ vm.kernel }}</dd>
        </div>
        <div>
          <dt>{{ label('SSH 端口|SSH port') }}</dt>
          <dd>{{ vm.port }}</dd>
        </div>
        <div>
          <dt>{{ label('逻辑 CPU|Logical CPUs') }}</dt>
          <dd>{{ vm.cpus }}</dd>
        </div>
        <div>
          <dt>{{ label('总内存|Total RAM') }}</dt>
          <dd>{{ size(vm.memory_mib) }}</dd>
        </div>
        <div>
          <dt>{{ label('根分区可用 / 总量|Root free / total') }}</dt>
          <dd>{{ size(vm.disk_free_mib) }} / {{ size(vm.disk_total_mib) }}</dd>
        </div>
      </dl>
      <template v-else-if="cluster">
        <div class="headline">
          <strong>Kubernetes {{ cluster.version }}</strong>
          <span
            >{{ label('就绪节点|Ready nodes') }} {{ probe.ready_count }}/{{
              probe.node_count
            }}</span
          >
        </div>
        <p v-if="!cluster.nodes.length">
          {{
            label(
              '未发现节点。请核对集群和节点注册状态。|No nodes found. Verify cluster and node registration.',
            )
          }}
        </p>
        <template v-else>
          <div class="tools">
            <label class="search">
              <Search /><input
                v-model="query"
                type="search"
                :aria-label="label('搜索节点|Search nodes')"
                :placeholder="label('搜索节点、系统或版本|Search nodes, OS or version')"
              />
            </label>
            <label
              ><input type="checkbox" v-model="issuesOnly" />{{
                label('仅看异常|Issues only')
              }}</label
            >
          </div>
          <div class="nodes" v-if="pageRows.length">
            <div class="columns">
              <span>{{ label('节点 / Kubelet|Node / Kubelet') }}</span>
              <span>{{ label('状态与调度|Status and scheduling') }}</span>
              <span>{{ label('可分配 CPU / 内存|Allocatable CPU / memory') }}</span>
              <span>{{ label('系统 / 架构|OS / Arch') }}</span>
            </div>
            <div v-for="node in pageRows" :key="node.name" class="node">
              <div>
                <CellText :text="node.name" />
                <small>Kubelet {{ node.kubelet }}</small>
              </div>
              <div>
                <span :class="{ danger: node.ready !== 'true' }">{{
                  label(
                    node.ready === 'true'
                      ? '就绪|Ready'
                      : node.ready === 'false'
                        ? '未就绪|Not ready'
                        : '就绪状态未知|Readiness unknown',
                  )
                }}</span>
                <small v-if="node.unschedulable || node.pressure.length" class="danger">{{
                  nodeIssues(node).join(' · ')
                }}</small>
              </div>
              <span
                ><small class="compact">{{
                  label('可分配 CPU / 内存|Allocatable CPU / memory')
                }}</small
                >{{ node.cpu_millis }}m / {{ size(node.memory_mib) }}</span
              >
              <span
                ><small class="compact">{{ label('系统 / 架构|OS / Arch') }}</small
                >{{ node.os }} / {{ node.arch }}</span
              >
            </div>
          </div>
          <p v-else>{{ label('没有匹配的节点|No matching nodes') }}</p>
          <ListPager v-model="pageNumber" :pages="pageCount" />
        </template>
      </template>
    </template>
    <details v-if="manage && resource.enabled && !changed">
      <summary>{{ label('如何上报探测结果|How to report a probe') }}</summary>
      <p>
        {{
          label(
            '在 OpenAPI 白名单中允许此路径的 GET 和 POST。|Allow GET and POST for this path in the OpenAPI allowlist.',
          )
        }}
      </p>
      <code>/openapi{{ endpoint }}</code>
      <p>
        {{
          label(
            '核对目标后将清单保存至操作机的 /private/probe.json，权限设为 0600。资源配置变更后需更新版本号。|Verify the target and save this inventory on the operator host as /private/probe.json with mode 0600. Update the version after configuration changes.',
          )
        }}
      </p>
      <p v-if="resource.kind === 'vm'">
        {{
          label(
            'Linux 主机使用主机名或 IPv4 地址。请替换示例 SSH 用户、端口和文件路径。|Use a hostname or IPv4 address for Linux. Replace the example SSH user, port and file paths.',
          )
        }}
      </p>
      <pre><code>{{inventory}}</code></pre>
      <p>
        {{
          label(
            '在操作机上使用具备项目管理权限的个人令牌，令牌文件权限设为 0600。上报后刷新列表，结果有效期为 5 分钟。|Use a project manager PAT on the operator host. Set the token file mode to 0600. Refresh the list after reporting. Results expire after 5 minutes.',
          )
        }}
      </p>
      <code>python3 scripts/resource_probe.py /private/probe.json &lt; /private/probe.pat</code>
    </details>
  </section>
</template>

<style scoped>
.probe {
  grid-column: 1/-1;
  min-width: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
  padding-bottom: 14px;
  border-bottom: 1px solid var(--line);
}
.headline,
.tools,
.tools label {
  display: flex;
  gap: 6px 12px;
  align-items: center;
  flex-wrap: wrap;
}
.tools .search {
  position: relative;
  min-width: 0;
  flex: 0 1 320px;
}
.search svg {
  position: absolute;
  left: 10px;
  color: var(--muted);
}
.search input {
  padding-left: 34px;
  width: 100%;
}
p,
dl,
.error {
  margin: 0;
}
.machine {
  display: grid;
  gap: 8px 16px;
  grid-template-columns: repeat(auto-fit, minmax(min(135px, 100%), 1fr));
}
dt,
small,
code,
time {
  font-size: 12px;
}
dt,
small:not(.danger) {
  color: var(--muted);
}
small {
  display: block;
}
.warning {
  color: light-dark(#8d500d, #ffcd86);
}
.columns,
.node {
  display: grid;
  padding: 7px 10px;
  gap: 8px;
  grid-template-columns: 1.25fr 1.3fr 1.3fr 1fr;
  align-items: center;
}
.node > * {
  min-width: 0;
}
.columns {
  background: var(--subtle);
  color: var(--muted);
}
.node {
  background: var(--surface);
  border-top: 1px solid var(--line);
}
.nodes {
  border-radius: 6px;
  border: 1px solid var(--line);
}
.compact {
  display: none;
}
summary {
  width: fit-content;
  color: var(--link);
}
code {
  user-select: all;
}
pre {
  margin: 6px 0;
  padding: 8px 12px;
  border: 1px solid var(--line);
  background: var(--surface);
  border-radius: 6px;
  white-space: pre-wrap;
}
@container (max-width:680px) {
  .columns {
    display: none;
  }
  .node {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .compact {
    display: block;
  }
}
</style>
