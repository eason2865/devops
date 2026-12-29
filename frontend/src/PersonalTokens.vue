<script setup lang="ts">
import CellText from './CellText.vue'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Copy, KeyRound, Trash2, Pencil, RefreshCw, Search } from '@lucide/vue'
import { explain, mutation, type User } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { useFilteredPages } from './useFilteredPages'
import Modal from './Modal.vue'

interface Token {
  id: string
  name: string
  created_at: string
  expires_at: string
  last_used_at: string | null
  revoked_at: string | null
}
defineOptions({ inheritAttrs: false })
const props = defineProps<{ me: User }>()
const endpoint = '/me/tokens'
const query = ref(''),
  status = ref('')
const list = useFilteredPages<Token>(endpoint, () => ({ q: query.value, status: status.value }))
const { items, loading, next, previous, error } = list
const mode = ref<'edit' | 'new' | 'issued' | 'delete'>()
const busy = ref(false)
const failure = ref('')
const selected = ref<Token>()
const secret = ref('')
const name = ref('')
const days = ref<number | string>(90)
const clock = ref(Date.now())
const copyState = ref<'copied' | 'failed'>()
const left = computed(() => 40 - [...name.value].length)
const validDays = computed(
  () => Number.isInteger(days.value) && +days.value >= 1 && +days.value <= 999999,
)
const ready = computed(
  () => validDays.value && name.value.trim().length > 0 && left.value >= 0 && !busy.value,
)
const permissions =
  '令牌继承你当前的账号和项目权限，仅用于外部 API。|The token inherits your current account and project permissions for the external API only.'
const columns = [
  '名称|Name',
  '创建时间|Date created',
  '过期时间|Expiry date',
  '最后使用|Last used',
  '操作|Actions',
]
const title = computed(() =>
  label(
    mode.value === 'new'
      ? '创建个人访问令牌|Create personal access token'
      : mode.value === 'issued'
        ? '保存个人访问令牌|Save personal access token'
        : mode.value === 'delete'
          ? '删除个人访问令牌|Delete personal access token'
          : '编辑令牌名称|Edit token name',
  ),
)
function fmt(value: string | number) {
  const d = new Date(value)
  const pad = (n: number) => String(n).padStart(2, '0')
  return (
    d.getFullYear() +
    '-' +
    pad(d.getMonth() + 1) +
    '-' +
    pad(d.getDate()) +
    ' ' +
    pad(d.getHours()) +
    ':' +
    pad(d.getMinutes()) +
    ':' +
    pad(d.getSeconds())
  )
}
const timer = window.setInterval(() => (clock.value = Date.now()), 1000)
let epoch = 0
let submit = mutation()
function close() {
  epoch++
  mode.value = selected.value = copyState.value = undefined
  busy.value = false
  failure.value = secret.value = name.value = ''
  submit = mutation()
}
function edit(item: Token) {
  selected.value = item
  name.value = item.name
  mode.value = 'edit'
}
function create() {
  name.value = ''
  days.value = 90
  clock.value = Date.now()
  failure.value = ''
  mode.value = 'new'
}
function remove(item: Token) {
  selected.value = item
  failure.value = ''
  mode.value = 'delete'
}
async function save() {
  if (!ready.value || (mode.value !== 'new' && mode.value !== 'edit')) return
  const active = epoch
  busy.value = true
  failure.value = ''
  try {
    if (mode.value === 'edit' && selected.value) {
      await submit(endpoint + '/' + selected.value.id, { name: name.value.trim() }, 'PATCH')
      if (active === epoch) {
        close()
        void list.refresh()
      }
      return
    }
    const result = await submit<Token & { token?: string }>(endpoint, {
      name: name.value.trim(),
      expires_in_days: Number(days.value),
    })
    if (active !== epoch) return
    secret.value = result.token || ''
    mode.value = 'issued'
    void list.refresh()
  } catch (e) {
    if (active === epoch) failure.value = explain(e)
  } finally {
    if (active === epoch) busy.value = false
  }
}
async function revoke() {
  if (busy.value || mode.value !== 'delete' || !selected.value) return
  const active = epoch
  busy.value = true
  failure.value = ''
  try {
    await submit(endpoint + '/' + selected.value.id, undefined, 'DELETE')
    if (active === epoch) {
      close()
      void list.refresh()
    }
  } catch (e) {
    if (active === epoch) failure.value = explain(e)
  } finally {
    if (active === epoch) busy.value = false
  }
}
async function copy() {
  const current = secret.value
  try {
    await navigator.clipboard.writeText(current)
    if (current === secret.value) copyState.value = 'copied'
  } catch {
    if (current === secret.value) copyState.value = 'failed'
  }
}
watch(
  () => props.me.id,
  () => {
    close()
    void list.refresh()
  },
)
onBeforeUnmount(() => {
  window.clearInterval(timer)
  close()
})
</script>

