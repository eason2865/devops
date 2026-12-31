<script setup lang="ts">
import { computed, inject, onBeforeUnmount, onMounted, ref, watch, nextTick } from 'vue'
import { routeLocationKey, routerKey } from 'vue-router'
import { projectDrafts, type PipelineDraft } from './pipelineDrafts'
import { useVisibleRefresh } from './useVisibleRefresh'
import {
  Copy,
  Archive,
  Package,
  FileCheck,
  Ellipsis,
  History,
  Pencil,
  Play,
  Shield,
  Plus,
  RefreshCw,
  Search,
  Workflow,
} from '@lucide/vue'
import { ApiError, explain, mutation, page, permits, type Project, type User } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import {
  editAccessNote,
  mayEditPipeline,
  pipelineName,
  runAccessNote,
  taskName,
  templateNames,
  type Pipeline,
} from './stages'
import PipelineAccess from './PipelineAccess.vue'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'
import { usePages } from './usePages'
import { useSearchQuery } from './useSearchQuery'
import AdminList from './AdminList.vue'
import PipelineCanvas from './PipelineCanvas.vue'
import PipelineStart, { type PipelinePreset } from './PipelineStart.vue'
import PipelinePath from './PipelinePath.vue'
import Modal from './Modal.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; me?: User }>()
const drafts = projectDrafts(props.me?.id, props.project.id)
const router = inject(routerKey, null)
const route = inject(routeLocationKey, null)
const path = '/projects/' + props.project.id
const endpoint = path + '/pipelines'
const projectRun = computed(() => permits(props.project, 'pipeline.run'))
const canRun = computed(() => projectRun.value && !props.project.builds_paused)
const archived = ref(route?.query.archived === 'true')
const canSelectSource = computed(() => permits(props.project, 'project.manage'))
const canManageAccess = computed(
  () => canSelectSource.value && permits(props.project, 'pipeline.view'),
)
const accessTarget = ref<{ pipeline: Pipeline; action: 'run' | 'edit' }>()
watch(canManageAccess, (allowed) => {
  if (!allowed) accessTarget.value = undefined
})
function accessSaved() {
  notice.value =
    accessTarget.value?.action === 'edit'
      ? '已更新编辑权限。|Edit access updated.'
      : '已更新运行权限。|Run access updated.'
  accessTarget.value = undefined
  void load('poll')
}
const canCreate = computed(
  () =>
    permits(props.project, 'pipeline.edit') &&
    !!source.value &&
    (source.value.kind !== 'unbound' || canSelectSource.value),
)
const query = useSearchQuery()
const pages = usePages<Pipeline>(
  () => endpoint + (archived.value ? '?archived=true' : ''),
  undefined,
  'archived-pipelines',
)
const { items, loading, error, knownPages, load, pageNumber } = pages
const source = computed(() => items.value.find((item) => item.id === 'default'))
const visible = computed(() => {
  const term = archived.value ? '' : query.value.trim().toLowerCase()
  const active = items.value.filter((item) => item.kind !== 'unbound')
  if (!term) return active
  return active.filter((item) =>
    [
      pipelineName(item.id, item.name),
      item.kind,
      item.kind === 'unbound' ? '' : templateNames[item.kind],
      ...(item.group_names || []),
      ...(item.stages || []).flatMap((id) => [id, taskName(id, item.task_options)]),
    ].some((text) => text.toLowerCase().includes(term)),
  )
})
const {
  pageRows,
  pageNumber: activePage,
  pageCount,
} = useLocalPages(() => visible.value, [query, archived], 20, 'pipelines')
const editor = ref<Pipeline>()
const copyName = ref('')
function requiresSource(p: Pipeline) {
  return source.value?.kind === 'unbound' || (p.kind !== 'archive' && source.value?.kind !== p.kind)
}
function canCopy(p: Pipeline) {
  return (
    canCreate.value &&
    !p.archived &&
    p.kind !== 'unbound' &&
    (canSelectSource.value || !requiresSource(p))
  )
}
function staleDraft(p: Pipeline) {
  const stored = p.id && mayEditPipeline(p, props.project) ? drafts.read(p.id) : undefined
  if (stored && stored.original.version !== p.version) return stored
}
function draftFor(p: Pipeline) {
  if (!mayEditPipeline(p, props.project)) return
  const draft = drafts.read(p.id)
  if (
    draft?.original.version === p.version &&
    draft.original.kind === p.kind &&
    (!draft.source || canSelectSource.value)
  )
    return draft
}
const existingDraft = computed(() => editor.value && draftFor(editor.value))
const newDraft = computed(() => {
  const draft = drafts.read('')
  return draft && canCopy(draft.original) && (!draft.source || canSelectSource.value)
    ? draft
    : undefined
})
const detailError = ref('')
const selectedID = computed(() =>
  route?.path === endpoint && typeof route.query.pipeline_id === 'string'
    ? route.query.pipeline_id
    : '',
)
let detailLoad: AbortController | undefined
const starting = ref(false)
const more = ref<Pipeline>()
function configureAccess(action: 'run' | 'edit') {
  if (!more.value || !canManageAccess.value) return
  accessTarget.value = { pipeline: more.value, action }
  more.value = undefined
}
const older = computed(() => more.value && staleDraft(more.value))
const retiring = ref<Pipeline>()
const busy = ref(false)
const formError = ref('')
const notice = ref('')
const submit = mutation()
let disposed = false
function records(p: Pipeline, start = false) {
  return { path: path + '/runs', query: { pipeline_id: p.id, ...(start ? { start: '1' } : {}) } }
}
function link(item: Pipeline) {
  return {
    path: endpoint,
    query: { ...route?.query, pipeline_id: item.id, archived: item.archived ? 'true' : undefined },
  }
}
function inspect(item: Pipeline, event?: MouseEvent) {
  if (event && (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey)) return
  event?.preventDefault()
  if (router) void router.push(link(item))
  else editor.value = item
}
async function showDetail() {
  detailLoad?.abort()
  detailError.value = ''
  const id = selectedID.value
  if (!id) return
  let item = items.value.find((p) => p.id === id)
  if (!item && (loading.value || error.value)) return
  if (!item && archived.value && /^[1-9][0-9]{0,18}$/.test(id)) {
    // Archive pages are ordered by ID, exclusive of their cursor. Shared
    // links should resolve with a single request even for a late page.
    detailLoad = new AbortController()
    const { signal } = detailLoad
    try {
      const archivedPage = await page<Pipeline>(
        endpoint + '?archived=true',
        id === '1' ? '' : String(BigInt(id) - 1n),
        signal,
      )
      if (signal.aborted) return
      item = archivedPage.items.find((p) => p.id === id)
    } catch (e) {
      if (!signal.aborted) detailError.value = explain(e)
      return
    }
  }
  if (item && item.kind !== 'unbound') editor.value = item
  else
    detailError.value = label(
      '流水线不存在、已归档或无权访问。|This pipeline is unavailable, archived or inaccessible.',
    )
}
function reload() {
  pages.reset()
  void load()
}
watch([selectedID, () => route?.query.archived === 'true'], ([id], [previous]) => {
  if (route?.path !== endpoint) return
  detailLoad?.abort()
  editor.value = undefined
  copyName.value = ''
  detailError.value = ''
  if (archived.value !== (route.query.archived === 'true')) {
    archived.value = route.query.archived === 'true'
    reload()
  } else if (!id && previous && !loading.value) void load('poll', true)
})
// Back/Forward may target a different page while a refresh is still in flight.
// Only resolve the current URL and never replace an already open editor.
watch(
  [selectedID, loading],
  ([id, reading]) => {
    if (id && !reading && !editor.value) void showDetail()
  },
  { flush: 'post' },
)
function switchList() {
  notice.value = ''
  if (!router) query.value = ''
  else
    void router.replace({
      path: endpoint,
      query: { archived: archived.value ? 'true' : undefined },
    })
  void reload()
}
function create() {
  if (newDraft.value) editor.value = newDraft.value.original
  else starting.value = true
}
function duplicate(stored?: PipelineDraft) {
  const from = stored?.original ?? more.value
  if (!from || !canCopy(from)) return
  more.value = undefined
  if (newDraft.value) {
    notice.value =
      '请先保存或放弃新建草稿，再复制流水线。|Save or discard your new draft before copying another pipeline.'
    return
  }
  const baseName = stored?.name || pipelineName(from.id, from.name)
  let count = 0
  do {
    const suffix = label(' 副本| copy') + (++count > 1 ? ' ' + count : '')
    copyName.value = [...baseName].slice(0, 64 - suffix.length).join('') + suffix
  } while (items.value.some((p) => p.name === copyName.value))
  const copy = {
    ...from,
    id: '',
    version: '0',
    source_required: false,
    name: '',
    run_restricted: false,
    can_run: undefined,
    edit_restricted: false,
    can_edit: undefined,
  }
  if (stored) {
    copy.branches = stored.columns.map((c) => c.branches)
    copy.groups = copy.branches.map((stage) => stage.flat())
    copy.group_names = stored.columns.map((c) => c.name)
    copy.stages = copy.groups.flat()
    copy.task_options = stored.options
  }
  editor.value = copy
}
function start(preset: PipelinePreset) {
  if (!canCreate.value || !preset.kind || !preset.branches) return
  const { kind, branches } = preset
  starting.value = false
  editor.value = {
    id: '',
    name: '',
    version: '0',
    archived: false,
    kind,
    branches,
    groups: branches.map((stage) => stage.flat()),
    group_names: branches.map(() => ''),
    stages: branches.flat(2),
  }
}
function restart() {
  editor.value = undefined
  copyName.value = ''
  starting.value = true
}
async function leaveEditor(saved = false) {
  editor.value = undefined
  detailError.value = ''
  copyName.value = ''
  if (router && selectedID.value) {
    await nextTick()
    const list = { path: endpoint, query: { ...route?.query, pipeline_id: undefined } }
    if (router.options.history.state.back === router.resolve(list).fullPath) router.back()
    else await router.replace(list)
  } else if (saved) void reload()
  else void load('poll', true)
}
function saved(requiresSource: boolean) {
  if (editor.value) drafts.discard(editor.value.id)
  notice.value = requiresSource
    ? editor.value?.id
      ? '已保存编排。请打开该流水线的源码节点重新同步。|Pipeline saved. Reopen Sources to retry sync.'
      : '已保存编排，源码同步成功后即可运行。|Pipeline saved. Run it once the source sync succeeds.'
    : '已保存流水线。后续构建使用新配置。|Pipeline saved. New builds will use this configuration.'
  if (!selectedID.value) query.value = ''
  void leaveEditor(true)
}
function exit() {
  notice.value = ''
  void leaveEditor()
}
useVisibleRefresh(
  () =>
    !editor.value && !archived.value && !loading.value && items.value.some((p) => p.source_required)
      ? 15000
      : 0,
  () => void pages.poll(),
)
function confirmArchive() {
  formError.value = ''
  retiring.value = more.value
  more.value = undefined
}
async function retire() {
  const p = retiring.value
  if (!p || !mayEditPipeline(p, props.project) || p.id === 'default' || busy.value) return
  busy.value = true
  formError.value = ''
  try {
    await submit(endpoint + '/' + p.id, { version: p.version, archived: true }, 'PATCH')
    if (disposed) return
    drafts.discard(p.id)
    retiring.value = undefined
    notice.value = '已归档流水线，执行历史已保留。|Pipeline archived. Run history is preserved.'
    reload()
  } catch (e) {
    if (e instanceof ApiError && e.code === 'ci_edit_forbidden') {
      retiring.value = { ...p, can_edit: false }
      void load('poll')
    }
    formError.value = explain(e)
  } finally {
    busy.value = false
  }
}
onMounted(() => void load())
onBeforeUnmount(() => {
  disposed = true
  detailLoad?.abort()
  pages.reset()
})
</script>
<template>
  <PipelineCanvas
    v-if="editor"
    :project
    :key="editor.id"
    :pipeline="editor"
    :draft="existingDraft"
    :stale="!!staleDraft(editor)"
    :can-keep="!!me?.id"
    :require-source="!editor.id && requiresSource(editor)"
    :copy-name="copyName"
    @keep="drafts.keep"
    @discard="drafts.discard(editor.id)"
    @close="exit"
    @restart="restart"
    @saved="saved"
  />
  <section v-else-if="selectedID" class="card empty">
    <p v-if="detailError || error" role="alert">{{ detailError || translateError(error) }}</p>
    <p v-else role="status">{{ t('shell.loading') }}</p>
    <button v-if="error || detailError" @click="reload">{{ t('shell.retry') }}</button>
    <button @click="exit">{{ label('流水线列表|Pipelines') }}</button>
  </section>
  <section v-else class="pipelines">
    <div class="bar">
      <h2>{{ label('CI 流水线|CI pipelines') }}</h2>
      <div class="actions">
        <button
          :disabled="loading"
          :aria-label="t('runs.refresh')"
          :title="t('runs.refresh')"
          @click="reload"
        >
          <RefreshCw />
        </button>
        <button
          v-if="canCreate && !archived"
          class="primary create-pipeline"
          :disabled="loading"
          :aria-haspopup="newDraft ? undefined : 'dialog'"
          @click="create"
        >
          <Plus />{{
            label(newDraft ? '继续新建草稿|Resume new draft' : '新建流水线|New pipeline')
          }}
        </button>
      </div>
    </div>
    <div class="filters">
      <label v-if="!archived" class="search">
        <Search /><input
          type="search"
          :aria-label="label('搜索流水线|Search pipelines')"
          :placeholder="label('搜索流水线、模板、阶段或任务|Search pipelines, templates or tasks')"
          v-model="query"
        />
      </label>
      <select
        v-searchable
        :aria-label="label('流水线状态|Pipeline status')"
        v-model="archived"
        @change="switchList"
      >
        <option :value="false">{{ label('使用中|Active') }}</option>
        <option :value="true">{{ label('已归档|Archived') }}</option>
      </select>
    </div>
    <p v-if="notice" role="status" class="success">{{ label(notice) }}</p>
    <p v-if="!projectRun && !archived" role="status">{{ runAccessNote({}, projectRun) }}</p>
    <p v-if="error" class="error" role="alert">{{ translateError(error) }}</p>
    <p v-else-if="source?.kind === 'unbound' && !visible.length && !canCreate" class="card empty">
      {{ t('runs.noOptions') }}
    </p>
    <AdminList
      v-else-if="visible.length"
      class="pipeline-list"
      title="CI 流水线|CI pipelines"
      :columns="[
        '流水线 / 模板|Pipeline / Template',
        '执行顺序|Stage sequence',
        '版本|Version',
        '操作|Actions',
      ]"
    >
      <article v-for="item in archived ? visible : pageRows" :key="item.id" role="row">
        <div role="cell" class="line-name">
          <Workflow class="pipeline-symbol" />
          <a
            class="text pipeline-name"
            :href="router?.resolve(link(item)).href"
            :title="pipelineName(item.id, item.name)"
            @click="inspect(item, $event)"
          >
            <span>{{ pipelineName(item.id, item.name) }}</span>
          </a>
          <small v-if="item.kind !== 'unbound'" class="template"
            >{{ templateNames[item.kind]
            }}<template v-if="draftFor(item)"> · {{ label('草稿|Draft') }}</template
            ><template v-else-if="staleDraft(item)">
              · {{ label('旧版草稿|Older draft') }}</template
            ></small
          >
          <small v-if="item.source_required" class="pending">{{
            label('源码待同步 · 打开编排查看|Source pending · Open pipeline')
          }}</small>
          <small
            v-if="item.run_restricted || (projectRun && item.can_run === false)"
            class="pending"
            >{{ runAccessNote(item, projectRun) }}</small
          >
          <small v-if="editAccessNote(item, project)" class="pending">{{
            editAccessNote(item, project)
          }}</small>
        </div>
        <PipelinePath class="shape" role="cell" :pipeline="item" />
        <span role="cell" class="version">v{{ item.version }}</span>
        <div role="cell" class="actions">
          <RouterLink
            v-if="canRun && item.can_run !== false && !item.archived && !item.source_required"
            class="run"
            :to="records(item, true)"
            :aria-label="label('运行|Run') + ' ' + pipelineName(item.id, item.name)"
            :title="label('运行|Run')"
            ><Play /><span>{{ label('运行|Run') }}</span></RouterLink
          >
          <RouterLink
            :to="records(item)"
            :title="label('执行记录|Runs')"
            :aria-label="label('执行记录|Runs') + ' ' + pipelineName(item.id, item.name)"
            ><History /><span>{{ label('记录|Runs') }}</span></RouterLink
          >
          <button
            v-if="mayEditPipeline(item, project)"
            class="text"
            @click="inspect(item)"
            :title="label('编辑|Edit')"
            :aria-label="label('编辑|Edit') + ' ' + pipelineName(item.id, item.name)"
          >
            <Pencil />
          </button>
          <button
            class="text"
            :title="label('更多|More')"
            :aria-label="label('更多操作|More actions') + ' ' + pipelineName(item.id, item.name)"
            @click="more = item"
            aria-haspopup="dialog"
          >
            <Ellipsis />
          </button>
        </div>
      </article>
    </AdminList>
    <section v-else class="card empty" role="status">
      {{ loading ? t('shell.loading') : label('没有符合条件的流水线|No matching pipelines') }}
    </section>
    <ListPager v-if="!archived" v-model="activePage" :pages="pageCount" :disabled="loading" />
    <ListPager
      v-else
      cursor
      :model-value="pageNumber"
      :pages="knownPages"
      @update:model-value="load"
      :disabled="loading"
    />
    <PipelineStart
      v-if="starting && canCreate && source"
      :ci-kind="source.kind === 'unbound' ? 'archive' : source.kind"
      @choose="start"
      @close="starting = false"
    />
    <Modal
      v-if="more"
      :title="pipelineName(more.id, more.name)"
      :busy="false"
      error=""
      @close="more = undefined"
    >
      <div class="more-actions">
        <button
          v-if="canManageAccess"
          type="button"
          class="text"
          name="ci_access"
          @click="configureAccess('run')"
        >
          <Shield />{{ label('运行权限|Run access') }}
        </button>
        <button
          v-if="canManageAccess && !more.archived"
          type="button"
          class="text"
          name="ci_edit_access"
          @click="configureAccess('edit')"
        >
          <Shield />{{ label('编辑权限|Edit access') }}
        </button>
        <button v-if="canCopy(more)" type="button" class="text copy-pipeline" @click="duplicate()">
          <Copy />{{ label('复制流水线|Copy pipeline') }}
        </button>
        <button
          v-if="older && canCopy(older.original)"
          type="button"
          class="text copy-older-draft"
          @click="duplicate(older)"
        >
          <Copy />{{ label('用旧版草稿新建|Create from older draft') }}
        </button>
        <RouterLink
          v-if="permits(project, 'pipeline.view')"
          :to="{ path: path + '/artifacts', query: { pipeline_id: more.id } }"
          ><Package />{{ label('制品|Artifacts') }}</RouterLink
        >
        <RouterLink
          v-if="permits(project, 'checks.view')"
          :to="{ path: path + '/reports', query: { pipeline_id: more.id } }"
          ><FileCheck />{{ label('质量报告|Quality reports') }}</RouterLink
        >
        <button
          v-if="mayEditPipeline(more, project) && more.id !== 'default'"
          class="text danger"
          @click="confirmArchive"
        >
          <Archive />{{ label('归档流水线|Archive pipeline') }}
        </button>
      </div>
    </Modal>
    <PipelineAccess
      v-if="accessTarget && canManageAccess"
      :project-id="project.id"
      :pipeline="accessTarget.pipeline"
      :action="accessTarget.action"
      @close="accessTarget = undefined"
      @saved="accessSaved"
    />
    <Modal
      v-if="retiring"
      :title="label('归档流水线|Archive pipeline')"
      :busy
      :error="formError"
      @close="retiring = undefined"
    >
      <strong>{{ retiring.name }}</strong>
      <p>
        {{
          label(
            '归档后无法在此流水线上发起新构建。历史记录与原始配置快照仍会保留。|Archiving prevents new builds. Prior runs and their configuration snapshots are kept.',
          )
        }}
      </p>
      <div class="actions paging">
        <button :disabled="busy" @click="retiring = undefined">{{ t('workspace.cancel') }}</button>
        <button
          v-if="mayEditPipeline(retiring, project)"
          class="destructive"
          :disabled="busy"
          @click="retire"
        >
          {{ label('确认归档|Archive') }}
        </button>
      </div>
    </Modal>
  </section>
