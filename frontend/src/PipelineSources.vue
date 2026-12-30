<script setup lang="ts">
import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { GitBranch, Plus, Trash2, RefreshCw, FolderGit2 } from '@lucide/vue'
import {
  ApiError,
  explain,
  request,
  mutation,
  permits,
  type BuildOptions,
  type Project,
} from './api'
import {
  type Repository,
  type Revision,
  type SourceSelection,
  issue,
  refName,
} from './repositorySources'
import { type Pipeline, templateNames } from './stages'
import { label } from './navigation'
import Modal from './Modal.vue'

type Source = Revision & { repository_id: string; alias: string }
type Binding = Revision & {
  repository_id: string
  archive_sha: string
  extra_sources: Source[]
}
type Directory = {
  items: Repository[]
  binding?: Binding | null
  binding_sha: string
  source_required?: boolean
  source_pending?: boolean
  source_aliases?: string[]
  source_error?: string
  source_request?: SourceSelection
}
type Draft = {
  repository: string
  branch: string
  commit: string
  alias: string
  choices: Revision[]
  loading: boolean
}
const props = defineProps<{ project: Project; pipeline?: Pipeline; vertical?: boolean }>()
const emit = defineEmits<{
  aliases: [names: string[]]
  synced: []
  checkout: [state: 'pending' | 'failed']
  editing: [open: boolean]
}>()
const source = defineModel<SourceSelection>('source')
const canManage = computed(
  () => permits(props.project, 'project.manage') && !props.pipeline?.archived,
)
const pid = props.pipeline?.id ?? 'default'
const creating = pid === ''
const projectPath = '/projects/' + props.project.id
const remote = projectPath + '/repositories'
const endpoint =
  remote + '?summary=true' + (creating || pid === 'default' ? '' : '&pipeline_id=' + pid)
const submit = mutation()
const controller = new AbortController()
const { signal } = controller
const rows = ref<Repository[]>([])
const binding = ref<Binding>()
const required = ref(!!props.pipeline?.source_required)
const requested = ref<SourceSelection>()
const selection = computed(() => (creating ? source.value : requested.value) ?? binding.value)
const fallback = ref<BuildOptions['sources'][number]>()
const snapshot = computed(() => {
  const b = selection.value
  return b
    ? { name: b.ref, ref: 'git@' + b.commit, extra_sources: b.extra_sources }
    : fallback.value
})
const bindingSHA = ref('')
const independent = ref(false)
const inherited = computed(
  () => pid !== 'default' && !required.value && (creating ? !source.value : !independent.value),
)
const open = ref(false)
watch(open, (value) => emit('editing', value))
const busy = ref(false)
const waiting = ref(false)
const submitted = ref<SourceSelection>()
const error = ref('')
const drafts = ref<Draft[]>([])
const reverting = ref(false)
const get = (id: string) => rows.value.find((r) => r.id === id)
const requestedAliases = ref<string[]>([])
const aliases = computed(() =>
  required.value
    ? requestedAliases.value
    : (snapshot.value?.extra_sources?.map((r) => r.alias) ?? []),
)
watch(aliases, (names) => emit('aliases', names), { immediate: true })
const revision = computed(() => {
  const commit = snapshot.value?.ref.replace(/^git@/, '').slice(0, 10)
  return selection.value ? refName(selection.value.ref) + ' · ' + commit : commit
})
const name = computed(
  () =>
    get(selection.value?.repository_id || '')?.name ||
    snapshot.value?.name ||
    label('准备源码|Prepare source'),
)
const title = computed(() =>
  label(pid === 'default' ? '项目源码|Project sources' : '流水线源码|Pipeline sources'),
)
function message(e: unknown) {
  return e instanceof ApiError && e.code ? issue(e.code) : explain(e)
}
async function refresh(info?: Directory) {
  const data = info ?? (await fetchDirectory())
  rows.value = data.items
  requested.value = data.source_request
  requestedAliases.value =
    data.source_aliases ?? data.source_request?.extra_sources?.map((r) => r.alias) ?? []
  required.value = !!data.source_required
  independent.value = !!data.binding
  const useProject = !creating && pid !== 'default' && !data.binding && !required.value
  const current = useProject ? await request<Directory>(remote + '?summary=true', { signal }) : data
  binding.value = current.binding || undefined
  fallback.value = undefined
  if (!current.binding && !required.value && permits(props.project, 'pipeline.view')) {
    const options = await request<BuildOptions>(projectPath + '/build_options', { signal })
    fallback.value = options.sources[0]
  }
  if (required.value) {
    emit('checkout', data.source_pending === false ? 'failed' : 'pending')
    if (data.source_pending) {
      waiting.value = true
      submitted.value = requested.value
      schedulePoll()
    } else {
      error.value = issue(data.source_error || 'source_required')
    }
  } else if (props.pipeline?.source_required && binding.value) {
    emit('synced')
  }
  return data.binding_sha ?? data.binding?.archive_sha ?? ''
}
function fetchDirectory() {
  return request<Directory>(endpoint, { signal })
}
const selectable = (i: number) =>
  rows.value.filter(
    (r) =>
      r.enabled &&
      (i > 0 ||
        !props.pipeline ||
        props.pipeline.kind === 'archive' ||
        r.kind === props.pipeline.kind) &&
      !drafts.value.some((d, j) => i !== j && d.repository === r.id),
  )
