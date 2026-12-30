<script setup lang="ts">
import { useListValue } from './useListState'
import ListPager from './ListPager.vue'
import { useCursorPages } from './useCursorPages'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { CheckCheck, Plus, RefreshCw, Search, Trash2, ArrowUpRight } from '@lucide/vue'
import { ApiError, explain, mutation, request, type User } from './api'
import { t, locale, translateError } from './i18n'
import { label } from './navigation'
import Modal from './Modal.vue'
import CellText from './CellText.vue'
import AdminList from './AdminList.vue'
import AnnouncementBody from './AnnouncementBody.vue'
import AnnouncementEditor from './AnnouncementEditor.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ me: User }>()
const categories = {
  all: '全部消息|All messages',
  unread: '未读|Unread',
  announcement: '公告|Announcements',
  approval: '待审批|Pending reviews',
  review: '申请结果|Request outcomes',
  build: '构建|Builds',
  deployment: '部署|Deployments',
}
type Category = Exclude<keyof typeof categories, 'all' | 'unread'>
interface Notice {
  key: string
  id: string
  category: Category
  project_id: string
  project_name: string
  status: string
  action: string
  title: string
  body: string
  format?: 'plain' | 'markdown'
  read: boolean
  can_withdraw: boolean
  created_at: string
}
interface Page {
  items: Notice[]
  next_cursor: string
  unread: number
  managed_projects: { id: string; name: string }[]
}
const outcomes: Record<string, string> = {
  approved: '发布已批准|Release approved',
  rejected: '发布已驳回|Release rejected',
  withdrawn: '发布申请已撤回|Release request withdrawn',
  expired: '发布申请已过期|Release request expired',
}
function subject(n: Notice) {
  if (n.category === 'announcement') return n.title
  const names = {
    approval: '发布待审批|Review requested',
    review: outcomes[n.status] ?? categories.review,
    build: n.status === 'succeeded' ? '构建成功|Build succeeded' : '构建失败|Build failed',
    deployment:
      n.action === 'rollback'
        ? n.status === 'succeeded'
          ? '回退成功|Rollback succeeded'
          : '回退失败|Rollback failed'
        : n.status === 'succeeded'
          ? '部署成功|Deployment succeeded'
          : '部署失败|Deployment failed',
  }
  return label(names[n.category]) + ' #' + n.id
}
function target(n: Notice) {
  const routes = {
    approval: 'inbox',
    review: 'requests',
    build: 'runs',
    deployment: 'deployments',
    announcement: 'home',
  }
  const base = '/projects/' + n.project_id + '/' + routes[n.category]
  if (n.category === 'announcement') return base
  return base + '?q=%23' + n.id + (n.category === 'build' ? '&inspect=' + n.id : '')
}
const heading = '消息中心|Message center'
const category = useListValue<keyof typeof categories>('category', 'all')
const search = useListValue<string>('search', '')
const page = ref<Page>()
const history = useCursorPages('records')
const selected = ref<Notice>()
const composing = ref(false)
const confirm = ref(false)
const busy = ref(false)
const loading = ref(false)
const error = ref('')
const removedApproval = ref(false)
const formError = ref('')
const submit = mutation()
const canPublish = computed(() => props.me.is_admin || !!page.value?.managed_projects.length)
let timer: number | undefined
let read: AbortController | undefined
let generation = 0

