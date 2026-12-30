<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  Archive,
  Package,
  FileCheck,
  Ellipsis,
  History,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Search,
  Workflow,
} from '@lucide/vue'
import { explain, mutation, permits, type Project } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { pipelineName, taskName, templateNames, type Pipeline } from './stages'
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
const props = defineProps<{ project: Project }>()
const path = '/projects/' + props.project.id
const endpoint = path + '/pipelines'
const canEdit = computed(() => permits(props.project, 'pipeline.edit'))
const canRun = computed(
  () => permits(props.project, 'pipeline.run') && !props.project.builds_paused,
)
const archived = ref(false)
const query = useSearchQuery()
const pages = usePages<Pipeline>(() => endpoint + (archived.value ? '?archived=true' : ''))
const { items, loading, error, knownPages, load, pageNumber } = pages
const source = computed(() => items.value.find((item) => item.id === 'default'))
const visible = computed(() => {
  const term = query.value.trim().toLowerCase()
  if (!term) return items.value
  return items.value.filter((item) =>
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
} = useLocalPages(() => visible.value, [query, archived])
const editor = ref<Pipeline>()
const starting = ref(false)
const more = ref<Pipeline>()
const retiring = ref<Pipeline>()
const busy = ref(false)
const formError = ref('')
const notice = ref('')
const submit = mutation()
let disposed = false
function records(p: Pipeline, start = false) {
  return { path: path + '/runs', query: { pipeline_id: p.id, ...(start ? { start: '1' } : {}) } }
}
function reload() {
  pages.reset()
  void load()
}
function switchList() {
  query.value = notice.value = ''
  reload()
}
function start(preset: PipelinePreset) {
  if (!source.value || !canEdit.value || !preset.kind || !preset.branches) return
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
  starting.value = true
}
function saved() {
  editor.value = undefined
  query.value = ''
  notice.value =
    '已保存流水线。后续构建使用新配置。|Pipeline saved. New builds will use this configuration.'
  reload()
}
function exit() {
  editor.value = undefined
  notice.value = ''
  void load('poll')
}
function confirmArchive() {
  formError.value = ''
  retiring.value = more.value
  more.value = undefined
}
async function retire() {
  const p = retiring.value
  if (!p || !canEdit.value || p.id === 'default' || busy.value) return
  busy.value = true
  formError.value = ''
  try {
    await submit(endpoint + '/' + p.id, { version: p.version, archived: true }, 'PATCH')
    if (disposed) return
    retiring.value = undefined
    notice.value = '已归档流水线，执行历史已保留。|Pipeline archived. Run history is preserved.'
    reload()
  } catch (e) {
    formError.value = explain(e)
  } finally {
    busy.value = false
  }
}
onMounted(reload)
onBeforeUnmount(() => {
  disposed = true
  pages.reset()
})
</script>
<template>
  <PipelineCanvas
    v-if="editor"
    :project
    :pipeline="editor"
    @close="exit"
    @restart="restart"
    @saved="saved"
  />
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
          v-if="canEdit && !archived"
          class="primary create-pipeline"
          :disabled="loading || !source || source.kind === 'unbound'"
          aria-haspopup="dialog"
          @click="starting = true"
        >
          <Plus />{{ label('新建流水线|New pipeline') }}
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
    <p v-if="error" class="error" role="alert">{{ translateError(error) }}</p>
    <p v-else-if="source?.kind === 'unbound'" class="card empty">{{ t('runs.noOptions') }}</p>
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
          <button
            class="text pipeline-name"
            :title="pipelineName(item.id, item.name)"
            @click="editor = item"
          >
            <span>{{ pipelineName(item.id, item.name) }}</span>
          </button>
          <small v-if="item.kind !== 'unbound'" class="template">{{
            templateNames[item.kind]
          }}</small>
        </div>
        <PipelinePath class="shape" role="cell" :pipeline="item" />
        <span role="cell" class="version">v{{ item.version }}</span>
        <div role="cell" class="actions">
          <RouterLink
            v-if="canRun && !item.archived"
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
            v-if="canEdit && !item.archived"
            class="text"
            @click="editor = item"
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
      v-if="starting && canEdit && source && source.kind !== 'unbound'"
      :ci-kind="source.kind"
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
          v-if="canEdit && !more.archived && more.id !== 'default'"
          class="text danger"
          @click="confirmArchive"
        >
          <Archive />{{ label('归档流水线|Archive pipeline') }}
        </button>
      </div>
    </Modal>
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
        <button class="destructive" :disabled="busy" @click="retire">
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
.pipeline-list .pipeline-name {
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
