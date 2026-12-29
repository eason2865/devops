<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { Plus, RefreshCw, Search, Trash2 } from '@lucide/vue'
import { explain, mutation } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { usePages } from './usePages'
import Modal from './Modal.vue'
import AdminList from './AdminList.vue'
import CellText from './CellText.vue'

interface AccessRule {
  id: string
  effect: 'allow' | 'deny'
  method: string
  pattern: string
}

const title = 'OpenAPI白名单|OpenAPI allowlist'
const path = '/admin/access_rules'
const { items, next, pageNumber, previous, loading, error, load, reset } = usePages<AccessRule>(
  () => path,
)
const query = ref('')
const effectLabel = (value: string) =>
  value === 'allow' ? label('允许|Allow') : label('拒绝|Deny')
const methodLabel = (value: string) => (value === '*' ? label('全部|All') : value)
const matches = computed(() => {
  const q = query.value.trim().toLowerCase()
  return items.value.filter((r) =>
    [r.pattern, r.method, methodLabel(r.method), r.effect, effectLabel(r.effect)].some((v) =>
      v.toLowerCase().includes(q),
    ),
  )
})
const submit = mutation()
const open = ref(false)
const busy = ref(false)
const selected = ref<AccessRule>()
const effect = ref<AccessRule['effect']>('deny')
const method = ref('GET')
const suffix = ref('')
const prefix = '/openapi/'
const pattern = computed(
  () =>
    prefix +
    suffix.value
      .trim()
      .replace(/^\/?openapi\//, '')
      .replace(/^\//, ''),
)
function pastePath(event: ClipboardEvent) {
  const full = event.clipboardData?.getData('text').trim()
  if (full?.startsWith(prefix)) {
    event.preventDefault()
    suffix.value = full.slice(prefix.length)
  }
}
const formError = ref('')
const notice = ref('')
let disposed = false
const action = computed(() =>
  selected.value ? label('删除规则|Delete rule') : label('添加规则|Add rule'),
)
const valid = computed(() => {
  const value = pattern.value.trim()
  if (value.length > 240 || !value.startsWith('/openapi/')) return false
  const parts = value.slice('/openapi/'.length).split('/')
  if (parts[0] === 'api' || parts[0] === 'openapi') return false
  if (
    effect.value === 'allow' &&
    (parts[0] === 'admin' || (parts[0] === 'me' && parts.length > 1) || parts[2] === 'members')
  )
    return false
  return parts.every(
    (x, i) => x === '*' || (x === '**' && i === parts.length - 1) || /^[a-zA-Z0-9_-]+$/.test(x),
  )
})
function show(rule?: AccessRule) {
  selected.value = rule
  effect.value = 'deny'
  method.value = 'GET'
  suffix.value = ''
  notice.value = ''
  formError.value = ''
  open.value = true
}
async function save() {
  if (!open.value || busy.value || (!selected.value && !valid.value)) return
  busy.value = true
  formError.value = ''
  try {
    if (selected.value) await submit(path + '/' + selected.value.id, undefined, 'DELETE')
    else
      await submit(path, {
        effect: effect.value,
        method: method.value,
        pattern: pattern.value.trim(),
      })
    if (disposed) return
    notice.value = selected.value ? '已删除规则|Rule deleted' : '已添加规则|Rule added'
    open.value = false
    query.value = ''
    reset()
    await load()
  } catch (e) {
    formError.value = explain(e)
  } finally {
    busy.value = false
  }
}
onMounted(() => load())
onBeforeUnmount(() => {
  disposed = true
  reset()
})
</script>

<template>
  <section class="rules" aria-labelledby="access-control">
    <div class="bar">
      <h2 id="access-control">{{ label(title) }}</h2>
      <label class="search">
        <Search />
        <input
          type="search"
          v-model="query"
          :aria-label="label('搜索访问规则|Search access rules')"
          :placeholder="label('搜索路径、方法或策略|Search path, method or effect')"
        />
      </label>
      <div class="actions">
        <button
          :disabled="loading || busy"
          :aria-label="label('刷新规则|Refresh rules')"
          :title="label('刷新规则|Refresh rules')"
          @click="load()"
        >
          <RefreshCw />
        </button>
        <button class="primary" :disabled="loading || busy || !!error" @click="show()">
          <Plus />{{ label('添加规则|Add rule') }}
        </button>
      </div>
    </div>
    <p class="hint">
      {{
        label(
          '拒绝规则优先。未匹配允许规则时，默认拒绝访问。|Deny takes priority. Requests without an allow rule are denied.',
        )
      }}
    </p>
    <p v-if="notice" role="status" class="success">{{ label(notice) }}</p>
    <p v-if="error" role="alert" class="error">
      {{ translateError(error) }} <button @click="load()">{{ t('shell.retry') }}</button>
    </p>
    <p v-else-if="loading" role="status">{{ t('runs.loading') }}</p>
    <div v-else-if="!items.length" class="card empty">
      {{ label('暂无访问规则|No access rules') }}
    </div>
    <div v-else-if="!matches.length" class="card empty">
      {{ label('没有匹配的规则|No matching rules') }}
    </div>
    <AdminList
      v-else
      class="rules-list"
      :title="title"
      :columns="['策略|Effect', '方法|Method', '路径模式|Path pattern', '操作|Actions']"
    >
      <article v-for="r in matches" :key="r.id" role="row">
        <span role="cell" class="badge" :class="r.effect === 'allow' ? 'succeeded' : 'failed'">{{
          effectLabel(r.effect)
        }}</span>
        <strong role="cell">{{ methodLabel(r.method) }}</strong>
        <code role="cell"><CellText :text="r.pattern" /></code>
        <div role="cell" class="actions">
          <button
            class="text danger"
            :aria-label="
              label('删除|Delete') + ' ' + effectLabel(r.effect) + ' ' + r.method + ' ' + r.pattern
            "
            @click="show(r)"
          >
            <Trash2 /><span>{{ label('删除|Delete') }}</span>
          </button>
        </div>
      </article>
    </AdminList>
    <div class="actions pages" v-if="previous || next">
      <button :disabled="loading || !previous" @click="load('previous')">
        {{ t('workspace.previous') }}</button><span class="page-index" aria-current="page">{{
        t('workspace.page', { n: pageNumber })
      }}</span>
      <button :disabled="loading || !next" @click="load('next')">{{ t('workspace.next') }}</button>
    </div>
    <Modal v-if="open" :title="action" :busy :error="formError" @close="open = false">
      <form @submit.prevent="save">
        <div v-if="selected">
          <strong>{{ effectLabel(selected.effect) }} · {{ selected.method }}</strong>
          <code>{{ selected.pattern }}</code>
          <p v-if="selected.effect === 'deny'">
            {{
              label(
                '删除后，匹配允许规则的请求可能恢复访问。|Removing this deny rule may restore access for requests covered by an allow rule.',
              )
            }}
          </p>
          <p v-else>
            {{
              label(
                '删除后，未被其他允许规则覆盖的请求将被拒绝。|Requests without another matching allow rule will be denied.',
              )
            }}
          </p>
        </div>
        <fieldset v-else :disabled="busy">
          <label
            >{{ label('处理方式|Effect') }}
            <select v-searchable name="effect" v-model="effect">
              <option value="deny">{{ effectLabel('deny') }}</option>
              <option value="allow">{{ effectLabel('allow') }}</option>
            </select>
          </label>
          <label
            >{{ label('请求方法|HTTP method') }}
            <select v-searchable name="method" v-model="method">
              <option v-for="m in ['GET', 'POST', 'PATCH', 'DELETE', '*']" :key="m">{{ m }}</option>
            </select>
          </label>
          <label
            >{{ label('路径模式|Path pattern') }}
            <span class="rule-path"
              ><span aria-hidden="true">/openapi/</span
              ><input
                @paste="pastePath"
                name="pattern"
                maxlength="231"
                v-model="suffix"
                placeholder="projects/*/runs/**"
                aria-describedby="pattern-tip"
                :aria-invalid="!!suffix && !valid"
                required
            /></span>
          </label>
          <p id="pattern-tip">
            {{
              label(
                '* 匹配一个路径段，末尾 /** 同时匹配当前路径和所有子路径。|Use * for one segment and a trailing /** for a path and all descendants.',
              )
            }}
          </p>
          <p v-if="suffix && !valid" class="danger">
            {{ label('请检查路径格式或受限接口。|Check the path syntax or restricted route.') }}
          </p>
        </fieldset>
        <div class="actions">
          <button type="button" :disabled="busy" @click="open = false">
            {{ label('取消|Cancel') }}
          </button>
          <button
            type="submit"
            :class="selected ? 'destructive' : 'primary'"
            :disabled="busy || (!selected && !valid)"
          >
            {{ action }}
          </button>
        </div>
      </form>
    </Modal>
  </section>
</template>

<style scoped>
.rule-path {
  display: flex;
  align-items: center;
  min-width: 0;
  background: var(--subtle);
  border: 1px solid var(--line);
  border-radius: 8px;
  overflow: hidden;
}
.rule-path:focus-within {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.rule-path span {
  padding: 0 10px;
  color: var(--muted);
  font-weight: 500;
}
.rule-path input {
  flex: 1;
  min-width: 0;
  border: 0;
  border-left: 1px solid var(--line);
  border-radius: 0;
  outline: 0;
  box-shadow: none;
}

.rules > .bar {
  gap: 12px;
  margin-bottom: 8px;
}
.rules .search {
  width: min(270px, 100%);
  margin-left: auto;
}
.rules .search input {
  width: 100%;
}
.rules .hint {
  margin: 0 0 14px;
  font-size: 13px;
}
.rules-list {
  --columns: 86px 96px minmax(0, 1fr) 94px;
  --compact-columns: 62px minmax(0, 1fr) 42px;
  --compact-areas: 'effect method actions' 'pattern pattern actions';
}
.pages {
  margin-top: 16px;
}
@container admin-list (max-width: 660px) {
  article .badge {
    grid-area: effect;
  }
  article strong {
    grid-area: method;
    font-size: 12px;
  }
  article code {
    grid-area: pattern;
  }
  article .actions {
    grid-area: actions;
  }
  article .actions span {
    display: none;
  }
}
@media (max-width: 820px) {
  .rules .search {
    order: 1;
    width: 100%;
  }
}
</style>