<template>
  <div class="bar">
    <h2>{{ label('个人访问令牌|Personal access tokens') }}</h2>
    <div class="actions">
      <button
        class="icon"
        :aria-label="label('刷新|Refresh')"
        :disabled="loading"
        @click="list.refresh()"
      >
        <RefreshCw />
      </button>
      <button class="primary" @click="create">
        <KeyRound />{{ label('创建令牌|Create token') }}
      </button>
    </div>
  </div>
  <div class="record-filters">
    <label
      ><Search /><input
        type="search"
        maxlength="40"
        v-model="query"
        :aria-label="label('搜索令牌名称|Search token names')"
        :placeholder="label('搜索令牌名称|Search token names')"
    /></label>
    <select v-searchable v-model="status" :aria-label="label('令牌状态|Token status')">
      <option value="">{{ label('全部状态|All statuses') }}</option>
      <option value="active">{{ label('有效|Active') }}</option>
      <option value="expired">{{ label('已过期|Expired') }}</option>
      <option value="revoked">{{ label('已撤销|Revoked') }}</option>
    </select>
  </div>
  <p v-if="loading" role="status">{{ t('runs.loading') }}</p>
  <p v-else-if="error" role="alert" class="error">
    {{ translateError(error) }} <button @click="list.load()">{{ t('shell.retry') }}</button>
  </p>
  <div v-else-if="items.length" class="card responsive-table">
    <table>
      <thead>
        <tr>
          <th v-for="col in columns" :key="col">{{ label(col) }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="item in items" :key="item.id">
          <td :data-label="label(columns[0])">
            <div>
              <strong><CellText :text="item.name" /></strong>
              <span v-if="item.revoked_at" class="badge canceled">{{
                label('已撤销|Revoked')
              }}</span><span
                v-else-if="Date.parse(item.expires_at) <= clock"
                class="badge failed"
                >{{ label('已过期|Expired') }}</span
              ><span v-else class="badge succeeded">{{ label('有效|Active') }}</span>
            </div>
          </td>
          <td :data-label="label(columns[1])">{{ fmt(item.created_at) }}</td>
          <td :data-label="label(columns[2])">{{ fmt(item.expires_at) }}</td>
          <td :data-label="label(columns[3])">
            {{ item.last_used_at ? fmt(item.last_used_at) : label('从未使用|Never') }}
          </td>
          <td :data-label="label(columns[4])">
            <span v-if="!item.revoked_at" class="row-actions">
              <button class="text" @click="edit(item)"><Pencil />{{ label('编辑|Edit') }}</button>
              <button class="text danger" @click="remove(item)">
                <Trash2 />{{ label('删除|Delete') }}
              </button></span
            ><span v-else>—</span>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
  <p v-else role="status">
    {{
      label(
        list.filtered.value
          ? '没有匹配的令牌|No matching tokens'
          : '尚未创建个人访问令牌。|No personal access tokens yet.',
      )
    }}
  </p>
  <div v-if="previous || next" class="actions">
    <button :disabled="loading || !previous" @click="list.load('previous')">
      {{ t('workspace.previous') }}</button><span class="page-index" aria-current="page">{{
      t('workspace.page', { n: list.pageNumber.value })
    }}</span>
    <button :disabled="loading || !next" @click="list.load('next')">
      {{ t('workspace.next') }}
    </button>
  </div>
  <Teleport to="body">
    <Modal
      v-if="mode"
      :key="mode"
      class="tokens"
      :title="title"
      :error="failure"
      :busy="busy"
      @close="close"
    >
      <form v-if="mode === 'new' || mode === 'edit'" @submit.prevent="save">
        <fieldset :disabled="busy">
          <label
            >{{ label('令牌名称|Token name')
            }}<input
              name="name"
              v-model="name"
              autocomplete="off"
              required
              aria-describedby="remaining"
          /></label>
          <small id="remaining" :class="{ danger: left < 0 }"
            >{{ label('剩余字符数|Characters remaining') }} {{ left }}</small
          >
          <template v-if="mode === 'new'"
            ><strong>{{ label('权限|Permissions') }}</strong>
            <p>{{ label(permissions) }}</p>
            <strong>{{ label('过期时间|Expiry date') }}</strong>
            <p>
              {{
                label('创建后无法修改有效期。|The expiry date cannot be changed after creation.')
              }}
            </p>
            <label
              >{{ label('有效天数|Days until expiry')
              }}<input
                type="number"
                name="expires_in_days"
                v-model="days"
                min="1"
                max="999999"
                step="1"
                required
            /></label>
            <small v-if="validDays"
              >{{ label('令牌将于以下时间过期|This token will expire on') }}
              {{ fmt(clock + Number(days) * 86400000) }}</small
            >
            <small v-else class="danger">{{
              label('请输入 1 至 999999 的整数。|Enter a whole number from 1 to 999999.')
            }}</small>
          </template>
          <p v-else-if="selected">
            {{ label('到期时间保持不变|Expiry remains unchanged') }} ·
            {{ fmt(selected.expires_at) }}
          </p>
        </fieldset>
        <div class="actions">
          <button type="button" :disabled="busy" @click="close()">
            {{ t('workspace.cancel') }}
          </button>
          <button class="primary" :disabled="!ready">
            {{ label(mode === 'edit' ? '保存|Save' : '创建|Create') }}
          </button>
        </div>
      </form>
      <template v-else-if="mode === 'issued'">
        <template v-if="secret">
          <p>
            {{
              label(
                '只显示一次。请立即复制并妥善保管。|Shown only once. Copy and store it securely now.',
              )
            }}
          </p>
          <code>{{ secret }}</code>
          <button @click="copy"><Copy />{{ label('复制令牌|Copy token') }}</button>
          <p v-if="copyState" role="status">
            {{
              label(
                copyState === 'copied'
                  ? '已复制|Copied'
                  : '请手动复制令牌。|Copy the token manually.',
              )
            }}
          </p>
        </template>
        <p v-else role="alert">
          {{
            label(
              '此令牌已经创建，无法再次查看。请撤销后重新创建。|This token has already been issued. Revoke and replace it if you did not save the value.',
            )
          }}
        </p>
        <div class="actions">
          <button class="primary" @click="close()">{{ label('完成|Done') }}</button>
        </div>
      </template>
      <template v-else-if="mode === 'delete'">
        <strong>{{ selected?.name }}</strong>
        <p>
          {{
            label(
              '删除后令牌立即失效，使用记录仍将保留。|Deletion revokes access immediately. Usage history is retained.',
            )
          }}
        </p>
        <div class="actions">
          <button :disabled="busy" @click="close()">{{ t('workspace.cancel') }}</button>
          <button class="destructive" :disabled="busy" @click="revoke">
            {{ label('确认删除|Confirm deletion') }}
          </button>
        </div>
      </template>
    </Modal>
  </Teleport>
</template>

<style scoped>
.tokens {
  width: min(585px, 94vw);
  overflow-wrap: anywhere;
}
.responsive-table td:first-child div,
.row-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}
.row-actions {
  justify-content: flex-end;
}
.row-actions button {
  padding: 4px;
  min-height: 32px;
}
.row-actions svg {
  width: 15px;
}
td:first-child strong {
  min-width: 0;
}
.badge {
  font-size: 12px;
  padding: 2px 6px;
}
th {
  background: var(--subtle);
  color: var(--muted);
  font-weight: 500;
  border: 0;
}
th:last-child {
  text-align: right;
}
tbody tr:hover {
  background: var(--canvas);
}
.bar .actions {
  margin: 0;
}

