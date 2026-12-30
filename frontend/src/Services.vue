<script setup lang="ts">
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'

import { computed, nextTick, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import {
  RefreshCw,
  Search,
  ChevronRight,
  TriangleAlert,
  Server,
  Boxes,
  Box,
  ArrowLeft,
  CircleAlert,
} from '@lucide/vue'
import { request, explain, type Project } from './api'
import { label } from './navigation'
import { t, translateError, locale } from './i18n'
import CellText from './CellText.vue'
defineOptions({ inheritAttrs: false })
const props = defineProps<{ project?: Project }>()
type Pod = {
  name: string
  phase: string
  ready: boolean
  ip: string
  node: string
  images: string[]
  restarts: number
  problems: string[]
}
type Workload = {
  name: string
  kind: string
  desired: number
  ready: number
  pods: Pod[]
  endpoints: string[]
  problems: string[]
}
type Namespace = {
  namespace: string
  workloads: Workload[]
  errors: string[]
  warnings: { object: string; reason: string; count: number; time: string }[]
}
const view = ref<{ observed_at: string; items: Namespace[] }>()
const pending = ref(false),
  error = ref(''),
  q = ref(''),
  ns = ref(''),
  state = ref(''),
  tab = ref<'services' | 'pods' | 'nodes' | 'events'>('services'),
  expanded = ref('')
const controller = new AbortController()
let timer: number
async function load() {
  if (pending.value || document.hidden) return
  pending.value = true
  try {
    view.value = await request(
      (props.project ? '/projects/' + props.project.id : '/admin') + '/services',
      { signal: controller.signal },
    )
    if (ns.value && !view.value?.items.some((space) => space.namespace === ns.value)) ns.value = ''
    error.value = ''
  } catch (e) {
    view.value = undefined
    error.value = explain(e)
  } finally {
    pending.value = false
  }
}
onMounted(() => {
  void load()
  timer = window.setInterval(load, 15000)
  document.addEventListener('visibilitychange', load)
})
onBeforeUnmount(() => {
  controller.abort()
  clearInterval(timer)
  document.removeEventListener('visibilitychange', load)
})
const spaces = computed(
  () => view.value?.items.filter((x) => !ns.value || x.namespace === ns.value) ?? [],
)
const statuses = {
  failed: '异常|Unhealthy',
  unknown: '数据不完整|Incomplete',
  succeeded: '正常|Ready',
  canceled: '已缩容|Scaled down',
  draining: '终止中|Terminating',
}
type Health = keyof typeof statuses
type ObservedPod = Pod & { key: string; namespace: string; owners: string[] }
const distinct = (values: string[]) => [...new Set(values.filter(Boolean))]
const unavailable = (p: Pod) => !p.ready && p.phase !== 'Terminating'
const podStatus = (p: Pod): Health =>
  p.phase === 'Terminating' ? 'draining' : p.ready ? 'succeeded' : 'failed'
const podReasons = (p: Pod) =>
  p.problems.length
    ? p.problems
    : unavailable(p)
      ? [p.phase === 'Running' ? label('未就绪|Not ready') : p.phase]
      : []
const objectKey = (namespace: string, kind: string, name: string) =>
  [namespace, kind, name].join('/')
const summary = (pods: Pod[]) => ({
  restarts: pods.reduce((sum, p) => sum + p.restarts, 0),
  issues: distinct(pods.filter(unavailable).flatMap(podReasons)),
})
const workloads = computed(() =>
  spaces.value.flatMap((space) =>
    space.workloads.map((w) => {
      const { restarts, issues } = summary(w.pods)
      const problem =
        w.problems.some((x) => x !== 'UnsupportedSelector') ||
        w.ready < w.desired ||
        w.pods.some(unavailable)
      const health: Health = problem
        ? 'failed'
        : space.errors.length || w.problems.length
          ? 'unknown'
          : w.desired === 0
            ? 'canceled'
            : 'succeeded'
      const reasons = distinct([...issues, ...w.problems])
      if (!reasons.length && w.ready < w.desired)
        reasons.push(label('就绪副本不足|Insufficient ready replicas'))
      if (health === 'unknown' && !reasons.length) reasons.push(...space.errors)
      return {
        ...w,
        key: objectKey(space.namespace, w.kind, w.name),
        namespace: space.namespace,
        health,
        reasons,
        restarts,
        nodes: distinct(w.pods.map((p) => p.node)),
      }
    }),
  ),
)
// A Pod can match multiple workload selectors. Count each namespace/name once.
const observed = computed(() => {
  const index = new Map<string, ObservedPod>()
  for (const w of workloads.value)
    for (const p of w.pods) {
      const key = objectKey(w.namespace, 'Pod', p.name)
      const previous = index.get(key)
      if (previous) previous.owners.push(w.key)
      else index.set(key, { ...p, key, namespace: w.namespace, owners: [w.key] })
    }
  return [...index.values()]
})
const nodes = computed(() => {
  const groups = new Map<string, ObservedPod[]>()
  for (const pod of observed.value) {
    if (!pod.node) continue
    const list = groups.get(pod.node) ?? []
    list.push(pod)
    groups.set(pod.node, list)
  }
  return [...groups].map(([name, pods]) => {
    const live = pods.filter((p) => p.phase !== 'Terminating')
    const health: Health = live.some(unavailable)
      ? 'failed'
      : live.length
        ? 'succeeded'
        : 'draining'
    return {
      name,
      pods,
      health,
      ready: live.filter((p) => p.ready).length,
      total: live.length,
      workloads: distinct(pods.flatMap((p) => p.owners)),
      ...summary(pods),
    }
  })
})
const warnings = computed(() =>
  spaces.value
    .flatMap((s) => s.warnings.map((w) => ({ ...w, ns: s.namespace })))
    .sort((a, b) => b.time.localeCompare(a.time)),
)
const tabs = computed(
  () =>
    [
      { id: 'services', text: '服务|Services', icon: Boxes, count: workloads.value.length },
      { id: 'pods', text: 'Pod|Pods', icon: Box, count: observed.value.length },
      { id: 'nodes', text: '节点|Nodes', icon: Server, count: nodes.value.length },
      {
        id: 'events',
        text: '告警事件|Warnings',
        icon: TriangleAlert,
        count: warnings.value.length,
      },
    ] as const,
)
const focus = ref<{
  from: 'services' | 'nodes'
  key: string
  name: string
  query: string
  status: string
  page: number
}>()
const match = (...values: unknown[]) =>
  !q.value.trim() || values.join(' ').toLowerCase().includes(q.value.trim().toLowerCase())
const matchPod = (p: Pod) => match(p.name, p.ip, p.phase, p.node, p.images, p.problems)
const services = computed(() =>
  workloads.value.filter(
    (w) => match(w.name, w.kind, w.namespace, w.reasons, w.endpoints) || w.pods.some(matchPod),
  ),
)
const serverRows = computed(() =>
  nodes.value.filter((n) => match(n.name, n.workloads) || n.pods.some(matchPod)),
)
const podRows = computed(() =>
  observed.value
    .filter((p) => {
      const target = focus.value
      if (
        target &&
        !(target.from === 'services' ? p.owners.includes(target.key) : p.node === target.key)
      )
        return false
      return match(p.namespace, p.owners) || matchPod(p)
    })
    .map((p) => ({ ...p, health: podStatus(p) })),
)
const events = computed(() => warnings.value.filter((w) => match(w.object, w.ns, w.reason)))
const selected = computed(() =>
  tab.value === 'nodes' ? serverRows.value : tab.value === 'pods' ? podRows.value : services.value,
)
const visibleStatuses = computed(() =>
  Object.entries(statuses).filter(
    ([key]) => state.value === key || selected.value.some((r) => r.health === key),
  ),
)
const failed = computed(() => selected.value.filter((r) => r.health === 'failed').length)
const include = (r: { health: Health }) => !state.value || r.health === state.value
const order = Object.keys(statuses)
const priority = (a: { health: Health }, b: { health: Health }) =>
  order.indexOf(a.health) - order.indexOf(b.health)
const filters = [tab, q, ns, state, focus]
const {
  pageRows: servicePage,
  pageNumber: serviceNumber,
  pageCount: servicePages,
} = useLocalPages(() => services.value.filter(include).sort(priority), filters)
const {
  pageRows: nodePage,
  pageNumber: nodeNumber,
  pageCount: nodePages,
} = useLocalPages(() => serverRows.value.filter(include).sort(priority), filters)
const {
  pageRows: podPage,
  pageNumber: podNumber,
  pageCount: podPages,
} = useLocalPages(() => podRows.value.filter(include).sort(priority), filters)
const {
  pageRows: eventPage,
  pageNumber: eventNumber,
  pageCount: eventPages,
} = useLocalPages(() => events.value, filters)
const stamp = (s: string) => (s.startsWith('0001') ? '—' : new Date(s).toLocaleString(locale.value))
watch([tab, ns, q, state, podNumber], () => {
  expanded.value = ''
})
watch(ns, () => {
  focus.value = undefined
})
function change(next: typeof tab.value) {
  tab.value = next
  state.value = q.value = ''
  focus.value = undefined
}
function inspect(from: 'services' | 'nodes', key: string, name: string) {
  focus.value = {
    from,
    key,
    name,
    query: q.value,
    status: state.value,
    page: from === 'services' ? serviceNumber.value : nodeNumber.value,
  }
  tab.value = 'pods'
  state.value = q.value = ''
}
async function back() {
  const target = focus.value
  if (!target) return
  change(target.from)
  state.value = target.status
  q.value = target.query
  await nextTick()
  const number = target.from === 'services' ? serviceNumber : nodeNumber
  number.value = target.page
}
function clear() {
  state.value = q.value = ns.value = ''
  focus.value = undefined
}
const searchLabel = computed(() =>
  label(
    tab.value === 'events'
      ? '搜索对象或原因|Search objects or reasons'
      : '搜索服务、节点、Pod 或异常|Service, node, Pod or error',
  ),
)
</script>
<template>
  <div class="runtime">
    <div class="bar">
      <h2>{{ label(project ? '服务状态|Service health' : '平台服务|Platform services') }}</h2>
      <div class="actions">
        <small v-if="view">{{ label('采集于|Observed') }} {{ stamp(view.observed_at) }}</small>
        <button :disabled="pending" @click="load"><RefreshCw />{{ label('刷新|Refresh') }}</button>
      </div>
    </div>
    <p v-if="error" role="alert" class="error">{{ translateError(error) }}</p>
    <p v-else-if="!view">{{ t('shell.loading') }}</p>
    <section v-else-if="!view.items.length" class="card empty">
      <Server />
      <h2>{{ label('尚未关联监控命名空间|No monitored namespace linked') }}</h2>
      <p>
        {{
          label(
            '请联系运维人员配置项目与命名空间的只读关联。|Ask the operator to bind an authorized namespace to this project.',
          )
        }}
      </p>
    </section>
    <template v-else>
      <nav class="views" :aria-label="label('运行状态视图|Runtime views')">
        <button
          v-for="item in tabs"
          :key="item.id"
          :aria-pressed="tab === item.id"
          @click="change(item.id)"
        >
          <component :is="item.icon" />{{ label(item.text) }}<span>{{ item.count }}</span>
        </button>
      </nav>
      <template v-for="space in spaces" :key="space.namespace">
        <p v-if="space.errors.length" role="alert" class="error">
          {{ space.namespace }} · {{ label('采集不完整|Incomplete collection') }} ·
          {{ space.errors.join(' · ') }}
        </p>
      </template>
      <div v-if="focus" class="scope">
        <button class="text" @click="back">
          <ArrowLeft />{{
            label(
              focus.from === 'services' ? '返回服务|Back to services' : '返回节点|Back to nodes',
            )
          }}
        </button>
        <strong>{{ focus.name }}</strong>
      </div>
      <div class="filters">
        <label class="search"
          ><Search /><input
            type="search"
            v-model="q"
            :aria-label="searchLabel"
            :placeholder="searchLabel"
        /></label>
        <select v-searchable v-model="ns" :aria-label="label('命名空间|Namespace')">
          <option value="">{{ label('全部命名空间|All namespaces') }}</option>
          <option v-for="s in view.items" :key="s.namespace">{{ s.namespace }}</option>
        </select>
        <template v-if="tab !== 'events'">
          <select v-searchable v-model="state" :aria-label="label('状态|Status')">
            <option value="">{{ label('全部状态|All statuses') }}</option>
            <option v-for="[key, text] in visibleStatuses" :key="key" :value="key">
              {{ label(text) }}
            </option>
          </select>
          <button
            class="issues"
            :aria-pressed="state === 'failed'"
            @click="state = state === 'failed' ? '' : 'failed'"
          >
            <CircleAlert :class="{ danger: failed }" />{{ label('仅异常|Issues only') }}
            <b>{{ failed }}</b>
          </button>
        </template>
      </div>
      <p class="note" v-if="tab === 'nodes'">
        {{
          label(
            '按已调度的 Pod 汇总，仅反映当前命名空间范围内的 Pod 就绪情况。|Grouped by scheduled Pods. Readiness covers only observed Pods in the selected namespaces.',
          )
        }}
      </p>
      <section v-if="tab === 'services' && servicePage.length" class="card records-list services">
        <div class="record labels">
          <span>{{ label('服务 / 命名空间|Service / namespace') }}</span><span>{{
            label('状态|Health')
          }}</span>
          <span>{{ label('就绪 / 期望|Ready / desired') }}</span><span>{{
            label('节点|Nodes')
          }}</span>
          <span>{{ label('重启|Restarts') }}</span><span>{{ label('异常原因|Reason') }}</span
          ><span>Pod</span>
        </div>
        <article
          v-for="r in servicePage"
          :key="r.key"
          class="record"
          :class="{ issue: r.health === 'failed' }"
        >
          <div>
            <strong><CellText :text="r.name" /></strong
            ><small><CellText :text="r.namespace + ' · ' + r.kind" /></small>
          </div>
          <span class="badge" :class="r.health">{{ label(statuses[r.health]) }}</span>
          <span class="replicas"
            >{{ r.ready }} / {{ r.desired }}
            <small class="mobile-label">{{ label('就绪|ready') }}</small></span
          >
          <CellText :text="r.nodes.join(', ') || '—'" />
          <span
            >{{ r.restarts }}
            <small class="mobile-label">{{ label('次重启|restarts') }}</small></span
          >
          <CellText
            :class="{ danger: r.health === 'failed' }"
            :text="r.reasons.join(' · ') || '—'"
          />
          <button
            class="text drill"
            @click="inspect('services', r.key, r.namespace + ' / ' + r.name)"
          >
            {{ label('查看|View') }}<span class="mobile-label"> Pod</span> <ChevronRight />
          </button>
        </article>
      </section>
      <section v-else-if="tab === 'nodes' && nodePage.length" class="card records-list nodes">
        <div class="record labels">
          <span>{{ label('节点名称|Node') }}</span
          ><span>{{ label('Pod 状态|Pod health') }}</span
          ><span>{{ label('就绪 / 活跃|Ready / active') }}</span
          ><span>{{ label('服务|Services') }}</span
          ><span>{{ label('重启|Restarts') }}</span
          ><span>{{ label('异常原因|Reason') }}</span
          ><span>Pod</span>
        </div>
        <article
          v-for="r in nodePage"
          :key="r.name"
          class="record"
          :class="{ issue: r.health === 'failed' }"
        >
          <strong><CellText :text="r.name" /></strong>
          <span class="badge" :class="r.health">{{ label(statuses[r.health]) }}</span>
          <span>{{ r.ready }} / {{ r.total }} <small class="mobile-label">Pod</small></span>
          <span
            >{{ r.workloads.length }}
            <small class="mobile-label">{{ label('个服务|services') }}</small></span
          >
          <span
            >{{ r.restarts }}
            <small class="mobile-label">{{ label('次重启|restarts') }}</small></span
          >
          <CellText
            :class="{ danger: r.health === 'failed' }"
            :text="r.issues.join(' · ') || '—'"
          />
          <button class="text drill" @click="inspect('nodes', r.name, r.name)">
            {{ label('查看|View') }}<span class="mobile-label"> Pod</span> <ChevronRight />
          </button>
        </article>
      </section>
      <template v-else-if="tab === 'pods' && (podPage.length || focus)">
        <div class="endpoint" v-if="focus?.from === 'services'">
          <template v-for="w in workloads.filter((w) => w.key === focus?.key)" :key="w.key">
            <span>{{ w.kind }} · {{ w.ready }} / {{ w.desired }} {{ label('就绪|ready') }}</span>
            <code>{{
              w.endpoints.join(' · ') || label('无关联 Service|No matching Service')
            }}</code>
            <span class="danger" v-if="w.problems.length">{{ w.problems.join(' · ') }}</span>
          </template>
        </div>
        <section class="card records-list pods" v-if="podPage.length">
          <div class="record labels">
            <span>{{ label('Pod / 命名空间|Pod / namespace') }}</span><span>{{
              label('状态|Health')
            }}</span>
            <span>{{ label('节点 / IP|Node / IP') }}</span><span>{{ label('重启|Restarts') }}</span>
            <span>{{ label('异常 / 历史原因|Issues / history') }}</span><span>{{
              label('详情|Details')
            }}</span>
          </div>
          <article v-for="r in podPage" :key="r.key">
            <div class="record" :class="{ issue: r.health === 'failed' }">
              <div>
                <strong><CellText :text="r.name" /></strong><small>{{ r.namespace }}</small>
              </div>
              <div>
                <span class="badge" :class="r.health">{{ label(statuses[r.health]) }}</span
                ><small v-if="r.phase !== 'Terminating'">{{ r.phase }}</small>
              </div>
              <div>
                <CellText :text="r.node || label('尚未调度|Not scheduled')" /><small>{{
                  r.ip || '—'
                }}</small>
              </div>
              <span
                >{{ r.restarts }}
                <small class="mobile-label">{{ label('次重启|restarts') }}</small></span
              >
              <CellText
                :class="{ danger: r.health === 'failed' }"
                :text="podReasons(r).join(' · ') || '—'"
              />
              <button
                class="text drill"
                :aria-expanded="expanded === r.key"
                :aria-label="label('Pod 详情|Pod details') + ' ' + r.name"
                @click="expanded = expanded === r.key ? '' : r.key"
              >
                <ChevronRight />
              </button>
            </div>
            <div v-if="expanded === r.key" class="details">
              <small>Pod</small><strong>{{ r.name }}</strong>
              <small>{{ label('工作负载|Workloads') }}</small>
              <div>
                <code v-for="owner in r.owners" :key="owner">{{ owner }}</code>
              </div>
              <small>{{ label('节点 / IP|Node / IP') }}</small>
              <div>{{ r.node || label('尚未调度|Not scheduled') }} · {{ r.ip || '—' }}</div>
              <small>{{ label('容器镜像|Images') }}</small>
              <div>
                <code v-for="(img, i) in r.images" :key="i">{{ img }}</code>
              </div>
              <template v-if="r.problems.length"
                ><small>{{ label('诊断记录|Diagnostics') }}</small
                ><strong :class="{ danger: r.health === 'failed' }">{{
                  r.problems.join(' · ')
                }}</strong></template
              >
            </div>
          </article>
        </section>
        <p class="card empty" v-else>{{ label('没有匹配的 Pod|No matching Pods') }}</p>
      </template>
      <section v-else-if="tab === 'events' && eventPage.length" class="card records-list warnings">
        <div class="record labels">
          <span>{{ label('最近发生|Last seen') }}</span
          ><span>{{ label('对象|Object') }}</span
          ><span>{{ label('原因|Reason') }}</span
          ><span>{{ label('次数|Count') }}</span>
        </div>
        <article class="record" v-for="(w, i) in eventPage" :key="i">
          <time>{{ stamp(w.time) }}</time>
          <div>
            <CellText :text="w.object" /><small>{{ w.ns }}</small>
          </div>
          <strong class="danger">{{ w.reason }}</strong><span>{{
            w.count ? '× ' + w.count : '—'
          }}</span>
        </article>
      </section>
      <section class="card empty" v-else>
        <p>
          {{
            label(
              tab === 'events'
                ? '没有匹配的告警事件|No matching warnings'
                : tab === 'nodes'
                  ? '没有匹配的节点|No matching nodes'
                  : tab === 'pods'
                    ? '没有匹配的 Pod|No matching Pods'
                    : '没有匹配的服务|No matching services',
            )
          }}
        </p>
        <button v-if="ns || state || q" @click="clear">
          {{ label('清除筛选|Clear filters') }}
        </button>
      </section>
      <ListPager v-if="tab === 'services'" v-model="serviceNumber" :pages="servicePages" />
      <ListPager v-else-if="tab === 'nodes'" v-model="nodeNumber" :pages="nodePages" />
      <ListPager v-else-if="tab === 'pods'" v-model="podNumber" :pages="podPages" />
      <ListPager v-else v-model="eventNumber" :pages="eventPages" />
    </template>
  </div>
</template>
<style scoped>
.runtime {
  container: runtime / inline-size;
  font-variant-numeric: tabular-nums;
  --narrow: minmax(0, 1.2fr) minmax(0, 1fr);
}
.views,
.scope,
.filters,
.endpoint {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 14px;
}
.views {
  gap: 4px 14px;
  border-bottom: 1px solid var(--line);
}
.views button {
  border: 0;
  background: none;
  color: var(--muted);
  border-radius: 0;
  padding: 8px 4px;
  border-bottom: 2px solid transparent;
}
.views span {
  border-radius: 6px;
  background: var(--subtle);
  padding: 0 6px;
  font-size: 12px;
}
.views button[aria-pressed='true'] {
  border-color: var(--accent);
  color: var(--link);
}
.views button[aria-pressed='true'] span,
.issues[aria-pressed='true'] {
  background: var(--active);
  color: var(--active-text);
}
.filters select {
  width: auto;
  min-width: 0;
  max-width: min(210px, 100%);
}
.filters .search {
  width: min(300px, 100%);
}
.filters .search svg {
  top: 10px;
}
.issues {
  margin-left: auto;
}
.note,
.endpoint {
  font-size: 13px;
  color: var(--muted);
  margin: 0 0 12px;
}
.services,
.nodes {
  --columns: 1.7fr minmax(94px, 1fr) 1fr 1.2fr minmax(58px, 0.6fr) 1.4fr 66px;
}
.pods {
  --columns: 1.9fr minmax(95px, 1fr) 1.3fr 62px 1.5fr 52px;
}
.warnings {
  --columns: 1.2fr 1.8fr 1.2fr auto;
}
small,
code {
  display: block;
  font-size: 12px;
}
.record {
  font-size: 13px;
}
.record.issue {
  box-shadow: inset 3px 0 light-dark(#dc576a, #ff8896);
}
.drill {
  gap: 2px;
}
.drill svg {
  width: 16px;
}
.drill[aria-expanded='true'] svg {
  transform: rotate(90deg);
}
.details {
  background: var(--canvas);
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 8px 20px;
  padding: 16px;
  font-size: 13px;
}
.mobile-label {
  display: none;
}
@container runtime (max-width:720px) {
  .filters .search,
  .filters .search input {
    width: 100%;
  }
  .filters select {
    flex: 1 1 125px;
    max-width: 100%;
  }
  .filters select:first-of-type {
    flex-grow: 1.4;
  }
  .views {
    gap: 4px 10px;
  }
  .views button {
    font-size: 13px;
  }
  .views svg {
    display: none;
  }
}
@container (max-width:680px) {
  .record .mobile-label {
    display: inline;
  }
  .record {
    min-width: 0;
  }
  .record .badge {
    white-space: normal;
  }
  .record > :nth-child(even) {
    max-width: 100%;
  }
  .record > :nth-child(even) {
    justify-self: end;
    text-align: right;
  }
  .record .drill {
    grid-column: 2;
    grid-row: 3;
  }
  .services .record > :nth-child(6),
  .nodes .record > :nth-child(6) {
    grid-column: 1/-1;
    text-align: left;
    justify-self: start;
  }
  .details {
    grid-template-columns: 1fr;
    gap: 3px;
  }
  .details small {
    margin-top: 5px;
  }
}
</style>
