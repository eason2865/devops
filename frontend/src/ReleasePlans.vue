<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ChevronDown, ChevronRight, Plus, RefreshCw, Search } from '@lucide/vue'
import { ApiError, explain, mutation, permits, request, type Project, type User } from './api'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { usePages, withSearch } from './usePages'
import { useVisibleRefresh } from './useVisibleRefresh'
import { useRecordSearch } from './useSearchQuery'
import { useListValue } from './useListState'
import {
  planGuide,
  planState,
  waveTitle,
  wavesOf,
  type PlanItem,
  type ReleasePlan,
} from './releasePlan'
import RecordLink from './RecordLink.vue'
import CellText from './CellText.vue'
import ListPager from './ListPager.vue'
import Modal from './Modal.vue'
import ReleasePlanDraft from './ReleasePlanDraft.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; me: User }>()
const path = computed(() => '/projects/' + props.project.id + '/release_plans')
const view = computed(() => permits(props.project, 'release.view'))
const create = computed(() => view.value && permits(props.project, 'release.create'))
const drafting = ref(false)
const { query, search } = useRecordSearch()
const list = usePages<ReleasePlan>(() => withSearch(path.value, search.value), undefined, 'plans')
const { items, loading, error, stale, pageNumber, knownPages } = list
const expanded = useListValue<string>(
  'plan',
  /^#[1-9]\d*$/.test(search.value) ? search.value.slice(1) : '',
)
const loadingDetail = ref(false)
const detailError = ref('')
const notice = ref('')
const withdrawing = ref<ReleasePlan>()
const reason = ref('')
const length = computed(() => [...reason.value.trim()].length)
const formError = ref('')
const busy = ref(false)
const submit = mutation()
const canWithdraw = (plan: ReleasePlan) =>
  create.value &&
  props.me.id === plan.created_by &&
  plan.items.some((item) => item.approval === 'pending')
const count = (rows: PlanItem[]) =>
  rows.filter((item) => item.state === 'succeeded').length + ' / ' + rows.length