p {
  margin: 10px 0 16px;
}
small {
  font-size: 13px;
}
fieldset {
  gap: 10px;
}
fieldset p {
  margin: 0 0 8px;
}
.actions {
  margin-top: 20px;
}
code {
  display: block;
  user-select: all;
  padding: 14px;
  background: var(--subtle);
  margin: 12px 0;
  border-radius: 8px;
  overflow-wrap: anywhere;
}
.responsive-table {
  margin-top: 16px;
  container-type: inline-size;
}
table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  font-size: 13px;
}
th,
td {
  padding: 7px 12px;
}
td {
  border-top: 1px solid var(--line);
}
td:first-child {
  max-width: 230px;
}
td:last-child {
  text-align: right;
}
@container (max-width:870px) {
  table,
  tbody {
    display: block;
  }
  thead {
    position: absolute;
    clip-path: inset(50%);
    width: 1px;
    height: 1px;
    overflow: hidden;
  }
  tbody tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    border-top: 1px solid var(--line);
    padding: 9px 12px;
  }
  td {
    padding: 1px 0;
    border: none;
    grid-column: 1/-1;
  }
  td:first-child {
    min-width: 0;
    max-width: none;
    grid-column: 1;
    font-size: 14px;
  }
  td:last-child {
    grid-area: 1/2;
  }
  td:not(:first-child, :last-child) {
    font-size: 12px;
    color: var(--muted);
  }
  td:not(:first-child, :last-child)::before {
    content: attr(data-label);
    margin-right: 8px;
  }
}
</style>
