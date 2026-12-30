<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Pencil, Plus, RefreshCw, Search, Trash2 } from '@lucide/vue'
import { ApiError, explain, mutation, permits, request, type Project } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'
import Modal from './Modal.vue'
import CellText from './CellText.vue'

interface Variable {
  name: string
  value: string
  description: string
  enabled: boolean
}
interface Variables {
  version: string
  items: Variable[]
}
defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project }>()
const path = computed(() => '/projects/' + props.project.id + '/variables')
const writable = computed(() => permits(props.project, 'project.manage'))
const config = ref<Variables>()
const editor = ref<{ original?: string; item: Variable; remove: boolean }>()
const keyword = ref('')
const state = ref('')
const busy = ref(false)
const error = ref('')
const issue = ref('')
const submit = mutation()
let controller: AbortController | undefined

const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return (config.value?.items ?? []).filter(
    (v) =>
      (!state.value || String(v.enabled) === state.value) &&
      [v.name, v.value, v.description].some((text) => text.toLowerCase().includes(q)),
  )
})
const { pageNumber, pageRows, pageCount } = useLocalPages(
  () => filtered.value,
  [keyword, state],
  10,
)
const invalid = computed(() => {
  const d = editor.value
  if (!d || d.remove) return ''
  const name = d.item.name
  if (!/^CI_[A-Z][A-Z0-9_]{0,31}$/.test(name))
    return label(
      '以 CI_ 开头，后接大写字母，可继续使用大写字母、数字和下划线。|Start with CI_ and an uppercase letter. Use uppercase letters, digits and underscores.',
    )
  if (/PASSWORD|PASSWD|SECRET|TOKEN|CREDENTIAL|PRIVATE_KEY|API_KEY/.test(name))
    return label('不可使用凭据类变量名。|Credential names are not allowed.')
  if (config.value?.items.some((v) => v.name === name && name !== d.original))
    return label('已有同名变量。|This name already exists.')
  if (/[\p{Cc}\u2028\u2029]/u.test(d.item.value + d.item.description))
    return label('请使用单行文本，不含控制字符。|Use single-line text without control characters.')
  return ''
})
async function load() {
  controller?.abort()
  const active = new AbortController()
  controller = active
  config.value = editor.value = undefined
  error.value = issue.value = ''
  busy.value = true
  try {
    const result = await request<Variables>(path.value, { signal: active.signal })
    if (!active.signal.aborted) config.value = result
  } catch (err) {
    if (!active.signal.aborted) error.value = explain(err)
  } finally {
    if (!active.signal.aborted) busy.value = false
  }
}
watch(
  [path, writable],
  () => {
    keyword.value = state.value = ''
    void load()
  },
  { immediate: true },
)
onBeforeUnmount(() => controller?.abort())
function edit(item?: Variable, remove = false) {
  issue.value = ''
  editor.value = {
    original: item?.name,
    item: item ? { ...item } : { name: 'CI_', value: '', description: '', enabled: true },
    remove,
  }
}
async function save() {
  const d = editor.value,
    c = config.value,
    session = controller
  if (!writable.value || busy.value || !d || !c || invalid.value || !session) return
  const items = c.items.filter((v) => v.name !== d.original)
  if (!d.remove) items.push({ ...d.item, description: d.item.description.trim() })
  items.sort((a, b) => a.name.localeCompare(b.name))
  busy.value = true
  issue.value = ''
  try {
    const updated = await submit<Variables>(path.value, { version: c.version, items }, 'PATCH')
    if (session.signal.aborted) return
    config.value = updated
    editor.value = undefined
    if (!d.remove) {
      keyword.value = state.value = ''
      pageNumber.value = 1 + Math.floor(items.findIndex((v) => v.name === d.item.name) / 10)
    }
  } catch (err) {
    if (session.signal.aborted) return
    if (err instanceof ApiError && err.code === 'variables_changed') {
      const previous = path.value
      await load()
      if (path.value === previous && !error.value)
        error.value = label(
          '其他人已修改变量。已重新加载，请核对后再提交。|Variables changed. Review the refreshed list and submit again.',
        )
    } else if (err instanceof ApiError && err.code === 'variables_conflict') {
      issue.value = label(
        '合并后每个任务最多 16 个参数，整条流水线任务配置最多 64 KiB。请减少参数或缩短值。|After merging, each task allows 16 parameters and the pipeline allows 64 KiB of task settings. Reduce their number or size.',
      )
    } else issue.value = explain(err)
  } finally {
    if (!session.signal.aborted) busy.value = false
  }
}
</script>

