<script setup lang="ts">
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'

import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { RefreshCw, Search, ChevronRight, TriangleAlert, Server } from '@lucide/vue'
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
  tab = ref('services'),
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
const match = (x: unknown) => JSON.stringify(x).toLowerCase().includes(q.value.trim().toLowerCase())
const workloads = computed(() =>
  spaces.value.flatMap((space) =>
    space.workloads.map((w) => ({
      ...w,
      namespace: space.namespace,
      key: space.namespace + '/' + w.kind + '/' + w.name,
      health: space.errors.length
        ? 'unknown'
        : w.problems.length ||
            w.ready < w.desired ||
            w.pods.some((p) => !p.ready && p.phase !== 'Terminating')
          ? 'failed'
          : w.desired === 0
            ? 'canceled'
            : 'succeeded',
      restarts: w.pods.reduce((sum, p) => sum + p.restarts, 0),
      nodes: [...new Set(w.pods.map((p) => p.node).filter(Boolean))],
    })),
  ),
)
const statuses: Record<string, string> = {
  succeeded: '正常|Ready',
  failed: '异常|Unhealthy',
  canceled: '已缩容|Scaled down',
  unknown: '数据不完整|Incomplete',
}
const rows = computed(() =>
  workloads.value.filter((r) => (!state.value || r.health === state.value) && match(r)),
)
const warnings = computed(() =>
  spaces.value
    .flatMap((s) => s.warnings.map((w) => ({ ...w, ns: s.namespace })))
    .filter(match)
    .sort((a, b) => b.time.localeCompare(a.time)),
)
const {
  pageRows: services,
  pageNumber: servicePage,
  pageCount: servicePages,
} = useLocalPages(() => rows.value, [tab, q, ns, state])
const {
  pageRows: events,
  pageNumber: eventPage,
  pageCount: eventPages,
} = useLocalPages(() => warnings.value, [tab, q, ns])
const {
  pageRows: pods,
  pageNumber: podPage,
  pageCount: podPages,
} = useLocalPages(
  () => services.value.find((r) => r.key === expanded.value)?.pods ?? [],
  [expanded, servicePage, q, ns, state],
  10,
)
const stamp = (s: string) => (s.startsWith('0001') ? '—' : new Date(s).toLocaleString(locale.value))
</script>
<template>
  <div class="bar">
    <h2>{{ label(project ? '服务状态|Service health' : '平台服务|Platform services') }}</h2>
    <div class="actions">
      <small v-if="view">{{ label('采集于|Observed') }} {{ stamp(view.observed_at) }}</small
      ><button :disabled="pending" @click="load"><RefreshCw />{{ label('刷新|Refresh') }}</button>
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
    <div class="bar filters">
      <div class="actions">
        <button :aria-pressed="tab === 'services'" @click="tab = 'services'">
          {{ label('服务|Services') }} · {{ workloads.length }}
        </button>
        <button :aria-pressed="tab === 'events'" @click="tab = 'events'">
          <TriangleAlert />{{ label('告警事件|Warnings') }} · {{ warnings.length }}
        </button>
      </div>
      <div class="actions">
        <label class="search"
          ><Search /><input
            type="search"
            v-model="q"
            :placeholder="label('服务、节点、Pod、错误|Service, node, Pod, error')"
        /></label>
        <select v-searchable v-model="ns" :aria-label="label('命名空间|Namespace')">
          <option value="">{{ label('全部命名空间|All namespaces') }}</option>
          <option v-for="s in view.items" :key="s.namespace">{{ s.namespace }}</option>
        </select>
        <select
          v-searchable
          v-if="tab === 'services'"
          v-model="state"
          :aria-label="label('状态|Status')"
        >
          <option value="">{{ label('全部状态|All statuses') }}</option>
          <option v-for="(v, k) in statuses" :key="k" :value="k">{{ label(v) }}</option>
        </select>
      </div>
    </div>
    <template v-for="space in spaces" :key="space.namespace"
      ><p v-if="space.errors.length" role="alert" class="error">
        {{ space.namespace }} · {{ label('采集失败|Collection failed') }} ·
        {{ space.errors.join(' · ') }}
      </p></template
    >
    <section v-if="tab === 'services' && rows.length" class="card records-list services">
      <div class="record labels">
        <span>{{ label('服务 / 命名空间|Service / namespace') }}</span
        ><span>{{ label('状态|Health') }}</span
        ><span>Pod</span><span>{{ label('节点|Nodes') }}</span
        ><span>{{ label('重启|Restarts') }}</span
        ><span>{{ label('异常原因|Reason') }}</span>
      </div>
      <article v-for="r in services" :key="r.key">
        <button
          class="record workload"
          :aria-expanded="expanded === r.key"
          @click="expanded = expanded === r.key ? '' : r.key"
        >
          <span class="service-name"
            ><ChevronRight /><span
              ><strong><CellText :text="r.name" /></strong><small>{{ r.namespace }}</small></span
            ></span
          >
          <span
            ><span :class="['badge', r.health]">{{ label(statuses[r.health]) }}</span></span
          >
          <span>{{ r.ready }} / {{ r.desired }} <small>Pod</small></span>
          <CellText :text="r.nodes.join(', ') || '—'" />
          <span
            >{{ r.restarts }} <small class="narrow">{{ label('次重启|restarts') }}</small></span
          >
          <CellText
            :text="
              [...new Set([...r.problems, ...r.pods.flatMap((p) => p.problems)])].join(' · ') || '—'
            "
          />
        </button>
        <div v-if="expanded === r.key" class="details">
          <strong>{{ r.kind }} / {{ r.name }}</strong> ·
          {{ r.endpoints.join(' · ') || label('无关联 Service|No matching Service') }}
          <div class="pod" v-for="p in pods" :key="p.name">
            <div>
              <strong>{{ p.name }}</strong
              ><small>{{ p.node || label('尚未调度|Not scheduled') }} · {{ p.ip || '—' }}</small>
            </div>
            <div>
              {{ p.phase }} · {{ label(p.ready ? '就绪|Ready' : '未就绪|Not ready')
              }}<small>{{ label('重启|Restarts') }} {{ p.restarts }}</small>
            </div>
            <div>
              <code v-for="img in p.images" :key="img">{{ img }}</code
              ><span class="danger" v-if="p.problems.length">{{ p.problems.join(' · ') }}</span>
            </div>
          </div>
          <ListPager v-model="podPage" :pages="podPages" />
          <p v-if="!r.pods.length">{{ label('没有匹配的 Pod|No matching Pods') }}</p>
        </div>
      </article>
    </section>
    <section v-else-if="tab === 'events' && warnings.length" class="card records-list warnings">
      <div class="record labels">
        <span>{{ label('最近发生|Last seen') }}</span
        ><span>{{ label('对象|Object') }}</span
        ><span>{{ label('原因|Reason') }}</span
        ><span>{{ label('次数|Count') }}</span>
      </div>
      <div class="record" v-for="(w, i) in events" :key="i">
        <time>{{ stamp(w.time) }}</time
        ><span
          >{{ w.object }}<small>{{ w.ns }}</small></span
        ><strong class="danger">{{ w.reason }}</strong
        ><span>× {{ w.count || 1 }}</span>
      </div>
    </section>
    <p v-else class="card empty">
      {{
        label(
          tab === 'events'
            ? '未发现匹配的告警事件|No matching warnings'
            : '未发现匹配的服务|No matching services',
        )
      }}
    </p>
    <ListPager v-if="tab === 'services'" v-model="servicePage" :pages="servicePages" />
    <ListPager v-else v-model="eventPage" :pages="eventPages" />
  </template>