function source(n: Notice) {
  return n.project_name || label('平台公告|Platform announcement')
}
function date(n: Notice) {
  return new Date(n.created_at).toLocaleString(locale.value, { hourCycle: 'h23' })
}
function updateCount(count: number) {
  window.dispatchEvent(new CustomEvent('notice-count', { detail: { user: props.me.id, count } }))
}
function stop() {
  window.clearTimeout(timer)
  read?.abort()
  loading.value = false
}
function schedule() {
  window.clearTimeout(timer)
  if (!document.hidden && !busy.value && !composing.value && !selected.value)
    timer = window.setTimeout(load, 30000)
}
async function load() {
  stop()
  loading.value = true
  removedApproval.value = false
  read = new AbortController()
  const { signal } = read
  const params = new URLSearchParams()
  if (category.value !== 'all') params.set('category', category.value)
  if (search.value.trim()) params.set('q', search.value.trim())
  const cursor = history.cursor.value
  if (cursor) params.set('cursor', cursor)
  try {
    const result = await request<Page>('/notices' + (params.size ? '?' + params : ''), { signal })
    if (signal.aborted) return
    if (!history.accept(result)) {
      page.value = undefined
      await load()
      return
    }
    page.value = result
    updateCount(result.unread)
    error.value = ''
  } catch (e) {
    if (signal.aborted) return
    page.value = undefined
    error.value = explain(e)
  } finally {
    if (!signal.aborted) {
      loading.value = false
      schedule()
    }
  }
}
function reset(debounce = false) {
  stop()
  page.value = undefined
  error.value = ''
  history.reset()
  if (debounce) {
    loading.value = true
    timer = window.setTimeout(load, 250)
  } else void load()
}
function move(target: number) {
  if (!history.jump(target)) return
  page.value = undefined
  void load()
}
function close() {
  selected.value = undefined
  composing.value = confirm.value = false
  formError.value = ''
  schedule()
}
function compose() {
  stop()
  composing.value = true
}
function endpoint(id: string) {
  return (id ? '/projects/' + id : '') + '/announcements'
}
async function write(path: string, data?: unknown, method = 'POST') {
  if (busy.value) return
  const current = generation
  stop()
  busy.value = true
  formError.value = error.value = ''
  try {
    await submit(path, data, method)
    if (current !== generation) return
    if (composing.value) {
      category.value = 'announcement'
      search.value = ''
      close()
    } else if (confirm.value) {
      close()
    } else if (selected.value) {
      selected.value.read = true
    }
    if (selected.value) await load()
    else reset()
  } catch (e) {
    if (current !== generation) return
    if (selected.value?.category === 'approval' && e instanceof ApiError && e.status === 404) {
      // A request can be closed after the feed loads but before it is marked read.
      close()
      await load()
      if (current === generation && !error.value) removedApproval.value = true
      return
    }
    if (e instanceof ApiError && [401, 403, 404].includes(e.status)) {
      close()
      page.value = undefined
    }
    if (selected.value || composing.value) formError.value = explain(e)
    else error.value = explain(e)
  } finally {
    if (current === generation) {
      busy.value = false
      schedule()
    }
  }
}
function show(n: Notice) {
  if (busy.value) return
  stop()
  selected.value = n
  if (!n.read) void write('/notices/read', { key: n.key })
}
function publish(scope: string, title: string, body: string) {
  void write(endpoint(scope), { title, body, format: 'markdown' })
}
function visible() {
  if (document.hidden) window.clearTimeout(timer)
  else if (!busy.value && !selected.value && !composing.value) void load()
}
watch(
  () => props.me.id,
  () => {
    generation++
    busy.value = false
    close()
    category.value = 'all'
    search.value = ''
    reset()
  },
)
onMounted(() => {
  void load()
  document.addEventListener('visibilitychange', visible)
})
onBeforeUnmount(() => {
  generation++
  stop()
  document.removeEventListener('visibilitychange', visible)
})
</script>
<template>
  <section class="messages" aria-labelledby="messages-title">
    <div class="bar">
      <h2 id="messages-title">
        {{ label(heading) }}
        <span v-if="page?.unread" class="total">{{ page.unread }} {{ label('未读|unread') }}</span>
      </h2>
      <div class="actions">
        <button
          :disabled="busy || loading || !page?.unread"
          :title="!page?.unread ? label('没有未读消息|No unread messages') : undefined"
          @click="write('/notices/read', { all: true })"
        >
          <CheckCheck />{{ label('全部已读|Mark all read') }}
        </button>
        <button v-if="canPublish" class="primary" :disabled="busy || loading" @click="compose">
          <Plus />{{ label('发布公告|New announcement') }}
        </button>
      </div>
    </div>
    <div class="filters">
      <label class="search"
        ><Search /><input
          v-model="search"
          :disabled="busy"
          type="search"
          maxlength="100"
          :placeholder="label('搜索公告、项目或编号|Search announcements, projects or IDs')"
          :aria-label="label('搜索消息|Search messages')"
          @input="reset(true)"
          @keydown.enter="reset()"
      /></label>
      <select
        v-searchable
        v-model="category"
        :aria-label="label('消息筛选|Filter messages')"
        :disabled="busy"
        @change="reset()"
      >
        <option v-for="(name, id) in categories" :key="id" :value="id">{{ label(name) }}</option>
      </select>
      <button
        :disabled="busy || loading"
        :aria-label="label('刷新消息|Refresh messages')"
        :title="label('刷新消息|Refresh messages')"
        @click="reset()"
      >
        <RefreshCw />
      </button>
    </div>
    <p v-if="error" role="alert" class="error">
      {{ translateError(error) }} <button @click="load">{{ t('shell.retry') }}</button>
    </p>
    <p v-else-if="removedApproval" role="status">
      {{ label('该申请已移出待审批列表。|This request is no longer awaiting your review.') }}
    </p>
    <AdminList
      v-if="page?.items.length"
      class="message-list"
      :title="heading"
      :columns="['消息|Message', '类型|Type', '来源|Source', '时间|Time']"
    >
      <article
        v-for="item in page.items"
        :key="item.key"
        role="row"
        :class="{ fresh: !item.read }"
        @click="show(item)"
      >
        <div role="cell" class="subject">
          <button
            class="text"
            :disabled="busy"
            aria-haspopup="dialog"
            :title="subject(item)"
            :aria-label="subject(item) + ' · ' + label(item.read ? '已读|Read' : '未读|Unread')"
            @click.stop="show(item)"
          >
            <span aria-hidden="true" class="dot"></span
            ><span class="caption">{{ subject(item) }}</span>
          </button>
        </div>
        <span role="cell" class="kind">{{ label(categories[item.category]) }}</span>
        <span role="cell" class="source" @click.stop><CellText :text="source(item)" /></span>
        <time role="cell" :datetime="item.created_at">{{ date(item) }}</time>
      </article>
    </AdminList>
    <section v-else-if="!error" role="status" class="card empty">
      {{ loading ? t('shell.loading') : label('没有符合条件的消息|No matching messages') }}
    </section>
    <ListPager
      cursor
      :model-value="history.pageNumber.value"
      :pages="history.knownPages.value"
      @update:model-value="move"
      :disabled="loading || busy"
    />
    <AnnouncementEditor
      v-if="composing"
      :admin="me.is_admin"
      :projects="page?.managed_projects || []"
      :busy
      :error="formError"
      @close="close"
      @publish="publish"
    />
    <Modal
      v-if="selected"
      class="notice-panel"
      :busy
      :error="formError"
      :title="label(categories[selected.category])"
      @close="close"
    >
      <h3>{{ subject(selected) }}</h3>
      <small>{{ source(selected) }} · {{ date(selected) }}</small>
      <AnnouncementBody v-if="selected.body" :body="selected.body" :format="selected.format" />
      <div v-if="confirm" class="actions">
        <span>{{ label('确认撤回这条公告？|Withdraw this announcement?') }}</span>
        <button :disabled="busy" @click="confirm = false">{{ label('取消|Cancel') }}</button>
        <button
          class="destructive"
          :disabled="busy"
          @click="write(endpoint(selected.project_id) + '/' + selected.id, undefined, 'DELETE')"
        >
          {{ label('确认撤回|Confirm withdrawal') }}
        </button>
      </div>
      <div v-else class="actions">
        <button
          v-if="selected.can_withdraw"
          class="text danger"
          :disabled="busy"
          @click="confirm = true"
        >
          <Trash2 />{{ label('撤回|Withdraw') }}
        </button>
        <RouterLink v-if="selected.project_id" :to="target(selected)" @click="close"
          >{{ label('查看项目|Open project') }} <ArrowUpRight
        /></RouterLink>
      </div>
    </Modal>
  </section>
