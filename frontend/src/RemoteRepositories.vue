<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { CirclePower, Pencil, Plus, Search, Trash2 } from '@lucide/vue'
import { ApiError, explain, mutation, page, permits, type Project } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { templateNames, archiveNotice, type TemplateKind } from './stages'
import { useLocalPages } from './useLocalPages'
import { usePages } from './usePages'
import ListPager from './ListPager.vue'
import AdminList from './AdminList.vue'
import CellText from './CellText.vue'
import Modal from './Modal.vue'

type Revision = { ref: string; commit: string }
type Settings = { name: string; url: string; kind: TemplateKind; enabled: boolean }
type Repository = Settings &
  Revision & {
    id: string
    version: string
    active: boolean
    state: 'idle' | 'pending' | 'succeeded' | 'failed'
    operation: '' | 'probe' | 'sync'
    error: string
    ref_count: number
    refs: Revision[]
  }
type Action = 'add' | 'edit' | 'sync' | 'remove' | 'probe' | 'toggle'
const props = defineProps<{ project: Project; extraSources?: boolean }>()
const emit = defineEmits<{ synced: [] }>()
const endpoint = computed(() => '/projects/' + props.project.id + '/repositories')
const manage = computed(() => permits(props.project, 'project.manage'))
const list = usePages<Repository>(() => endpoint.value + '?summary=true')
const { items, loading, error } = list
const query = ref('')
const { pageRows, pageNumber, pageCount } = useLocalPages(() => {
  const q = query.value.trim().toLowerCase()
  return items.value.filter((row) =>
    [row.name, row.url, row.ref, row.commit].some((value) => value?.toLowerCase().includes(q)),
  )
}, [query])
const syncing = computed(() =>
  items.value.some((row) => row.state === 'pending' && row.operation === 'sync'),
)
const titles = {
  add: '新增仓库|Add repository',
  edit: '编辑仓库|Edit repository',
  remove: '删除仓库|Delete repository',
  sync: '同步源码|Sync source',
  probe: '测试连接|Test connection',
  toggle: '启用或停用|Enable or disable',
}
const failures: Record<string, string> = {
  repository_conflict:
    '仓库名称或地址重复，或项目正在同步。|This name or URL is already in use, or a sync is in progress.',
  repository_changed:
    '仓库正在同步或已变更，请刷新后重试。|The repository changed or is syncing. Refresh and retry.',
  repository_active: '请先切换主仓库。|Switch the primary repository first.',
  repository_limit:
    '每个项目最多 64 个远程仓库。|Each project supports up to 64 remote repositories.',
  invalid_repository:
    '请检查仓库名称、HTTPS 地址和构建类型。|Check the repository name, HTTPS URL and build template.',
  connector_unavailable:
    'Git 连接器不可用，请检查连接器状态。|Git connector unavailable. Check the connector.',
  repository_not_allowed:
    '请确认连接器已为此项目授权该仓库地址。|Authorize this repository URL for this project on the connector.',
  ref_changed:
    '远程版本已变更，请重新测试连接，再选择版本。|The revision changed. Test the connection again and reselect the revision.',
  connection_failed:
    '连接失败，请检查仓库地址和连接器凭据。|Check the repository URL and connector credentials.',
  too_many_refs:
    '分支和标签合计最多 2000 条，引用列表不得超过 1 MiB。请清理后重新测试连接。|Up to 2,000 branches and tags combined, with a 1 MiB limit on the reference list. Reduce the list and test again.',
  source_too_large:
    '源码包过大，请缩减仓库内容。|Source archive too large. Reduce the repository size.',
  source_changed:
    '当前源码已变更，请刷新后重新确认。|The source changed. Refresh and confirm again.',
  permission_revoked:
    '授权已撤销，请联系项目维护者。|Access revoked. Contact a project maintainer.',
  operation_timeout:
    '操作超时，请检查连接器后重试。|Operation timed out. Check the connector and retry.',
  source_busy:
    '请等待项目中的构建完成后再同步。|Wait for active project builds to finish before syncing.',
  extra_sources:
    '当前项目已绑定附加仓库，请先在操作机调整绑定。|This project has additional repositories. Update bindings on the operator host first.',
}
function issue(code: string) {
  return label(
    Object.hasOwn(failures, code)
      ? failures[code]
      : '操作失败，请检查 Git 连接器。|Operation failed. Check the Git connector.',
  )
}
function state(row: Repository) {
  if (row.state === 'failed') return label('失败|Failed')
  if (row.state === 'pending')
    return row.operation === 'sync' ? label('同步中|Syncing') : label('连接中|Testing')
  if (row.state === 'succeeded')
    return row.operation === 'sync' ? label('已同步|Synced') : label('连接成功|Connected')
  return label('未测试|Not tested')
}
function refName(value: string) {
  return value.startsWith('refs/tags/')
    ? label('标签|Tag') + ' · ' + value.slice(10)
    : label('分支|Branch') + ' · ' + value.replace(/^refs\/heads\//, '')
}
const busy = ref(false)
const message = ref('')
const selected = ref<Repository>()
const mode = ref<Action>()
const draft = ref<Settings>({ name: '', url: '', kind: 'site', enabled: true })
const revision = ref('')
const chosen = computed(() => selected.value?.refs?.find((item) => item.ref === revision.value))
const validURL = computed(() => {
  const url = draft.value.url.trim()
  return (
    url.length <= 512 &&
    !url.includes('..') &&
    /^https:\/\/[a-z0-9][a-z0-9.-]*[a-z0-9](\/[a-zA-Z0-9_-][a-zA-Z0-9._-]*){2,}$/.test(url)
  )
})
let send = mutation()
let lookup: AbortController | undefined
const fetching = ref(false)
let epoch = 0
let timer: number | undefined
let binding: string | undefined
let pending = false
let retries = 0
function suspend() {
  window.clearTimeout(timer)
}
async function load() {
  suspend()
  const generation = epoch
  await list.load('poll')
  if (generation !== epoch || busy.value || loading.value) return
  if (!error.value) {
    retries = 0
    pending = items.value.some((row) => row.state === 'pending')
    if (mode.value === 'sync' && selected.value) {
      const row = items.value.find((item) => item.id === selected.value?.id)
      if (!row || row.version !== selected.value.version || !canSync(row)) {
        close()
        message.value = issue(row?.error || 'repository_changed')
      }
    }
    const current = items.value.find((row) => row.active)
    const key = current ? [current.id, current.commit, current.ref].join(':') : ''
    if (binding !== undefined && binding !== key) emit('synced')
    binding = key
  }
  // A failed read clears visible rows. Keep tracking an accepted Git operation
  // across transient outages without retrying the mutation itself.
  if (!document.hidden && pending) {
    if (error.value && ++retries > 4) return
    timer = window.setTimeout(load, 2500 * 2 ** Math.max(0, retries - 1))
  }
}
function visible() {
  if (document.hidden) suspend()
  else if (!busy.value) void load()
}
function reset() {
  epoch++
  pending = false
  retries = 0
  binding = undefined
  suspend()
  list.reset()
  send = mutation()
  query.value = message.value = ''
  busy.value = false
  close()
}
watch(
  [endpoint, manage],
  () => {
    reset()
    void load()
  },
  { immediate: true },
)
onMounted(() => document.addEventListener('visibilitychange', visible))
onBeforeUnmount(() => {
  reset()
  document.removeEventListener('visibilitychange', visible)
})
async function revisions(row: Repository) {
  const controller = new AbortController()
  lookup = controller
  fetching.value = true
  try {
    const result = await page<Repository>(
      endpoint.value + '?repository_id=' + row.id,
      '',
      controller.signal,
    )
    if (controller.signal.aborted) return
    const current = result.items.find((item) => item.id === row.id)
    if (!current || current.version !== row.version || !canSync(current)) {
      message.value = issue('repository_changed')
      void load()
      return
    }
    selected.value = current
  } catch (e) {
    if (!controller.signal.aborted) message.value = explain(e)
  } finally {
    if (lookup === controller) fetching.value = false
  }
}
function close() {
  lookup?.abort()
  lookup = undefined
  fetching.value = false
  mode.value = undefined
  selected.value = undefined
  revision.value = message.value = ''
}
function edit(action: Action, row?: Repository) {
  if (!manage.value || busy.value || row?.state === 'pending') return
  close()
  selected.value = row
  draft.value = {
    name: row?.name ?? '',
    url: row?.url ?? '',
    kind: row?.kind ?? 'site',
    enabled: row?.enabled ?? true,
  }
  if (action === 'sync' && row && !row.refs.length) void revisions(row)
  if (action === 'toggle' || action === 'probe') void save(action)
  else mode.value = action
}
function canSync(row: Repository) {
  return (
    row.enabled &&
    (row.ref_count ?? row.refs.length) > 0 &&
    row.state !== 'pending' &&
    !(row.operation === 'probe' && row.state === 'failed') &&
    !['permission_revoked', 'ref_changed', 'too_many_refs'].includes(row.error) &&
    !syncing.value &&
    !props.extraSources
  )
}
function valid(action: Action) {
  const row = selected.value
  if (!manage.value || busy.value) return false
  if (action !== 'add' && (!row || row.state === 'pending')) return false
  if (action === 'sync')
    return !loading.value && !error.value && !!row && canSync(row) && !!chosen.value
  if (action === 'remove') return !row?.active
  if (action === 'probe') return row?.enabled
  if (action === 'toggle') return true
  return !!draft.value.name.trim() && validURL.value
}
async function save(action: Action) {
  if (!valid(action)) return
  const generation = epoch
  const row = selected.value
  const path = endpoint.value + (row ? '/' + row.id : '')
  const version = row?.version
  busy.value = true
  message.value = ''
  suspend()
  try {
    if (action === 'remove') await send(path + '?version=' + version, undefined, 'DELETE')
    else if (action === 'probe') await send(path + '/probe', { version })
    else if (action === 'sync')
      await send(path + '/sync', { version, ref: revision.value, commit: chosen.value!.commit })
    else {
      const data = draft.value
      await send(
        path,
        {
          name: data.name.trim(),
          url: data.url.trim(),
          kind: data.kind,
          enabled: action === 'toggle' ? !data.enabled : data.enabled,
          version,
        },
        row ? 'PATCH' : 'POST',
      )
    }
    if (generation !== epoch) return
    if (action === 'probe' || action === 'sync') pending = true
    close()
    if (action === 'add') query.value = ''
  } catch (e) {
    if (generation !== epoch) return
    if (
      e instanceof ApiError &&
      e.code !== 'repository_conflict' &&
      [403, 404, 409, 412].includes(e.status)
    )
      close()
    message.value =
      e instanceof ApiError && e.code && Object.hasOwn(failures, e.code)
        ? issue(e.code)
        : explain(e)
  } finally {
    if (generation === epoch) {
      busy.value = false
      await load()
    }
  }
}
</script>

<template>
  <section class="remotes">
    <div class="bar">
      <h3>{{ label('远程仓库|Remote repositories') }}</h3>
      <div class="actions">
        <label class="search"
          ><Search /><input
            type="search"
            v-model="query"
            :aria-label="label('搜索仓库|Search repositories')"
            :placeholder="label('名称、地址、提交|Name, URL, commit')"
        /></label>
        <button
          class="primary"
          v-if="manage"
          :disabled="busy || loading || !!error"
          @click="edit('add')"
        >
          <Plus />{{ label(titles.add) }}
        </button>
      </div>
    </div>
    <p v-if="message && !mode" class="error" role="alert">{{ translateError(message) }}</p>
    <p v-if="error" role="alert" class="error">
      {{ translateError(error) }}
      <button @click="load()" :disabled="loading">{{ t('shell.retry') }}</button>
    </p>
    <p v-else-if="loading && !items.length" role="status">{{ t('shell.loading') }}</p>
    <AdminList
      v-else-if="pageRows.length"
      title="远程仓库|Remote repositories"
      :class="{ readonly: !manage }"
      :columns="[
        '仓库 / 地址|Repository / URL',
        '版本|Revision',
        '状态|Status',
        ...(manage ? ['操作|Actions'] : []),
      ]"
    >
      <article role="row" v-for="row in pageRows" :key="row.id">
        <div role="cell" class="name">
          <strong
            ><CellText :text="row.name" /><span v-if="row.active" class="badge succeeded">{{
              label('主仓库|Primary')
            }}</span></strong
          >
          <small><CellText :text="row.url" /></small>
        </div>
        <div role="cell" class="revision">
          <CellText
            v-if="row.ref"
            :text="refName(row.ref)"
            :detail="row.ref + ' · ' + row.commit"
          />
          <span v-else>{{ row.ref_count ?? row.refs.length }} {{ label('个引用|refs') }}</span>
          <small
            >{{ templateNames[row.kind] }} <code>{{ row.commit?.slice(0, 10) }}</code></small
          >
        </div>
        <div role="cell" class="state">
          <span :class="['badge', row.state]">{{
            row.enabled ? state(row) : label('已停用|Disabled')
          }}</span>
          <small v-if="row.state === 'failed'" class="danger"
            ><CellText :text="issue(row.error)"
          /></small>
        </div>
        <div role="cell" class="actions" v-if="manage">
          <button
            class="text probe"
            :disabled="busy || !row.enabled || row.state === 'pending'"
            @click="edit('probe', row)"
          >
            {{ label(titles.probe) }}
          </button>
          <button class="text sync" :disabled="busy || !canSync(row)" @click="edit('sync', row)">
            {{ label(titles.sync) }}
          </button>
          <button
            class="text edit"
            :disabled="busy || row.state === 'pending'"
            :aria-label="label(titles.edit) + ' ' + row.name"
            :title="label(titles.edit)"
            @click="edit('edit', row)"
          >
            <Pencil />
          </button>
          <button
            class="text toggle"
            :disabled="busy || row.state === 'pending'"
            :aria-label="
              (row.enabled ? label('停用|Disable') : label('启用|Enable')) + ' ' + row.name
            "
            :title="row.enabled ? label('停用|Disable') : label('启用|Enable')"
            @click="edit('toggle', row)"
          >
            <CirclePower />
          </button>
          <button
            class="text danger remove"
            :disabled="busy || row.active || row.state === 'pending'"
            :title="
              row.active
                ? label('主仓库不可删除|Cannot delete the primary repository')
                : label(titles.remove)
            "
            :aria-label="label(titles.remove) + ' ' + row.name"
            @click="edit('remove', row)"
          >
            <Trash2 />
          </button>
        </div>
      </article>
    </AdminList>
    <p role="status" v-else class="empty card">
      {{
        query
          ? label('没有匹配的仓库|No matching repositories')
          : label('暂未登记远程仓库|No remote repositories yet')
      }}
    </p>
    <ListPager v-model="pageNumber" :pages="pageCount" />
    <small v-if="manage">{{
      extraSources
        ? issue('extra_sources')
        : label(
            '先测试连接获取分支和标签，再同步选定提交。|Test the connection to list branches and tags, then sync a commit.',
          )
    }}</small>
  </section>
  <Modal v-if="mode" :title="label(titles[mode])" :busy :error="message" @close="close">
    <form @submit.prevent="save(mode)">
      <fieldset :disabled="busy">
        <template v-if="mode === 'add' || mode === 'edit'">
          <label
            >{{ label('仓库名称|Repository name')
            }}<input name="name" maxlength="64" autofocus required v-model="draft.name"
          /></label>
          <label
            >HTTPS URL<input
              name="url"
              type="url"
              maxlength="512"
              :disabled="selected?.active"
              autocomplete="off"
              required
              v-model="draft.url"
              placeholder="https://git.example.org/team/app.git"
          /></label>
          <small :class="{ danger: draft.url && !validURL }">{{
            label(
              '请填写连接器为当前项目授权的完整地址，不含账号、密码、端口或参数。凭据由连接器管理。|Use the exact URL authorized for this project. Omit credentials, ports and query parameters. Credentials are managed by the connector.',
            )
          }}</small>
          <label
            >{{ label('构建模板|Build template')
            }}<select name="kind" v-model="draft.kind" v-searchable :disabled="selected?.active">
              <option v-for="(name, kind) in templateNames" :key="kind" :value="kind">
                {{ name }}
              </option>
            </select></label
          >
          <small v-if="draft.kind === 'archive'">{{ label(archiveNotice) }}</small>
          <label class="enable"
            ><input name="enabled" type="checkbox" v-model="draft.enabled" />{{
              label('启用|Enabled')
            }}</label
          >
        </template>
        <template v-else-if="selected">
          <strong>{{ project.name }} · {{ selected.name }}</strong>
          <code>{{ selected.url }}</code>
          <template v-if="mode === 'sync'">
            <p v-if="fetching" role="status">{{ t('shell.loading') }}</p>
            <label v-else-if="selected.refs.length"
              >{{ label('分支或标签|Branch or tag')
              }}<select v-searchable name="ref" required v-model="revision">
                <option value="" disabled>
                  {{ label('选择分支或标签|Select a branch or tag') }}
                </option>
                <option
                  v-for="r in selected.refs"
                  :key="r.ref"
                  :value="r.ref"
                  :data-search="r.ref + ' ' + r.commit"
                >
                  {{ refName(r.ref) }} · {{ r.commit.slice(0, 10) }}
                </option>
              </select></label
            >
            <code v-if="chosen">{{ chosen.commit }}</code>
            <small v-if="selected.kind === 'archive'">{{ label(archiveNotice) }}</small>
            <p>
              {{
                label(
                  '同步将替换当前项目的主仓库和源码版本，影响后续构建。已有构建记录不变。|Sync replaces the primary repository and revision for future builds. Existing runs are unchanged.',
                )
              }}
            </p>
          </template>
          <p v-else>
            {{
              label(
                '仅删除项目内的仓库登记，远程代码不受影响。|Remove the registration from this project. The remote repository is unaffected.',
              )
            }}
          </p>
        </template>
      </fieldset>
      <div class="actions">
        <button type="button" @click="close" :disabled="busy">{{ t('workspace.cancel') }}</button>
        <button
          type="submit"
          :class="mode === 'remove' ? 'destructive' : 'primary'"
          :disabled="!valid(mode)"
        >
          {{
            mode === 'sync'
              ? label('确认替换并同步|Replace and sync')
              : mode === 'remove'
                ? label('确认删除|Delete')
                : t('workspace.save')
          }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.remotes {
  margin-bottom: 20px;
}
.admin-list {
  --columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(87px, 0.75fr) 302px;
  --compact-columns: minmax(0, 1fr) auto;
  --compact-areas: 'name state' 'revision revision' 'actions actions';
}
.admin-list:lang(zh) {
  --columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(87px, 0.75fr) 230px;
}
.admin-list.readonly {
  --columns: minmax(145px, 1.5fr) minmax(120px, 1fr) minmax(88px, 1fr);
  --compact-areas: 'name state' 'revision revision';
  --last-align: left;
}
.name strong,
.enable {
  display: flex;
  align-items: center;
  gap: 7px;
}
.name .badge {
  flex: none;
}
article small,
.remotes > small {
  display: block;
  margin-top: 4px;
}
article .actions {
  gap: 2px;
  flex-wrap: wrap;
}
.state .danger {
  font-size: 12px;
}
.enable input {
  width: auto;
}
.bar .actions {
  flex: 1;
  min-width: min(100%, 440px);
  flex-wrap: wrap;
  max-width: 100%;
}
.bar .search {
  width: min(268px, 100%);
}
.bar .search input {
  min-width: 0;
  max-width: 100%;
}
@media (max-width: 480px) {
  .bar .search {
    flex: 1 1 130px;
  }
  article .actions {
    gap: 0;
  }
}
code {
  overflow-wrap: anywhere;
}
@container admin-list (max-width: 660px) {
  .name {
    grid-area: name;
  }
  .state {
    grid-area: state;
    max-width: 115px;
    text-align: right;
  }
  .revision {
    grid-area: revision;
  }
  article .actions {
    grid-area: actions;
    justify-content: flex-start;
  }
}
</style>
