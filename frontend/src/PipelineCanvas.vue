<script setup lang="ts">
import { computed, ref, onBeforeUnmount } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  GitBranch,
  GripVertical,
  Package,
  Plus,
  Save,
  Trash2,
  Pencil,
  ChevronLeft,
  ChevronRight,
} from '@lucide/vue'
import { ApiError, explain, mutation, permits, type TaskOptions, type Project } from './api'
import { label } from './navigation'
import { translateError } from './i18n'
import {
  stageName,
  taskType,
  taskName,
  maxTasks,
  stageSets,
  templateNames,
  archiveNotice,
  stageTitle,
  pipelineName,
  validGroups,
  type Pipeline,
} from './stages'
import {
  tasks,
  moveColumn,
  placeTask,
  removeTask,
  type Position,
  type Column,
} from './pipelineTasks'
import PipelineTaskEditor from './PipelineTaskEditor.vue'
import PipelineTasks from './PipelineTasks.vue'
import PipelineSteps from './PipelineSteps.vue'
import Modal from './Modal.vue'

const props = defineProps<{ project: Project; pipeline: Pipeline }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const kind = props.pipeline.kind
const editing = computed(() => !props.pipeline.archived && permits(props.project, 'pipeline.edit'))
const creating = !props.pipeline.id
const fixed = props.pipeline.id === 'default'
const name = ref('')
const columns = ref<Column[]>([])
const activeTask = ref('')
const options = ref<Record<string, TaskOptions>>({})
const dirty = computed(
  () =>
    JSON.stringify(options.value) !== JSON.stringify(props.pipeline.task_options || {}) ||
    name.value.trim() !== (props.pipeline.name || '') ||
    columns.value.length !== props.pipeline.groups.length ||
    columns.value.some(
      (c, i) =>
        c.name.trim() !== (props.pipeline.group_names?.[i] || '') ||
        c.tasks.join() !== props.pipeline.groups[i].join(),
    ),
)
const count = computed(() => columns.value.reduce((n, c) => n + c.tasks.length, 0))
const instances = computed(() => columns.value.flatMap((c) => c.tasks))
const missing = computed(() =>
  kind === 'unbound' || kind === 'archive'
    ? []
    : stageSets[kind].filter((key) => !columns.value.some((c) => c.tasks.includes(key))),
)
const valid = computed(
  () =>
    validGroups(
      kind,
      columns.value.map((c) => c.tasks),
    ) &&
    (fixed ||
      (name.value.trim() &&
        name.value.trim().toLowerCase() !== 'default' &&
        name.value.trim() !== '默认流水线' &&
        [...name.value.trim()].length <= 64)),
)
const busy = ref(false)
const conflict = ref(false)
const discarding = ref(false)
const error = ref('')
const feedback = ref('')
const target = ref<Position>()
const dragging = ref<{ column: number; task?: string }>()
const hovered = ref('')
const scroll = ref<HTMLElement>()
const submit = mutation()
let disposed = false
function reset() {
  activeTask.value = ''
  options.value = { ...props.pipeline.task_options }
  name.value = props.pipeline.name
  columns.value = props.pipeline.groups.map((tasks, i) => ({
    tasks: [...tasks],
    name: props.pipeline.group_names?.[i] || '',
  }))
  error.value = feedback.value = ''
  target.value = undefined
}
reset()
function addTemplate() {
  if (kind !== 'unbound' && !columns.value.length)
    columns.value = (kind === 'archive' ? ['build'] : stageSets[kind]).map((task) => ({
      name: '',
      tasks: [task],
    }))
}
function close() {
  if (editing.value && dirty.value) discarding.value = true
  else emit('close')
}
function configure(key: string) {
  if (!busy.value) activeTask.value = key
}
function applyTask(option?: TaskOptions) {
  const key = activeTask.value
  if (!editing.value || !key || busy.value) return
  if (option) options.value[key] = option
  else delete options.value[key]
  feedback.value = error.value = activeTask.value = ''
}
function remove(task: string) {
  if (!editing.value || busy.value) return
  const next = removeTask(columns.value, task)
  delete options.value[task]
  if (next.promoted && options.value[next.promoted]) {
    options.value[task] = options.value[next.promoted]
    delete options.value[next.promoted]
  }
  columns.value = next.columns
  feedback.value = activeTask.value = ''
}
function update(next?: Column[]) {
  if (!next) {
    feedback.value =
      kind === 'site'
        ? '站点打包必须在浏览器测试之前，且每个阶段最多 3 个任务。|Bundle before browser tests. A stage supports up to 3 tasks.'
        : '请移动到不同位置，每个阶段最多 3 个任务。|Choose another position. A stage supports up to 3 tasks.'
    return
  }
  columns.value = next
  feedback.value = error.value = ''
}
function choose(key: string) {
  if (target.value) update(placeTask(kind, columns.value, key, target.value))
  target.value = undefined
}
function candidate(index: number, parallel: boolean) {
  const from = dragging.value
  if (!from) return
  if (from.task) return placeTask(kind, columns.value, from.task, { index, parallel })
  return moveColumn(
    kind,
    columns.value,
    from.column,
    parallel || index <= from.column ? index : index - 1,
  )
}
function start(event: DragEvent, column: number, task?: string) {
  if (!editing.value || busy.value) {
    event.preventDefault()
    return
  }
  dragging.value = { column, task }
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData('text/plain', task || String(column))
  }
}
function hover(event: DragEvent, index: number, parallel: boolean) {
  if (!dragging.value) return
  event.preventDefault()
  const allowed = !!candidate(index, parallel)
  hovered.value = allowed ? (parallel ? 'group' : 'slot') + index : ''
  if (event.dataTransfer) event.dataTransfer.dropEffect = allowed ? 'move' : 'none'
}
function stop() {
  dragging.value = undefined
  hovered.value = ''
}
function drop(index: number, parallel: boolean) {
  if (dragging.value) update(candidate(index, parallel))
  stop()
}
async function save() {
  if (!editing.value || busy.value || conflict.value || !valid.value || !dirty.value) return
  const base = '/projects/' + props.project.id
  const path = fixed
    ? base + '/pipeline'
    : base + '/pipelines' + (creating ? '' : '/' + props.pipeline.id)
  const groups = columns.value.map((c) => c.tasks)
  const body = {
    ...(creating ? {} : { version: props.pipeline.version }),
    ...(fixed ? {} : { name: name.value.trim() }),
    ...(Object.keys(options.value).length || props.pipeline.task_options
      ? { task_options: options.value }
      : {}),
    stages: groups.flat(),
    groups,
    group_names: columns.value.map((c) => c.name.trim()),
  }
  error.value = feedback.value = ''
  const bytes = (json: string) => new TextEncoder().encode(json).byteLength
  // The API also bounds the Go-encoded options inserted into the Job environment.
  const assignment = JSON.stringify(options.value).replace(/[<>&\u2028\u2029]/g, '000000')
  if (bytes(JSON.stringify(body)) > 64 * 1024 || bytes(assignment) > 64 * 1024) {
    feedback.value =
      '流水线配置超过 64 KiB，请减少任务参数后重试。|Pipeline exceeds 64 KiB. Reduce task parameters and try again.'
    return
  }
  busy.value = true
  try {
    await submit(path, body, creating ? 'POST' : 'PATCH')
    if (!disposed) emit('saved')
  } catch (e) {
    conflict.value =
      e instanceof ApiError &&
      (e.code === 'pipeline_changed' || e.code === 'pipeline_unavailable' || e.status === 412)
    if (e instanceof ApiError && e.code === 'pipeline_name_taken')
      feedback.value = '流水线名称已存在。|That pipeline name is already in use.'
    else if (e instanceof ApiError && e.code === 'pipeline_limit')
      feedback.value = '每个模板最多 32 条命名流水线。|Up to 32 named pipelines per template.'
    else error.value = explain(e)
  } finally {
    busy.value = false
  }
}
onBeforeUnmount(() => {
  disposed = true
})
</script>

