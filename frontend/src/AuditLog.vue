<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { RefreshCw, Search } from '@lucide/vue'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { useFilteredPages } from './useFilteredPages'
import CellText from './CellText.vue'

defineOptions({ inheritAttrs: false })
interface AuditEvent {
  id: string
  actor_name: string
  actor_id: string
  operation: string
  status: number
  request_id: string
  created_at: string
}
const columns = [
  '时间|Time',
  '操作者|Actor',
  '操作|Operation',
  '状态码|Status',
  '请求编号|Request ID',
]
const query = ref(''),
  status = ref(''),
  method = ref(''),
  days = ref('')
const anchor = ref(Date.now())
watch(
  days,
  () => {
    anchor.value = Date.now()
  },
  { flush: 'sync' },
)
const since = computed(() =>
  days.value ? new Date(anchor.value - Number(days.value) * 86400000).toISOString() : '',
)
const {
  items: events,
  pageNumber,
  loading: pending,
  error,
  next,
  previous,
  filtered,
  refresh: reload,
  load,
} = useFilteredPages<AuditEvent>('/audit_events', () => ({
  q: query.value,
  status: status.value,
  method: method.value,
  since: since.value,
}))
function refresh() {
  const now = Date.now()
  // Keep the cutoff fixed while paging. A manual refresh starts a new window.
  if (days.value && anchor.value !== now) anchor.value = now
  else void reload()
}
function poll() {
  // Do not move rows under someone reading a filtered or historical result.
  if (
    !document.hidden &&
    !pending.value &&
    !previous.value &&
    !filtered.value &&
    !window.scrollY &&
    !window.getSelection()?.toString()
  )
    void load('poll')
}
let timer: number | undefined
onMounted(() => {
  timer = window.setInterval(poll, 30000)
  document.addEventListener('visibilitychange', poll)
})
onBeforeUnmount(() => {
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', poll)
})
const date = (s: string) =>
  new Date(s).toLocaleString(locale.value, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  })
</script>

<template>
  <div class="bar">
    <h2 id="audit-title">{{ label('平台审计日志|Platform audit log') }}</h2>
    <button :disabled="pending" @click="refresh()"><RefreshCw />{{ label('刷新|Refresh') }}</button>
  </div>
  <div class="record-filters">
    <label
      ><Search /><input
        type="search"
        maxlength="200"
        v-model="query"
        :aria-label="label('搜索审计日志|Search audit log')"
        :placeholder="label('搜索审计日志|Search audit log')"
        :title="label('操作、操作者、状态码或请求编号|Operation, actor, status or request ID')"
    /></label>
    <select v-searchable v-model="method" :aria-label="label('请求方法|Method')">
      <option value="">{{ label('全部方法|All methods') }}</option>
      <option v-for="v in ['GET', 'POST', 'PATCH', 'DELETE']" :key="v">{{ v }}</option>
    </select>
    <select v-searchable v-model="status" :aria-label="label('状态码|Status code')">
      <option value="">{{ label('全部状态|All statuses') }}</option>
      <option v-for="v in ['2xx', '3xx', '4xx', '5xx']" :key="v">{{ v }}</option>
    </select>
    <select v-searchable v-model="days" :aria-label="label('时间范围|Time range')">
      <option value="">{{ label('全部时间|All time') }}</option>
      <option value="1">{{ label('近 24 小时|24 hours') }}</option>
      <option value="7">{{ label('近 7 天|7 days') }}</option>
      <option value="30">{{ label('近 30 天|30 days') }}</option>
    </select>
    <button v-if="filtered" class="text" @click="query = method = status = days = ''">
      {{ label('重置|Reset') }}
    </button>
  </div>
  <p v-if="error" role="alert" class="error">{{ translateError(error) }}</p>
  <template v-else>
    <section class="card records">
      <table v-if="events.length" aria-labelledby="audit-title">
        <thead>
          <tr>
            <th v-for="h in columns" :key="h" scope="col">{{ label(h) }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="e in events" :key="e.id">
            <td class="at">
              <time :datetime="e.created_at">{{ date(e.created_at) }}</time>
            </td>
            <td class="actor">
              <CellText :text="[e.actor_name, '#' + e.actor_id].filter(Boolean).join(' ')" />
            </td>
            <td class="operation">
              <code><CellText :text="e.operation" /></code>
            </td>
            <td class="status">
              <span class="badge" :class="e.status >= 400 ? 'failed' : 'succeeded'">{{
                e.status
              }}</span>
            </td>
            <td class="request">
              <code><CellText :text="e.request_id" /></code>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty" role="status">
        {{
          pending
            ? t('shell.loading')
            : label(filtered ? '没有匹配的记录|No matching events' : '暂无审计记录|No audit events')
        }}
      </p>
    </section>
    <div class="actions" v-if="next || previous">
      <button :disabled="pending || !previous" @click="load('previous')">
        {{ t('workspace.previous') }}</button><span class="page-index" aria-current="page">{{
        t('workspace.page', { n: pageNumber })
      }}</span>
      <button :disabled="pending || !next" @click="load('next')">{{ t('workspace.next') }}</button>
    </div>
  </template>
</template>
<style scoped>
.bar {
  margin-bottom: 8px;
}

.records {
  container: audit / inline-size;
}
table {
  border-collapse: collapse;
  table-layout: fixed;
  width: 100%;
  text-align: left;
  font-size: 13px;
  font-variant-numeric: tabular-nums;
}
th,
td {
  text-align: start;
  padding: 8px 12px;
}
th {
  background: var(--subtle);
  font-weight: 500;
  color: var(--muted);
}
th:first-child {
  width: 180px;
}
th:nth-child(2) {
  width: 126px;
}
th:nth-child(4) {
  width: 76px;
}
th:last-child {
  width: 23%;
}
tbody tr {
  border-top: 1px solid var(--line);
}
tbody tr:hover,
tbody tr:focus-within {
  background: var(--canvas);
}
code {
  display: block;
  font-size: 12px;
}
.request {
  color: var(--muted);
}
.badge {
  padding: 2px 8px;
  font-size: 12px;
}
@media (max-width: 380px) {
  .record-filters select {
    padding-inline: 2px;
    font-size: 12px;
  }
}
@container audit (max-width: 720px) {
  thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
  table,
  tbody {
    display: block;
  }
  tbody tr {
    display: grid;
    grid-template-columns: 134px minmax(0, 1fr) 44px;
    grid-template-areas: 'operation operation status' 'at actor actor' 'request request request';
    padding: 7px 12px;
    gap: 2px 10px;
    align-items: center;
    line-height: 1.25;
  }
  tbody tr:first-child {
    border: 0;
  }
  td {
    padding: 0;
    min-width: 0;
  }
  .at {
    grid-area: at;
    font-size: 11px;
  }
  .at time,
  .actor,
  .request code {
    font-size: 11px;
    color: var(--muted);
  }
  .operation {
    grid-area: operation;
  }
  .actor {
    grid-area: actor;
    text-align: end;
  }
  .status {
    grid-area: status;
    text-align: end;
  }
  .request {
    grid-area: request;
    font-size: 11px;
  }
}
</style>