</template>
<style scoped>
.filters select {
  width: auto;
  max-width: 100%;
  min-width: 0;
}
.filters button[aria-pressed='true'] {
  background: var(--active);
  color: var(--active-text);
  border-color: transparent;
}
.services {
  --columns: 1.6fr 1fr 0.8fr 1.3fr 0.65fr 1.3fr;
}
.warnings {
  --columns: 1.2fr 1.8fr 1.2fr 0.5fr;
}
.workload {
  border: 0;
  border-radius: 0;
  width: 100%;
  text-align: left;
  font-weight: 400;
  background: transparent;
  color: var(--ink);
  border-bottom: 1px solid var(--line);
}
.workload[aria-expanded='true'] {
  background: var(--subtle);
}
.service-name {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.service-name > span {
  min-width: 0;
}
.service-name svg {
  flex: none;
  width: 15px;
}
.workload[aria-expanded='true'] svg {
  transform: rotate(90deg);
}
small,
code {
  display: block;
}
small {
  font-size: 12px;
}
code {
  overflow-wrap: anywhere;
}
.details {
  background: var(--canvas);
  padding: 14px 20px;
  font-size: 13px;
}
.pod {
  display: grid;
  grid-template-columns: 1fr 0.7fr 1.4fr;
  gap: 16px;
  padding: 12px 0;
  border-top: 1px solid var(--line);
  margin-top: 10px;
}
.narrow {
  display: none;
}
@container (max-width:680px) {
  .services .workload,
  .warnings .record {
    grid-template-columns: 1.35fr 1fr;
    gap: 6px;
  }
  .pod {
    grid-template-columns: 1fr;
    gap: 6px;
  }
  .narrow {
    display: inline;
  }
  .workload > :nth-child(even) {
    text-align: right;
  }
}
</style>