<template>
  <section class="pipeline-editor" :aria-busy="busy">
    <div class="bar">
      <button class="text back" :disabled="busy" @click="close">
        <ArrowLeft />{{ label('流水线列表|Pipelines') }}
      </button>
      <h2>
        {{
          label(
            creating
              ? '新建流水线|New pipeline'
              : editing
                ? '编辑流水线|Edit pipeline'
                : '流水线详情|Pipeline details',
          )
        }}
      </h2>
      <div v-if="editing" class="actions">
        <button class="reset-pipeline" :disabled="busy || !dirty || conflict" @click="reset">
          {{ label('还原|Reset') }}
        </button>
        <button
          class="primary save-pipeline"
          :disabled="busy || !dirty || !valid || conflict"
          @click="save"
        >
          <Save />{{ label('保存编排|Save pipeline') }}
        </button>
      </div>
    </div>
    <div class="card">
      <div class="config">
        <strong v-if="!editing || fixed">{{ pipelineName(pipeline.id, pipeline.name) }}</strong>
        <label v-else
          >{{ label('流水线名称|Pipeline name')
          }}<input
            name="pipeline_name"
            v-model="name"
            :disabled="busy"
            required
            maxlength="64"
            :placeholder="label('例如：主分支 CI|Example: Main branch CI')"
        /></label>
        <span v-if="kind !== 'unbound'" class="badge">{{ templateNames[kind] }}</span>
        <small v-if="!creating">{{ label('版本 |Version ') }}{{ pipeline.version }}</small>
        <div class="actions">
          <button
            class="icon"
            :aria-label="label('向左滚动|Scroll left')"
            @click="scroll?.scrollBy({ left: -245, behavior: 'smooth' })"
          >
            <ChevronLeft />
          </button>
          <button
            class="icon"
            :aria-label="label('向右滚动|Scroll right')"
            @click="scroll?.scrollBy({ left: 245, behavior: 'smooth' })"
          >
            <ChevronRight />
          </button>
        </div>
      </div>
      <div class="hint">
        <span>{{
          label(
            editing
              ? '拖动标题调整顺序，拖动任务到同一阶段并行执行。双击编辑任务，再次添加会创建副本。|Drag headers to reorder stages and tasks to group them in parallel. Double-click to edit or add a task again to create a copy.'
              : '阶段依次执行，同阶段的任务并行执行。|Stages run in sequence. Tasks in a stage run in parallel.',
          )
        }}</span>
        <button v-if="editing && !columns.length" :disabled="busy" @click="addTemplate">
          {{ label('使用模板|Use template') }}
        </button>
      </div>
      <div
        class="flow-scroll"
        tabindex="0"
        ref="scroll"
        :aria-label="label('流水线画布|Pipeline canvas')"
      >
        <div class="flow" @dragend="stop">
          <div class="fixed">
            <GitBranch /><strong>{{ stageName('prepare') }}</strong
            ><small>{{ label('固定|Fixed') }}</small>
          </div>
          <template v-for="i in columns.length + 1" :key="i">
            <div
              class="slot"
              :class="{ over: hovered === 'slot' + (i - 1) }"
              @dragover="hover($event, i - 1, false)"
              @drop.prevent="drop(i - 1, false)"
            >
              <button
                v-if="editing"
                :disabled="busy || count >= maxTasks"
                class="add-stage"
                :title="label('插入阶段|Insert stage')"
                :aria-label="label('插入阶段 |Insert stage ') + i"
                @click="target = { index: i - 1, parallel: false }"
              >
                <Plus />
              </button>
            </div>
            <div
              v-if="i <= columns.length"
              class="stage-column"
              :class="{ over: hovered === 'group' + (i - 1) }"
              @dragover="hover($event, i - 1, true)"
              @drop.prevent="drop(i - 1, true)"
            >
              <div
                class="stage-head"
                :draggable="editing && !busy"
                @dragstart="start($event, i - 1)"
              >
                <GripVertical v-if="editing" />
                <span class="number">{{ i }}</span>
                <input
                  v-if="editing"
                  maxlength="64"
                  :aria-label="label('阶段名称 |Stage name ') + i"
                  :placeholder="stageTitle(i - 1)"
                  v-model="columns[i - 1].name"
                  :disabled="busy"
                />
                <strong v-else>{{ stageTitle(i - 1, columns[i - 1].name) }}</strong>
                <Pencil v-if="editing" />
              </div>
              <div class="branching">
                <div
                  class="task"
                  v-for="key in columns[i - 1].tasks"
                  :key="key"
                  :data-stage="key"
                  tabindex="0"
                  role="group"
                  :aria-label="taskName(key, options)"
                  @dblclick="configure(key)"
                  @keydown.enter.self.prevent="configure(key)"
                  @keydown.space.self.prevent="configure(key)"
                  :draggable="editing && !busy"
                  @dragstart.stop="start($event, i - 1, key)"
                >
                  <component :is="tasks[taskType(key)]?.icon" />
                  <span class="task-label" :title="taskName(key, options)"
                    >{{ taskName(key, options)
                    }}<small v-if="options[key]"
                      >{{ options[key].timeout_seconds }} s ·
                      {{ Object.keys(options[key].parameters || {}).length }}
                      {{ label('参数|params') }}</small
                    ></span
                  >
                  <button
                    class="icon edit-task"
                    type="button"
                    :aria-label="
                      label(editing ? '编辑任务 |Edit task ' : '任务详情 |Task details ') +
                      taskName(key, options)
                    "
                    aria-haspopup="dialog"
                    :disabled="busy"
                    @click.stop="configure(key)"
                    @dblclick.stop
                  >
                    <Pencil v-if="editing" /><span v-else>…</span>
                  </button>
                  <button
                    v-if="editing"
                    class="icon remove"
                    :aria-label="label('移除 |Remove ') + taskName(key, options)"
                    :disabled="busy"
                    @click="remove(key)"
                  >
                    <Trash2 />
                  </button>
                </div>
              </div>
              <div v-if="editing" class="column-actions">
                <button
                  class="icon"
                  :aria-label="label('左移 |Move left ') + stageTitle(i - 1, columns[i - 1].name)"
                  :disabled="busy || !moveColumn(kind, columns, i - 1, i - 2)"
                  @click="update(moveColumn(kind, columns, i - 1, i - 2))"
                >
                  <ArrowLeft />
                </button>
                <button
                  class="text add-parallel"
                  :disabled="busy || count >= maxTasks || columns[i - 1].tasks.length >= 3"
                  @click="target = { index: i - 1, parallel: true }"
                >
                  <Plus />{{ label('并行任务|Parallel task') }}
                </button>
                <button
                  class="icon"
                  :aria-label="label('右移 |Move right ') + stageTitle(i - 1, columns[i - 1].name)"
                  :disabled="busy || !moveColumn(kind, columns, i - 1, i)"
                  @click="update(moveColumn(kind, columns, i - 1, i))"
                >
                  <ArrowRight />
                </button>
              </div>
            </div>
          </template>
          <div class="fixed">
            <Package /><strong>{{ stageName('archive') }}</strong
            ><small>{{ label('固定|Fixed') }}</small>
          </div>
        </div>
      </div>
      <div class="summary">
        <span v-if="kind === 'archive' && !count">{{
          label('请至少添加一个构建或测试任务。|Add at least one build or test task.')
        }}</span>
        <span v-else-if="missing.length"
          >{{ label('必须添加 |Required tasks: ') }}{{ missing.map(stageName).join(' · ') }}</span
        >
        <span v-else
          >{{ columns.length }} {{ label('个阶段|stages') }} · {{ count }}/{{ maxTasks }}
          {{ label('个任务|tasks') }}</span
        >
        <span v-if="kind === 'archive'">{{ label(archiveNotice) }}</span>
        <span v-if="kind === 'site'">{{
          label('所有打包任务须早于浏览器测试。|All bundles must precede browser tests.')
        }}</span>
      </div>
    </div>
    <p v-if="feedback" class="error" role="alert">{{ label(feedback) }}</p>
    <p v-if="error" class="error" role="alert">{{ translateError(error) }}</p>
    <button v-if="conflict" @click="$emit('close')">{{ label('重新加载列表|Reload list') }}</button>
    <PipelineSteps v-if="instances.length" :kind :stages="instances" />
    <PipelineTaskEditor
      v-if="activeTask"
      :task="activeTask"
      :options="options[activeTask]"
      :readonly="!editing"
      @remove="remove(activeTask)"
      @apply="applyTask"
      @close="activeTask = ''"
    />
    <PipelineTasks
      v-if="target && kind !== 'unbound'"
      :kind
      :target
      :columns
      @close="target = undefined"
      @choose="choose"
    />
    <Modal
      v-if="discarding"
      :title="label('放弃未保存的编排？|Discard unsaved changes?')"
      :busy="false"
      error=""
      @close="discarding = false"
    >
      <div class="actions">
        <button @click="discarding = false">{{ label('继续编辑|Keep editing') }}</button><button
          class="destructive"
          @click="$emit('close')"
        >
          {{ label('放弃修改|Discard') }}
        </button>
      </div>
    </Modal>
  </section>