const hasPrimary = computed(() =>
  selectable(0).some((r) => r.ref_count > 0 && r.state !== 'pending'),
)
const valid = computed(() => {
  const a = drafts.value.slice(1).map((d) => d.alias)
  return (
    drafts.value.length > 0 &&
    new Set(a).size === a.length &&
    a.every((x) => /^[a-z][a-z0-9_-]{0,31}$/.test(x)) &&
    drafts.value.every(
      (d, i) =>
        !d.loading &&
        d.branch &&
        d.choices.some((x) => x.ref === d.branch) &&
        selectable(i).some((r) => r.id === d.repository && r.state !== 'pending'),
    )
  )
})
function add(b?: Binding | Source | SourceSelection) {
  drafts.value.push({
    repository: b?.repository_id || '',
    branch: b?.ref || '',
    commit: b?.commit || '',
    alias: b && 'alias' in b ? b.alias : '',
    choices: [],
    loading: false,
  })
}
async function refs(d: Draft, keep = false) {
  if (!keep) d.branch = ''
  d.choices = []
  const id = d.repository
  if (!id) return
  d.loading = true
  try {
    const row = (await request<Directory>(remote + '?repository_id=' + id, { signal })).items[0]
    if (id !== d.repository) return
    if (!row || row.version !== get(id)?.version) throw new Error(issue('repository_changed'))
    d.choices = row.refs
    if (keep && d.branch && !row.refs.some((v) => v.ref === d.branch && v.commit === d.commit)) {
      d.branch = ''
      error.value = issue('ref_changed')
    }
  } catch (e) {
    if (!signal.aborted) error.value = message(e)
  } finally {
    if (id === d.repository) d.loading = false
  }
}
async function edit() {
  open.value = true
  reverting.value = false
  if (busy.value || waiting.value) return
  busy.value = true
  error.value = ''
  drafts.value = []
  try {
    // Freeze the explicit target at form open. Polling or showing an inherited
    // checkout must never advance this precondition behind the user's back.
    bindingSHA.value = await refresh()
    if (waiting.value) return
    add(selection.value)
    for (const extra of selection.value?.extra_sources ?? []) add(extra)
    if (canManage.value) await Promise.all(drafts.value.map((d) => refs(d, true)))
  } catch (e) {
    error.value = message(e)
  } finally {
    busy.value = false
  }
}
let timer: number | undefined
function schedulePoll() {
  window.clearTimeout(timer)
  if (!signal.aborted) timer = window.setTimeout(poll, 2000)
}
function matches(actual: Binding, expected: SourceSelection) {
  return (
    actual.repository_id === expected.repository_id &&
    actual.ref === expected.ref &&
    actual.commit === expected.commit &&
    actual.extra_sources.length === expected.extra_sources.length &&
    expected.extra_sources.every((e) =>
      actual.extra_sources.some(
        (a) =>
          a.alias === e.alias &&
          a.repository_id === e.repository_id &&
          a.ref === e.ref &&
          a.commit === e.commit,
      ),
    )
  )
}
async function poll() {
  try {
    const data = await fetchDirectory()
    const expected = submitted.value
    const row = data.items.find((r) => r.id === expected?.repository_id)
    if (data.source_pending || (!data.source_required && row?.state === 'pending')) {
      schedulePoll()
      return
    }
    await refresh(data)
    waiting.value = false
    if (data.source_required || !data.binding || (expected && !matches(data.binding, expected))) {
      error.value ||= issue(row?.error || 'source_changed')
      if (open.value && data.source_required && canManage.value) await edit()
      return
    }
    open.value = false
    if (!props.pipeline?.source_required) emit('synced')
  } catch (e) {
    waiting.value = false
    error.value = message(e)
  }
}
async function save() {
  if (busy.value || !canManage.value || waiting.value) return
  busy.value = true
  error.value = ''
  try {
    if (reverting.value && creating) {
      source.value = undefined
      open.value = false
      return
    }
    if (reverting.value && binding.value) {
      await submit(
        projectPath + '/pipelines/' + pid + '/source',
        undefined,
        'DELETE',
        binding.value.archive_sha,
      )
      await refresh()
      open.value = false
      emit('synced')
      return
    }
    if (!valid.value) return
    const [primary, ...others] = drafts.value
    const selected = (d: Draft) => d.choices.find((x) => x.ref === d.branch)!
    const choice: SourceSelection = {
      repository_id: primary.repository,
      version: get(primary.repository)!.version,
      ...selected(primary),
      extra_sources: others.map((d) => ({
        repository_id: d.repository,
        alias: d.alias,
        ...selected(d),
      })),
    }
    if (creating) {
      source.value = choice
      open.value = false
      return
    }
    const { repository_id, ...payload } = choice
    await submit(
      remote + '/' + repository_id + '/sync',
      { ...payload, pipeline_id: pid },
      'POST',
      bindingSHA.value,
    )
    submitted.value = choice
    if (required.value) emit('checkout', 'pending')
    waiting.value = true
    schedulePoll()
  } catch (e) {
    error.value = message(e)
  } finally {
    busy.value = false
  }
}
onMounted(async () => {
  if (!props.pipeline) return
  busy.value = true
  try {
    bindingSHA.value = await refresh()
  } catch (e) {
    error.value = message(e)
  } finally {
    busy.value = false
  }
})
onBeforeUnmount(() => {
  controller.abort()
  window.clearTimeout(timer)
})
</script>
<template>
  <button
    v-if="pipeline"
    type="button"
    class="source-card"
    :class="{ vertical }"
    @click="edit"
    :disabled="busy"
    :aria-label="title"
    :title="[title, name, revision, ...aliases].filter(Boolean).join(' · ')"
  >
    <span class="source-label"
      ><FolderGit2 />{{ label('源码|Sources') }}
      <b>{{ snapshot || required ? 1 + aliases.length : 0 }}</b></span
    >
    <span class="source-name">
      <strong>{{ name }}</strong>
      <small v-if="error">{{
        label(required ? '待绑定 · 点击查看|Binding required · Details' : '点击查看问题|View issue')
      }}</small>
      <small v-else-if="waiting">{{ label('同步中…|Syncing…') }}</small>
      <small v-else-if="revision">{{ revision }}</small>
    </span>
    <small v-if="aliases.length" class="extras" :title="aliases.join(' · ')"
      >{{ label('附加 |Extra ') }}{{ aliases.join(' · ') }}</small
    >
    <span class="configure"
      >{{
        label(
          required
            ? '待绑定|Unbound'
            : creating && source
              ? '已选择|Selected'
              : inherited
                ? '继承项目|Inherited'
                : pid === 'default'
                  ? '项目默认|Project default'
                  : '独立绑定|Independent',
        )
      }}
      · {{ label(canManage ? '配置|Edit' : '查看|View') }}</span
    >
  </button>
  <button v-else type="button" @click="edit">
    <GitBranch />{{ label('配置多仓库|Configure sources') }}
  </button>
  <Modal v-if="open" class="sources-modal" :title="title" :busy :error @close="open = false">
    <p class="hint">
      {{
        label(
          creating
            ? '选择各仓库的分支或标签。保存流水线后同步源码，不会改变项目默认绑定。|Choose a branch or tag for each repository. Saving the pipeline syncs these sources without changing the project default.'
            : pid === 'default'
              ? '项目源码供默认流水线和未单独绑定的 CI 使用。|Project sources apply to the default and all inheriting pipelines.'
              : '此配置只影响当前 CI，已完成的构建保留原提交。|Only this CI changes. Previous runs keep their pinned commits.',
        )
      }}
    </p>
    <p v-if="waiting" role="status">
      {{
        label(
          '正在同步并校验所有仓库，关闭此窗口不会中止同步。|Verifying all repositories. Closing this dialog will not interrupt sync.',
        )
      }}
    </p>
    <template v-else-if="!canManage">
      <p v-if="pipeline?.id === ''">
        {{
          label(
            '新建时继承项目源码。独立选择仓库需要项目管理权限。|New pipelines inherit project sources. Managing independent repositories requires project management permission.',
          )
        }}
      </p>
      <p
        v-for="s in [
          snapshot?.ref,
          ...(snapshot?.extra_sources?.map((x) => x.alias + ' · ' + x.commit) ?? []),
        ]"
        :key="s"
      >
        <code>{{ s }}</code>
      </p>
    </template>
    <template v-else-if="!rows.length && !busy && !(creating && source)">
      <p>
        {{
          label(
            '请先在仓库管理中添加仓库并测试连接。|Add a repository and test the connection in Repositories first.',
          )
        }}
      </p>
      <RouterLink :to="remote" target="_blank" rel="noopener">{{
        label('打开仓库管理|Open repositories')
      }}</RouterLink>
    </template>
    <form v-else @submit.prevent="save">
      <p v-if="reverting">
        {{
          label(
            '恢复继承后，此 CI 将使用项目默认源码。确认解除独立绑定？|Remove this binding and inherit project sources?',
          )
        }}
      </p>
      <fieldset v-else :disabled="busy">
        <p v-if="!hasPrimary && !busy" class="hint">
          {{
            label(
              '请确认有可用的主仓库，已启用并完成连接测试。|Enable a compatible primary repository and test the connection.',
            )
          }}
          <RouterLink :to="remote" target="_blank" rel="noopener">{{
            label('打开仓库管理|Open repositories')
          }}</RouterLink>
        </p>
        <p v-if="!selection && snapshot && !creating" class="hint">
          {{
            label(
              '当前为操作机快照。同步后将改用下列远程仓库。|This is an operator snapshot. Syncing replaces it with the repositories below.',
            )
          }}
        </p>
        <div v-for="(d, i) in drafts" :key="i" class="source-row">
          <div class="bar">
            <strong>{{
              i
                ? label('附加仓库|Additional repository') + ' ' + i
                : label('主仓库|Primary repository')
            }}</strong>
            <button type="button" class="text danger" v-if="i" @click="drafts.splice(i, 1)">
              <Trash2 />{{ label('移除|Remove') }}
            </button>
          </div>
          <div class="source-fields">
            <label
              >{{ label('仓库|Repository')
              }}<select v-searchable required v-model="d.repository" @change="refs(d)">
                <option value="" disabled>
                  {{ label('请选择仓库|Select a repository') }}
                </option>
                <option
                  v-for="r in selectable(i)"
                  :key="r.id"
                  :value="r.id"
                  :disabled="!r.ref_count || r.state === 'pending'"
                  :data-search="r.name + ' ' + r.url"
                >
                  {{ r.name }} · {{ templateNames[r.kind]
                  }}{{ r.ref_count ? '' : label(' · 请先测试连接| · Test connection first') }}
                </option>
              </select></label
            >
            <label
              >{{ label('分支或标签|Branch or tag')
              }}<select v-searchable required v-model="d.branch" :disabled="!d.choices.length">
                <option value="" disabled>
                  {{ label(d.loading ? '加载中…|Loading…' : '请选择版本|Select a revision') }}
                </option>
                <option
                  v-for="v in d.choices"
                  :key="v.ref"
                  :value="v.ref"
                  :data-search="v.ref + ' ' + v.commit"
                >
                  {{ refName(v.ref) }} · {{ v.commit.slice(0, 10) }}
                </option>
              </select></label
            >
            <label v-if="i"
              >{{ label('仓库别名|Alias')
              }}<input
                required
                maxlength="32"
                v-model.trim="d.alias"
                pattern="[a-z][a-z0-9_\-]{0,31}"
                placeholder="shared"
            /></label>
          </div>
          <small v-if="i"
            >.sources/{{ d.alias || '…' }}/ ·
            {{
              label(
                '小写字母开头，可含数字、下划线和连字符，别名不能重复。|Start with a lowercase letter. Use a unique alias with letters, digits, _ or -.',
              )
            }}</small
          >
        </div>
        <button
          type="button"
          class="text"
          v-if="drafts.length < 9"
          :disabled="!selectable(drafts.length).length"
          @click="add()"
        >
          <Plus />{{ label('添加仓库|Add repository') }}
        </button>
      </fieldset>
      <footer class="actions">
        <button
          type="button"
          v-if="!inherited && pid !== 'default' && !required && selection && !reverting"
          :disabled="busy"
          @click="reverting = true"
        >
          {{ label('恢复继承|Use project sources') }}
        </button>
        <button
          type="button"
          :disabled="busy"
          @click="reverting ? (reverting = false) : (open = false)"
        >
          {{ label('取消|Cancel') }}
        </button>
        <button class="primary" :disabled="busy || (!reverting && !valid)">
          <RefreshCw />{{
            label(
              reverting
                ? '确认解除|Remove binding'
                : creating
                  ? '应用到画布|Apply to canvas'
                  : required
                    ? '重新同步|Retry sync'
                    : '同步并绑定|Sync and bind',
            )
          }}
        </button>
      </footer>
    </form>
    <button
      type="button"
      v-if="(error || (canManage && !hasPrimary)) && !waiting"
      :disabled="busy"
      @click="edit"
    >
      {{ label('重新加载|Reload') }}
    </button>
  </Modal>
