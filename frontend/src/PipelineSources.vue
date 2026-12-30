<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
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
import { type Repository, type Revision, issue, refName } from './repositorySources'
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
}
type Draft = {
  repository: string
  branch: string
  alias: string
  choices: Revision[]
  loading: boolean
}
const props = defineProps<{ project: Project; pipeline?: Pipeline; vertical?: boolean }>()
const emit = defineEmits<{ aliases: [names: string[]]; synced: [] }>()
const canManage = computed(
  () =>
    permits(props.project, 'project.manage') &&
    !props.pipeline?.archived &&
    props.pipeline?.id !== '',
)
const pid = props.pipeline?.id || 'default'
const projectPath = '/projects/' + props.project.id
const remote = projectPath + '/repositories'
const endpoint = remote + '?summary=true' + (pid === 'default' ? '' : '&pipeline_id=' + pid)
const submit = mutation()
const controller = new AbortController()
const { signal } = controller
const rows = ref<Repository[]>([])
const selection = ref<Binding>()
const snapshot = ref<BuildOptions['sources'][number]>()
const inherited = ref(false)
const bindingSHA = ref('')
const open = ref(false)
const busy = ref(false)
const waiting = ref('')
const error = ref('')
const drafts = ref<Draft[]>([])
const reverting = ref(false)
const get = (id: string) => rows.value.find((r) => r.id === id)
const aliases = computed(() => snapshot.value?.extra_sources?.map((r) => r.alias) ?? [])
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
async function refresh() {
  const info = await request<Directory>(endpoint, { signal })
  rows.value = info.items
  inherited.value = !info.binding && pid !== 'default'
  const current = inherited.value
    ? await request<Directory>(remote + '?summary=true', { signal })
    : info
  selection.value = current.binding || undefined
  if (current.binding) {
    const b = current.binding
    snapshot.value = {
      name: b.ref,
      ref: 'git@' + b.commit,
      sha: b.archive_sha,
      extra_sources: b.extra_sources,
    }
  } else if (permits(props.project, 'pipeline.view')) {
    const options = await request<BuildOptions>(projectPath + '/build_options', { signal })
    snapshot.value = options.sources[0]
  }
  emit('aliases', aliases.value)
  return info.binding_sha ?? info.binding?.archive_sha ?? ''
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
function add(b?: Binding | Source) {
  drafts.value.push({
    repository: b?.repository_id || '',
    branch: b?.ref || '',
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
    if (!row.refs.some((v) => v.ref === d.branch)) d.branch = ''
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
async function poll() {
  try {
    const result = await request<Directory>(endpoint, { signal })
    const row = result.items.find((r) => r.id === waiting.value)
    if (row?.state === 'pending') {
      timer = window.setTimeout(poll, 2000)
      return
    }
    waiting.value = ''
    await refresh()
    if (!row || row.state !== 'succeeded' || row.operation !== 'sync' || !result.binding) {
      error.value = issue(row?.error || 'repository_changed')
      return
    }
    open.value = false
    emit('synced')
  } catch (e) {
    waiting.value = ''
    error.value = message(e)
  }
}
async function save() {
  if (busy.value || !canManage.value || waiting.value) return
  busy.value = true
  error.value = ''
  try {
    if (reverting.value && selection.value) {
      await submit(
        projectPath + '/pipelines/' + pid + '/source',
        undefined,
        'DELETE',
        selection.value.archive_sha,
      )
      await refresh()
      open.value = false
      emit('synced')
      return
    }
    if (!valid.value) return
    const [primary, ...others] = drafts.value
    const selected = (d: Draft) => d.choices.find((x) => x.ref === d.branch)!
    await submit(
      remote + '/' + primary.repository + '/sync',
      {
        version: get(primary.repository)!.version,
        pipeline_id: pid,
        ...selected(primary),
        extra_sources: others.map((d) => ({
          repository_id: d.repository,
          alias: d.alias,
          ...selected(d),
        })),
      },
      'POST',
      bindingSHA.value,
    )
    waiting.value = primary.repository
    timer = window.setTimeout(poll, 1000)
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
    await refresh()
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
      <b>{{ snapshot ? 1 + aliases.length : 0 }}</b></span
    >
    <span class="source-name">
      <strong>{{ name }}</strong>
      <small v-if="error">{{ label('加载失败，点击重试|Load failed · Retry') }}</small>
      <small v-else-if="waiting">{{ label('同步中…|Syncing…') }}</small>
      <small v-else-if="revision">{{ revision }}</small>
    </span>
    <small v-if="aliases.length" class="extras" :title="aliases.join(' · ')"
      >{{ label('附加 |Extra ') }}{{ aliases.join(' · ') }}</small
    >
    <span class="configure"
      >{{
        label(
          inherited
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
          pid === 'default'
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
            '新建时继承项目源码。保存后可为此 CI 单独配置仓库。|New pipelines inherit project sources. Save first to configure independent repositories.',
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
    <template v-else-if="!rows.length && !busy">
      <p>
        {{
          label(
            '请先在仓库管理中添加仓库并测试连接。|Add a repository and test the connection in Repositories first.',
          )
        }}
      </p>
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
        <p v-if="!selection && snapshot" class="hint">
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
          v-if="!inherited && pid !== 'default' && selection && !reverting"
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
            label(reverting ? '确认解除|Remove binding' : '同步并绑定|Sync and bind')
          }}
        </button>
      </footer>
    </form>
    <button type="button" v-if="error && !waiting" :disabled="busy" @click="edit">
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