<template>
  <div class="bar">
    <h2>
      {{ label('项目变量|Project variables') }}
      <span v-if="config" class="count">{{ filtered.length }}</span>
    </h2>
    <div class="actions">
      <label class="search"
        ><Search /><input
          v-model="keyword"
          type="search"
          :placeholder="label('搜索变量名、值或说明|Search name, value or description')"
          :aria-label="label('搜索变量|Search variables')"
      /></label>
      <select v-searchable v-model="state" :aria-label="label('状态|Status')">
        <option value="">{{ label('全部状态|All statuses') }}</option>
        <option value="true">{{ label('启用|Enabled') }}</option>
        <option value="false">{{ label('停用|Disabled') }}</option>
      </select>
      <button :disabled="busy" :aria-label="label('刷新|Refresh')" @click="load">
        <RefreshCw />
      </button>
      <button
        v-if="writable"
        class="primary"
        :disabled="busy || !config || config.items.length >= 16"
        @click="edit()"
      >
        <Plus />{{ label('新增变量|New variable') }}
      </button>
    </div>
  </div>
  <p v-if="error" role="alert" class="error">{{ translateError(error) }}</p>
  <p v-if="busy && !config" role="status">{{ t('shell.loading') }}</p>
  <template v-if="config">
    <p class="summary">
      {{ label('版本|Revision') }} {{ config.version }} · {{ config.items.length }} / 16 ·
      {{
        label(
          '新构建在入队时读取启用的变量。同名任务参数优先，重跑沿用原值。|New runs capture enabled variables when queued. Task parameters override defaults. Reruns keep their original values.',
        )
      }}
    </p>
    <section
      v-if="filtered.length"
      class="card records-list variables"
      :class="{ editable: writable }"
    >
      <div class="record labels">
        <span>{{ label('变量名|Name') }}</span
        ><span>{{ label('变量值|Value') }}</span
        ><span>{{ label('说明|Description') }}</span
        ><span>{{ label('状态|Status') }}</span
        ><span v-if="writable">{{ label('操作|Actions') }}</span>
      </div>
      <article v-for="v in pageRows" :key="v.name" class="record">
        <code><CellText :text="v.name" /></code>
        <CellText class="value" :text="v.value || label('（空字符串）|(empty string)')" />
        <CellText class="description" :text="v.description || '—'" />
        <span class="status"
          ><span class="badge" :class="{ off: !v.enabled }">{{
            label(v.enabled ? '启用|Enabled' : '停用|Disabled')
          }}</span></span
        >
        <div v-if="writable" class="actions">
          <button class="text" @click="edit(v)"><Pencil />{{ label('编辑|Edit') }}</button>
          <button class="text danger" @click="edit(v, true)">
            <Trash2 />{{ label('删除|Delete') }}
          </button>
        </div>
      </article>
    </section>
    <p v-else class="empty">
      {{
        label(
          config.items.length
            ? '没有匹配的变量|No matching variables'
            : '暂未配置项目变量|No project variables configured',
        )
      }}
    </p>
    <ListPager v-model="pageNumber" :pages="pageCount" />
  </template>
  <Modal
    v-if="editor"
    :title="
      label(
        editor.remove
          ? '删除变量|Delete variable'
          : editor.original
            ? '编辑变量|Edit variable'
            : '新增变量|New variable',
      )
    "
    :error="issue"
    :busy="busy"
    @close="editor = undefined"
  >
    <form autocomplete="off" @submit.prevent="save">
      <p v-if="editor.remove">
        {{ label('仅影响后续新建构建。确认删除|Only new runs are affected. Delete') }}
        <code>{{ editor.original }}</code>?
      </p>
      <fieldset v-else :disabled="busy">
        <p>
          {{
            label(
              '变量会写入构建快照和制品清单，流水线查看者可见。禁止填写密码、令牌或密钥。|Variables are visible to pipeline readers in run snapshots and artifact manifests. Never enter passwords, tokens or keys.',
            )
          }}
        </p>
        <label
          >{{ label('变量名|Name')
          }}<input
            name="name"
            v-model.trim="editor.item.name"
            required
            maxlength="35"
            spellcheck="false"
            autofocus
            placeholder="CI_MODE"
        /></label>
        <small v-if="invalid" role="alert">{{ invalid }}</small>
        <label
          >{{ label('变量值|Value')
          }}<input
            name="value"
            v-model="editor.item.value"
            maxlength="256"
            :placeholder="label('单行文本，最多 256 个字符|Single line, up to 256 characters')"
        /></label>
        <label
          >{{ label('说明|Description')
          }}<input name="description" v-model="editor.item.description" maxlength="128"
        /></label>
        <label class="enabled"
          ><input type="checkbox" v-model="editor.item.enabled" />{{ label('启用|Enabled') }}</label
        >
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="editor = undefined">
          {{ label('取消|Cancel') }}
        </button>
        <button
          type="submit"
          :class="editor.remove ? 'danger' : 'primary'"
          :disabled="busy || !!invalid"
        >
          {{ label(editor.remove ? '删除|Delete' : '保存|Save') }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.variables {
  --columns: minmax(0, 1fr) minmax(0, 1.3fr) minmax(0, 1fr) 90px;
}
.editable {
  --columns: minmax(0, 1fr) minmax(0, 1.3fr) minmax(0, 1fr) 90px 160px;
}
.summary {
  color: var(--muted);
  margin-bottom: 14px;
}
.enabled {
  display: flex;
  align-items: center;
  gap: 8px;
}
.actions select {
  width: auto;
  max-width: 100%;
}
.bar .actions {
  flex-wrap: wrap;
  max-width: 100%;
}
.off {
  color: var(--muted);
  background: var(--subtle);
}
@container (max-width:680px) {
  .record .status {
    grid-row: 1;
    grid-column: 2;
    justify-self: end;
  }
  .record .value,
  .record .description {
    grid-column: 1/-1;
  }
  .record .actions {
    grid-column: 1/-1;
  }
}
</style>