</template>
<style scoped>
.source-card {
  display: flex;
  align-items: stretch;
  flex-direction: column;
  gap: 8px;
  text-align: left;
  width: 184px;
  flex: none;
  height: auto;
  white-space: normal;
  padding: 14px;
  background: var(--surface);
  border-radius: 10px;
}
.source-label {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  color: var(--link);
}
.source-label b {
  border-radius: 6px;
  background: var(--active);
  padding: 1px 6px;
  font-size: 12px;
}
.source-card .extras,
.source-name > * {
  display: block;
  max-width: 100%;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.source-card small {
  font-size: 12px;
  font-weight: 400;
}
.source-card .configure {
  font-size: 12px;
  color: var(--link);
}
.source-card.vertical {
  width: 100%;
  flex-flow: row wrap;
  justify-content: flex-start;
  align-items: center;
  gap: 6px 16px;
  padding: 10px 14px;
}
.vertical .source-name {
  flex: 1 1 180px;
  min-width: 0;
}
.vertical .extras {
  flex: 1 1 160px;
  min-width: 0;
}
.vertical .configure {
  margin-inline-start: auto;
  white-space: normal;
}
@media (max-width: 600px) {
  .vertical .source-name {
    flex-basis: 100%;
    order: 1;
  }
  .vertical .extras {
    order: 2;
  }
}
.sources-modal {
  width: min(790px, calc(100vw - 28px));
}
.source-fields {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
}
.source-fields label {
  flex: 1 1 180px;
  min-width: 0;
}
.source-fields select,
.source-fields input {
  width: 100%;
  min-width: 0;
}
.source-row {
  border-bottom: 1px solid var(--line);
  padding: 10px 0;
}
.source-row .bar {
  min-height: 30px;
  margin: 0 0 8px;
}
.source-row small {
  display: block;
  margin-top: 8px;
  overflow-wrap: anywhere;
}
.sources-modal footer {
  justify-content: flex-end;
  flex-wrap: wrap;
  margin-top: 14px;
}
.sources-modal code {
  overflow-wrap: anywhere;
}
</style>