</template>
<style scoped>
.pipeline-editor {
  min-width: 0;
}
.bar {
  justify-content: flex-start;
}
.actions {
  margin-left: auto;
  flex-wrap: wrap;
}
.back {
  padding-left: 0;
}
.config,
.config label,
.hint,
.summary {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.config {
  padding: 12px 18px;
  border-bottom: 1px solid var(--line);
}
.config label {
  font-weight: 550;
  font-size: 13px;
  min-width: 0;
}
.config input {
  width: min(290px, 100%);
  min-width: 0;
}
.hint,
.summary {
  font-size: 13px;
  justify-content: space-between;
  color: var(--muted);
  padding: 14px 18px;
}
.flow-scroll {
  overflow: auto;
  overscroll-behavior-x: contain;
  scrollbar-color: var(--line) transparent;
  background-color: var(--canvas);
  background-image: radial-gradient(var(--line) 0.9px, transparent 0.9px);
  background-size: 16px 16px;
  border-block: 1px solid var(--line);
}
.flow {
  display: flex;
  align-items: center;
  min-width: 100%;
  width: max-content;
  justify-content: center;
  padding: 32px 18px;
  min-height: 265px;
}
.fixed,
.stage-column {
  flex: none;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 12px;
  box-shadow: 0 3px 12px #12457309;
}
.fixed {
  width: 110px;
  min-height: 102px;
  text-align: center;
  display: grid;
  place-items: center;
  gap: 5px;
  font-size: 13px;
  padding: 12px;
}
.fixed svg,
.task > svg {
  color: var(--link);
}
.stage-column {
  width: 213px;
}
.stage-column.over {
  border-color: var(--accent);
  background: var(--active);
}
.stage-head,
.task,
.column-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}
.stage-head {
  padding: 8px;
  min-height: 48px;
  background: var(--subtle);
  border-radius: 11px 11px 0 0;
}
.stage-head input {
  padding: 5px 1px;
  border: 1px solid transparent;
  background: transparent;
  min-width: 0;
  flex: 1;
  font-weight: 600;
  font-size: 13px;
  text-overflow: ellipsis;
}
.stage-head input::placeholder {
  color: var(--ink);
  opacity: 1;
}
.stage-head input:hover,
.stage-head input:focus {
  border-color: var(--line);
  background: var(--surface);
}
.stage-head svg {
  width: 15px;
  color: var(--muted);
}
.number {
  display: grid;
  place-items: center;
  min-width: 22px;
  height: 22px;
  border-radius: 50%;
  font-size: 12px;
  background: var(--active);
  color: var(--active-text);
}
[draggable='true'] {
  cursor: grab;
}
.branching {
  display: grid;
  gap: 10px;
  padding: 14px;
  position: relative;
}
.branching:has(.task + .task)::before {
  content: '';
  position: absolute;
  inset: 38px 5px;
  border-inline: 1px solid var(--line);
}
.task {
  position: relative;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 8px;
  min-height: 52px;
  padding: 6px 4px 6px 10px;
  font-size: 13px;
  font-weight: 550;
}
.task::before,
.task::after {
  content: '';
  position: absolute;
  width: 10px;
  top: 50%;
  border-top: 1px solid var(--line);
}
.task::before {
  right: 100%;
}
.task::after {
  left: 100%;
}
.task:hover {
  border-color: var(--accent);
}
.task-label {
  min-width: 0;
  flex: 1;
  overflow-wrap: anywhere;
}
.task-label small {
  display: block;
  font-size: 11px;
  font-weight: 400;
}
.remove,
.edit-task {
  color: var(--muted);
}
.edit-task:hover {
  color: var(--link);
}
.task button {
  padding: 3px;
  min-height: 30px;
  flex: none;
}
.task button svg {
  width: 14px;
  height: 14px;
}
.task {
  gap: 4px;
}
.remove:hover:enabled {
  color: light-dark(#b62639, #ff8896);
}
.column-actions {
  padding: 0 6px 6px;
  justify-content: space-between;
  gap: 0;
}
.column-actions button,
.remove {
  font-size: 12px;
  min-height: 32px;
  padding: 5px;
}
.column-actions svg,
.remove svg {
  width: 15px;
  height: 15px;
}
.add-parallel {
  gap: 3px;
}
.slot {
  height: 150px;
  width: 46px;
  display: grid;
  place-items: center;
  position: relative;
}
.slot::before {
  content: '';
  position: absolute;
  width: 100%;
  border-top: 2px solid var(--line);
}
.add-stage {
  position: relative;
  border-radius: 50%;
  color: white;
  background: var(--accent);
  border: 0;
  width: 27px;
  height: 27px;
  padding: 0;
  min-height: 0;
  box-shadow: 0 0 0 4px var(--canvas);
}
.add-stage:hover:enabled,
.over .add-stage {
  background: var(--active-text);
  color: var(--surface);
  transform: scale(1.1);
}
.summary {
  font-size: 12px;
}
.error {
  margin-top: 12px;
}
@media (max-width: 600px) {
  .config {
    padding: 10px;
  }
  .config label {
    width: 100%;
    gap: 5px;
  }
  .config input {
    width: 100%;
  }
  .hint,
  .summary {
    padding: 10px;
    font-size: 12px;
  }
  .flow {
    padding: 20px 10px;
  }
  .add-stage {
    width: 33px;
    height: 33px;
  }
  .bar .actions {
    margin-left: 0;
  }
}
</style>