</template>
<style scoped>
.more-actions {
  display: grid;
  gap: 6px;
}
.more-actions a,
.more-actions button {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 8px;
  padding: 8px;
  min-height: 40px;
}
.more-actions a:hover {
  background: var(--subtle);
  border-radius: 6px;
}
.filters {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  margin: 0 0 14px;
}
.filters .search {
  width: min(310px, 100%);
  flex: 1 1 140px;
  min-width: 0;
  max-width: 340px;
}
.filters input {
  width: 100%;
}
.filters select {
  width: auto;
  max-width: 100%;
}
.pipeline-list {
  --columns: minmax(148px, 0.6fr) minmax(0, 1.4fr) 50px 208px;
  --compact-columns: minmax(0, 1fr) auto;
  --compact-areas: 'identity version' 'shape shape' 'actions actions';
}
.line-name {
  display: grid;
  grid-template-columns: 30px minmax(0, 1fr);
  align-items: center;
  gap: 1px 9px;
  min-width: 0;
}
.pipeline-symbol {
  grid-row: span 2;
  width: 30px;
  height: 30px;
  padding: 6px;
  background: var(--active);
  border-radius: 8px;
  color: var(--link);
}
.template {
  font-size: 12px;
  color: var(--muted);
}
.line-name .pending {
  grid-column: 2;
  font-size: 12px;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.pipeline-list .pipeline-name {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  padding: 0;
  min-height: 24px;
  min-width: 0;
  text-align: start;
  font-weight: 600;
}
.pipeline-list article {
  padding-block: 12px;
}
.pipeline-list .run {
  color: var(--active-text);
  background: var(--active);
  border-radius: 6px;
  padding: 4px 9px;
  min-height: 30px;
}
.pipeline-list .run:hover {
  box-shadow: inset 0 0 0 1px var(--accent);
}
.pipeline-name span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.shape,
.version {
  font-size: 12px;
  color: var(--muted);
}
.actions a {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-height: 34px;
  padding: 0 4px;
}
.actions a svg {
  width: 15px;
  height: 15px;
}
article .actions {
  gap: 4px;
}
.paging {
  margin-top: 16px;
}
@container admin-list (max-width:660px) {
  .line-name {
    grid-area: identity;
    flex-wrap: wrap;
  }
  .version {
    grid-area: version;
    justify-self: end;
  }
  .shape {
    grid-area: shape;
    margin: 6px 0;
  }
  article .actions {
    grid-area: actions;
    gap: 6px;
  }
  .actions a {
    min-width: 36px;
    min-height: 38px;
  }
}
</style>