</template>
<style scoped>
.messages {
  container: messages / inline-size;
}
.total {
  font-weight: 500;
  color: var(--link);
  font-size: 13px;
  margin-left: 6px;
}
.filters {
  display: grid;
  grid-template-columns: minmax(0, 420px) 185px auto;
  justify-content: start;
  gap: 8px;
  margin-bottom: 14px;
}
.filters .search {
  width: 100%;
  min-width: 0;
}
.filters input,
.filters select {
  width: 100%;
}
.actions {
  flex-wrap: wrap;
}
.bar .actions {
  margin-left: auto;
}
.message-list {
  --columns: minmax(0, 2fr) 136px minmax(0, 1fr) 172px;
  --compact-columns: minmax(0, 1fr) auto;
  --compact-areas: 'subject kind' 'source time';
}
article {
  cursor: pointer;
}
.subject button {
  width: 100%;
  justify-content: flex-start;
  gap: 10px;
  padding: 0;
  font-weight: 400;
  color: var(--ink);
}
.caption {
  white-space: nowrap;
  text-overflow: ellipsis;
  overflow: hidden;
  min-width: 0;
}
.dot {
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 50%;
}
.fresh .dot {
  background: var(--accent);
}
.fresh button {
  font-weight: 650;
  color: var(--link);
}
time,
.kind,
.source {
  color: var(--muted);
  font-size: 12px;
}
time {
  text-align: right;
}
.notice-panel .actions {
  margin-top: 16px;
}
.notice-panel {
  width: min(640px, 94vw);
  max-height: 90dvh;
}
.notice-panel h3 {
  margin: 0 0 6px;
}
.notice-panel a {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
@container admin-list (max-width:660px) {
  .subject {
    grid-area: subject;
  }
  .source {
    grid-area: source;
    padding-left: 12px;
  }
  .kind {
    grid-area: kind;
    text-align: right;
  }
  time {
    grid-area: time;
    font-size: 11px;
  }
}
@container messages (max-width: 590px) {
  .filters {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .filters .search {
    grid-column: 1/-1;
  }
  .bar button {
    font-size: 13px;
    padding: 6px 9px;
  }
}
</style>