const tone = (state: string) => ({
  failed: ['blocked', 'failed', 'rejected', 'expired', 'rolled_back'].includes(state),
  succeeded: state === 'succeeded' || state === 'approved',
})
let detail: AbortController | undefined
let generation = 0
function stopDetail() {
  detail?.abort()
  detailError.value = ''
  loadingDetail.value = false
}
function update(plan: ReleasePlan) {
  items.value = items.value.map((row) => (row.id === plan.id ? plan : row))
}
async function show(id: string) {
  stopDetail()
  expanded.value = id
  if (!id || !view.value) return
  detail = new AbortController()
  const { signal } = detail
  loadingDetail.value = true
  try {
    const plan = await request<ReleasePlan>(path.value + '/' + id, { signal })
    if (!signal.aborted) update(plan)
  } catch (err) {
    if (!signal.aborted) detailError.value = explain(err)
  } finally {
    if (!signal.aborted) loadingDetail.value = false
  }
}
function refresh(page?: number) {
  stopDetail()
  if (page) expanded.value = ''
  void list.load(page)
}
function clear() {
  generation++
  stopDetail()
  list.reset()
  drafting.value = busy.value = false
  withdrawing.value = undefined
  notice.value = reason.value = formError.value = ''
}
function reload() {
  stopDetail()
  list.reset()
  if (view.value) void list.load()
}
watch(
  [path, () => props.me.id, view],
  () => {
    clear()
    if (view.value) void list.load()
  },
  { immediate: true },
)
watch(create, (allowed) => {
  if (!allowed) {
    drafting.value = false
    withdrawing.value = undefined
  }
})
watch(
  search,
  (value) => {
    expanded.value = /^#[1-9]\d*$/.test(value) ? value.slice(1) : ''
    notice.value = ''
    reload()
  },
  { flush: 'sync' },
)
function created(plan: ReleasePlan) {
  drafting.value = false
  if (search.value) query.value = search.value = ''
  else {
    query.value = ''
    reload()
  }
  notice.value = label('已提交计划|Plan submitted') + ' #' + plan.id + ' · ' + plan.name
  expanded.value = plan.id
  window.dispatchEvent(new Event('notice-refresh'))
}
function ask(plan: ReleasePlan) {
  if (!canWithdraw(plan)) return
  formError.value = reason.value = ''
  withdrawing.value = plan
}
async function withdraw() {
  const plan = withdrawing.value
  if (!plan || !canWithdraw(plan) || busy.value || length.value < 1 || length.value > 500) return
  const active = generation
  busy.value = true
  formError.value = ''
  try {
    const result = await submit<ReleasePlan>(path.value + '/' + plan.id + '/withdraw', {
      reason: reason.value.trim(),
    })
    if (active !== generation) return
    update(result)
    withdrawing.value = undefined
    notice.value = label('已撤回待审项|Pending requests withdrawn') + ' · #' + plan.id
    window.dispatchEvent(new Event('notice-refresh'))
  } catch (err) {
    if (active !== generation) return
    if (err instanceof ApiError && [403, 404, 409].includes(err.status)) {
      withdrawing.value = undefined
      notice.value = ''
      await list.load()
      if (active === generation && !error.value) error.value = explain(err)
    } else formError.value = explain(err)
  } finally {
    if (active === generation) busy.value = false
  }
}
useVisibleRefresh(
  () =>
    view.value &&
    !drafting.value &&
    !withdrawing.value &&
    !loading.value &&
    !loadingDetail.value &&
    (!error.value || stale.value)
      ? 30000
      : 0,
  () => void list.poll(),
)
onBeforeUnmount(clear)
</script>
<template>
  <ReleasePlanDraft
    v-if="drafting && create"
    :project
    :me
    @created="created"
    @cancel="drafting = false"
  />
  <template v-else>
    <div class="bar">
      <h2>{{ label('发布计划|Release plans') }}</h2>
      <template v-if="view">
        <label class="search">
          <Search /><input
            type="search"
            v-model="query"
            maxlength="200"
            :aria-label="label('搜索计划|Search plans')"
            :placeholder="label('计划名称或 #编号|Plan name or #ID')"
          />
        </label>
        <div class="actions">
          <button
            :disabled="loading || busy"
            :aria-label="label('刷新计划|Refresh plans')"
            @click="refresh()"
          >
            <RefreshCw />
          </button>
          <button v-if="create" name="new_plan" class="primary" @click="drafting = true">
            <Plus />{{ label('新建计划|New plan') }}
          </button>
        </div>
      </template>
    </div>
    <section v-if="!view" class="card empty">
      {{ label('缺少查看发布申请的权限。|Permission to view release requests is required.') }}
    </section>
    <template v-else>
      <p v-if="notice" role="status" class="success">{{ notice }}</p>
      <p v-if="error" class="error" role="alert">
        {{ translateError(error) }} <button @click="list.load()">{{ t('shell.retry') }}</button>
      </p>
      <section v-else-if="!items.length" class="card empty">
        <p v-if="loading">{{ t('runs.loading') }}</p>
        <p v-else-if="search">{{ label('没有匹配的发布计划|No matching release plans') }}</p>
        <template v-else>
          <strong>{{ label('暂无发布计划|No release plans') }}</strong>
          <p>
            {{
              label(
                '将不同 CD 和环境的服务分批发布，逐项审批。计划不会自动部署。|Group services from distinct CD pipelines and destinations into waves. Approve each request and deploy manually.',
              )
            }}
          </p>
          <RouterLink v-if="create" :to="'/projects/' + project.id + '/cd_pipelines'">{{
            label('查看 CD 流水线|View CD pipelines')
          }}</RouterLink>
        </template>
      </section>
      <section v-if="items.length" class="card records-list">
        <div class="record labels">
          <span>{{ label('计划名称|Plan') }}</span><span>{{ label('状态|Status') }}</span>
          <span>{{ label('已部署 / 服务|Deployed / Services') }}</span><span>{{
            label('申请人 / 提交时间|Requester / Submitted')
          }}</span>
          <span>{{ t('workspace.actions') }}</span>
        </div>
        <article v-for="plan in items" :key="plan.id">
          <div class="record">
            <strong><CellText :text="'#' + plan.id + ' · ' + plan.name" /></strong>
            <span class="badge" :class="tone(plan.status)">{{ planState(plan.status) }}</span>
            <span
              >{{ count(plan.items) }} · {{ wavesOf(plan.items).length }}
              {{ label('批|waves') }}</span
            >
            <span class="secondary"
              >{{ plan.created_by === me.id ? t('members.self') : '#' + plan.created_by }} ·
              <time :datetime="plan.created_at">{{
                new Date(plan.created_at).toLocaleString(locale, { hourCycle: 'h23' })
              }}</time></span
            >
            <button
              name="details"
              class="text"
              :disabled="loading || busy"
              :aria-expanded="expanded === plan.id"
              :aria-label="label('计划详情|Plan details') + ' #' + plan.id"
              @click="show(expanded === plan.id ? '' : plan.id)"
            >
              <ChevronDown v-if="expanded === plan.id" /><ChevronRight v-else />{{
                expanded === plan.id ? label('收起|Less') : label('详情|Details')
              }}
            </button>
          </div>
          <section v-if="expanded === plan.id" class="detail">
            <p v-if="loadingDetail" role="status">{{ t('runs.loading') }}</p>
            <p v-if="detailError" role="alert" class="error">
              {{ translateError(detailError) }}
              <button @click="show(plan.id)">{{ t('shell.retry') }}</button>
            </p>
            <div class="guide">
              <p class="hint">{{ planGuide(plan) }}</p>
              <button
                v-if="canWithdraw(plan)"
                name="withdraw_plan"
                class="text danger"
                :disabled="loading || loadingDetail || stale || !!detailError"
                @click="ask(plan)"
              >
                {{ label('撤回待审项|Withdraw pending requests') }}
              </button>
            </div>
            <section v-for="wave in wavesOf(plan.items)" :key="wave[0].wave" class="wave">
              <strong
                >{{ waveTitle(wave[0].wave) }} · {{ count(wave) }} {{ label('已部署|deployed') }}
                <small v-if="wave.length > 1"> · {{ label('可并行|Parallel') }}</small></strong
              >
              <div v-for="item in wave" :key="item.release_id" class="service">
                <span><RecordLink :project release :record="item.release_id" /></span>
                <div>
                  <CellText :text="item.cd_name" /><small
                    ><CellText
                      :text="
                        item.environment_name +
                        ' · ' +
                        (item.target === 'production'
                          ? label('生产|Production')
                          : label('预发布|Staging'))
                      "
                  /></small>
                </div>
                <div>
                  <template v-if="item.run_id"
                    >{{ label('构建|Build') }}
                    <RecordLink :project :record="item.run_id" /></template
                  ><CellText v-if="item.image" :text="item.image" />
                </div>
                <span :class="tone(item.approval)"
                  >{{ label('审批|Review') }} · {{ planState(item.approval) }}</span
                >
                <span>{{ label('部署|Deploy') }} · {{ planState(item.state) }}</span>
              </div>
            </section>
          </section>
        </article>
      </section>
      <ListPager
        cursor
        :model-value="pageNumber"
        :pages="knownPages"
        :disabled="loading || busy"
        @update:model-value="refresh"
      />
    </template>
  </template>
  <Modal
    v-if="withdrawing"
    :title="label('撤回待审项|Withdraw pending requests') + ' #' + withdrawing.id"
    :busy
    :error="formError"
    @close="withdrawing = undefined"
  >
    <form @submit.prevent="withdraw">
      <fieldset :disabled="busy">
        <strong>{{ withdrawing.name }}</strong>
        <p>
          {{
            label(
              '将一并撤回所有待审申请，保留已结束的申请和已有审批意见。此计划将无法开始新的部署。|Withdraw all pending requests together. Completed decisions and earlier votes are kept. No new deployments can start under this plan.',
            )
          }}
        </p>
        <label
          >{{ label('撤回理由|Reason for withdrawal')
          }}<textarea
            v-model="reason"
            name="reason"
            rows="3"
            required
            :aria-invalid="length > 500"
          />
        </label>
        <small :class="{ danger: length > 500 }">{{
          t('runs.reasonLimit', { count: length })
        }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="withdrawing = undefined">
          {{ t('workspace.cancel') }}
        </button>
        <button class="destructive" :disabled="busy || length < 1 || length > 500">
          {{ label('确认撤回|Confirm withdrawal') }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.search {
  margin-left: auto;
  flex: 0 1 320px;
}
.records-list {
  --columns: minmax(0, 1fr) minmax(92px, 0.5fr) minmax(96px, 0.55fr) minmax(120px, 0.85fr) 88px;
}
.record .badge {
  justify-self: start;
  white-space: normal;
}
.detail {
  padding: 0 16px 14px;
  border-top: 1px solid var(--line);
}
.guide {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
  margin: 10px 0;
}
.guide p {
  flex: 1 1 300px;
}
.wave > strong {
  background: var(--subtle);
  padding: 6px 10px;
  display: block;
  font-size: 13px;
}
.service {
  display: grid;
  gap: 5px 10px;
  grid-template-columns:
    minmax(58px, 0.45fr) minmax(0, 1.25fr) minmax(0, 1fr) minmax(0, 1.1fr)
    minmax(0, 1fr);
  align-items: center;
  font-size: 13px;
  padding: 9px 10px;
}
.service + .service {
  border-top: 1px solid var(--line);
}
.service > * {
  min-width: 0;
}
.service small {
  display: block;
}
@container (max-width:680px) {
  .record {
    --narrow: minmax(0, 1fr) minmax(0, 1fr);
  }
  .record > button {
    grid-column: 2;
    grid-row: 1;
  }
  .record .secondary {
    grid-column: 1/-1;
  }
  .detail {
    padding: 0 10px 10px;
  }
  .service {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .service > :nth-child(3) {
    grid-column: 1/-1;
  }
}
</style>
