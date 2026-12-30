<script setup lang="ts">
import { computed, nextTick, ref, onBeforeUnmount, onMounted } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  Copy,
  GripVertical,
  Package,
  Plus,
  Save,
  Trash2,
  Pencil,
  ChevronLeft,
  ChevronRight,
  Columns3,
  Rows3,
  GitFork,
  Maximize2,
} from '@lucide/vue'
import { ApiError, explain, mutation, permits, type TaskOptions, type Project } from './api'
import { label } from './navigation'
import { translateError } from './i18n'
import {
  stageName,
  atomicPaths,
  taskType,
  taskName,
  maxTasks,
  stageSets,
  templateNames,
  archiveNotice,
  stageTitle,
  pipelineName,
  validGroups,
  validTaskPath,
  type Pipeline,
} from './stages'
import {
  tasks,
  moveColumn,
  nextTask,
  placeTask,
  removeTask,
  type Position,
  type Column,
} from './pipelineTasks'
import PipelineTaskEditor from './PipelineTaskEditor.vue'
import PipelineTasks from './PipelineTasks.vue'
import PipelineSteps from './PipelineSteps.vue'
import PipelineSources from './PipelineSources.vue'
import Modal from './Modal.vue'

const props = defineProps<{ project: Project; pipeline: Pipeline }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const kind = ref(props.pipeline.kind)
const aliases = ref<string[]>([])
const sourcePipeline = computed(() => ({ ...props.pipeline, kind: kind.value }))
const editing = computed(() => !props.pipeline.archived && permits(props.project, 'pipeline.edit'))
const creating = !props.pipeline.id
const fixed = props.pipeline.id === 'default'
const name = ref('')
const columns = ref<Column[]>([])
const activeTask = ref('')
const pending = ref<Column[]>()
const switching = ref<Pipeline['kind']>()
const options = ref<Record<string, TaskOptions>>({})
const dirty = computed(
  () =>
    kind.value !== props.pipeline.kind ||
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
  kind.value === 'unbound' || kind.value === 'archive'
    ? []
    : stageSets[kind.value].filter((key) => !instances.value.includes(key)),
)
const invalid = computed(() =>
  instances.value.filter((key) => {
    const type = taskType(key)
    if (!Object.hasOwn(atomicPaths, type)) return false
    const option = options.value[key]
    return (
      !validTaskPath(type, option?.path || '') ||
      (option?.source_alias && !aliases.value.includes(option.source_alias))
    )
  }),
)
const valid = computed(
  () =>
    !invalid.value.length &&
    validGroups(
      kind.value,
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
const width = ref(0)
const layouts = [
  { id: 'auto', name: '自适应|Fit', icon: Maximize2 },
  { id: 'horizontal', name: '横向|Horizontal', icon: Columns3 },
  { id: 'vertical', name: '纵向|Vertical', icon: Rows3 },
] as const
const layout = ref<(typeof layouts)[number]['id']>('auto')
const compact = computed(() => width.value > 0 && width.value < 610)
const overflow = computed(() => {
  // Endpoints, padding and gaps are fixed. Only count real stages here.
  const required = 184 + 110 + 36 + 46 + columns.value.length * (264 + 46)
  return width.value > 0 && required > width.value
})
const vertical = computed(
  () => compact.value || layout.value === 'vertical' || (layout.value === 'auto' && overflow.value),
)
const parallelStages = computed(
  () => columns.value.filter((column) => column.tasks.length > 1).length,
)
let observer: ResizeObserver | undefined
onMounted(() => {
  if (!scroll.value) return
  width.value = scroll.value.clientWidth
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(([entry]) => {
      width.value = entry.contentRect.width
    })
    observer.observe(scroll.value)
  }
})
const submit = mutation()
let disposed = false
function reset() {
  closeTask()
  kind.value = props.pipeline.kind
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
function requestKind(event: Event) {
  const select = event.target as HTMLSelectElement
  const next = select.value === 'archive' ? 'archive' : props.pipeline.kind
  select.value = kind.value
  if (next === kind.value) return
  switching.value = next
  if (instances.value.every((id) => Object.hasOwn(atomicPaths, taskType(id)))) changeKind()
}
function changeKind() {
  if (!creating || !switching.value || busy.value) return
  kind.value = switching.value
  switching.value = undefined
  columns.value = columns.value
    .map((column) => ({
      ...column,
      tasks: column.tasks.filter((id) => Object.hasOwn(atomicPaths, taskType(id))),
    }))
    .filter((column) => column.tasks.length)
  for (const id of Object.keys(options.value))
    if (!instances.value.includes(id)) delete options.value[id]
  error.value = feedback.value = ''
}
function addTemplate() {
  if (kind.value !== 'unbound' && !columns.value.length)
    columns.value = (kind.value === 'archive' ? ['build'] : stageSets[kind.value]).map((task) => ({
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
function closeTask() {
  pending.value = undefined
  activeTask.value = ''
}
function reveal(key: string) {
  void nextTick(() =>
    scroll.value?.querySelector<HTMLElement>('[data-stage="' + key + '"]')?.focus(),
  )
}
function copyTask(key: string, index: number) {
  if (!editing.value || busy.value || count.value >= maxTasks) return
  const id = nextTask(columns.value, taskType(key))
  const parallel = columns.value[index].tasks.length < 3
  const next = placeTask(kind.value, columns.value, id, {
    index: parallel ? index : index + 1,
    parallel,
  })
  update(next)
  if (!next) return
  const original = options.value[key]
  if (original) options.value[id] = { ...original, parameters: { ...original.parameters } }
  reveal(id)
}
function taskSource(id: string) {
  const task = options.value[id]
  return (
    (task?.source_alias || label('主仓库|Primary')) + ' · ' + (task?.path || label('根目录|Root'))
  )
}
function applyTask(option?: TaskOptions) {
  const key = activeTask.value
  if (!editing.value || !key || busy.value) return
  if (pending.value) update(pending.value)
  if (option) options.value[key] = option
  else delete options.value[key]
  feedback.value = error.value = ''
  closeTask()
  reveal(key)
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
      kind.value === 'site'
        ? '站点打包必须在浏览器测试之前，且每个阶段最多 3 个任务。|Bundle before browser tests. A stage supports up to 3 tasks.'
        : '请移动到不同位置，每个阶段最多 3 个任务。|Choose another position. A stage supports up to 3 tasks.'
    return
  }
  columns.value = next
  feedback.value = error.value = ''
}
function choose(key: string) {
  if (!target.value) return
  const next = placeTask(kind.value, columns.value, key, target.value)
  target.value = undefined
  if (next && Object.hasOwn(atomicPaths, taskType(key))) {
    pending.value = next
    configure(key)
  } else {
    update(next)
    if (next) reveal(key)
  }
}
function candidate(index: number, parallel: boolean) {
  const from = dragging.value
  if (!from) return
  if (from.task) return placeTask(kind.value, columns.value, from.task, { index, parallel })
  return moveColumn(
    kind.value,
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
    ...(creating && kind.value !== props.pipeline.kind ? { kind: kind.value } : {}),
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
    else if (e instanceof ApiError && e.code === 'source_alias_missing')
      feedback.value =
        '任务引用的附加仓库不可用，请检查源码配置并重新选择仓库。|A referenced repository is unavailable. Check the sources and update the affected tasks.'
    else error.value = explain(e)
  } finally {
    busy.value = false
  }
}
onBeforeUnmount(() => {
  observer?.disconnect()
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
        <label v-if="creating && pipeline.kind !== 'archive' && pipeline.kind !== 'unbound'">
          {{ label('模板|Template') }}
          <select v-searchable name="kind" :value="kind" :disabled="busy" @change="requestKind">
            <option :value="pipeline.kind">
              {{ templateNames[pipeline.kind] }} · {{ label('可发布|Deployable') }}
            </option>
            <option value="archive">{{ label('自由编排|Custom') }} · Archive CI</option>
          </select>
        </label>
        <span v-else-if="kind !== 'unbound'" class="badge">{{ templateNames[kind] }}</span>
        <small v-if="!creating">{{ label('版本 |Version ') }}{{ pipeline.version }}</small>
        <div
          v-if="!compact"
          class="layouts"
          role="group"
          :aria-label="label('画布布局|Canvas layout')"
        >
          <button
            v-for="item in layouts"
            :key="item.id"
            type="button"
            :aria-label="label(item.name)"
            :title="label(item.name)"
            :aria-pressed="layout === item.id"
            @click="layout = item.id"
          >
            <component :is="item.icon" /><span>{{ label(item.name) }}</span>
          </button>
        </div>
        <div class="actions" v-if="!vertical && overflow">
          <button
            class="icon"
            :aria-label="label('向左滚动|Scroll left')"
            @click="scroll?.scrollBy({ left: -310, behavior: 'smooth' })"
          >
            <ChevronLeft />
          </button>
          <button
            class="icon"
            :aria-label="label('向右滚动|Scroll right')"
            @click="scroll?.scrollBy({ left: 310, behavior: 'smooth' })"
          >
            <ChevronRight />
          </button>
        </div>
      </div>
      <div class="hint">
        <span class="stats">
          <strong>{{ columns.length }}</strong>{{
            label(columns.length === 1 ? '阶段|Stage' : '阶段|Stages')
          }}
          <strong>{{ count }}/{{ maxTasks }}</strong
          >{{ label('任务|Tasks') }}
          <template v-if="parallelStages">
            <GitFork />{{ parallelStages }}
            {{
              label(
                parallelStages === 1 ? '个并行阶段|parallel stage' : '个并行阶段|parallel stages',
              )
            }}
          </template>
        </span>
        <span v-if="columns.length || !editing">{{
          label(
            editing && !compact
              ? '拖动调整顺序，拖入同一阶段并行执行，双击任务编辑。|Drag to reorder or group tasks in parallel. Double-click to edit.'
              : '阶段依次执行，同阶段的任务并行执行。|Stages run in sequence. Tasks in each stage run in parallel.',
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
        <div class="flow" :class="{ vertical }" @dragend="stop">
          <PipelineSources
            :project
            :pipeline="sourcePipeline"
            :vertical
            @aliases="aliases = $event"
          />
          <template v-for="i in columns.length + 1" :key="i">
            <div
              class="slot"
              :class="{ over: hovered === 'slot' + (i - 1), first: !columns.length && editing }"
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
                <Plus /><span v-if="!columns.length">{{ label('添加任务|Add task') }}</span>
              </button>
            </div>
            <div
              v-if="i <= columns.length"
              class="stage-column"
              :style="{ '--branches': columns[i - 1].tasks.length }"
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
                <span v-if="columns[i - 1].tasks.length > 1" class="parallel">
                  <GitFork />{{ label('并行|Parallel') }} ×{{ columns[i - 1].tasks.length }}
                </span>
                <Pencil v-else-if="editing" />
              </div>
              <div class="branching">
                <div
                  class="task"
                  :class="{ invalid: invalid.includes(key) }"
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
                  <span class="task-label" :title="taskName(key, options)">
                    <span>{{ taskName(key, options) }}</span>
                    <small v-if="atomicPaths[taskType(key)]" :title="taskSource(key)">{{
                      taskSource(key)
                    }}</small>
                    <small v-else
                      >{{ key
                      }}<template v-if="options[key]">
                        · {{ options[key].timeout_seconds }} s ·
                        {{ Object.keys(options[key].parameters || {}).length }}
                        {{ label('参数|params') }}</template
                      ></small
                    >
                  </span>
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
                    class="icon copy-task"
                    type="button"
                    :title="label('复制任务配置|Duplicate task with settings')"
                    :aria-label="label('复制 |Duplicate ') + taskName(key, options)"
                    :disabled="busy || count >= maxTasks"
                    @click.stop="copyTask(key, i - 1)"
                    @dblclick.stop
                  >
                    <Copy />
                  </button>
                  <button
                    v-if="editing"
                    class="icon remove"
                    :aria-label="label('移除 |Remove ') + taskName(key, options)"
                    :disabled="busy"
                    @click.stop="remove(key)"
                    @dblclick.stop
                  >
                    <Trash2 />
                  </button>
                </div>
              </div>
              <div v-if="editing" class="column-actions">
                <button
                  class="icon"
                  :aria-label="
                    label(vertical ? '上移 |Move up ' : '左移 |Move left ') +
                    stageTitle(i - 1, columns[i - 1].name)
                  "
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
                  :aria-label="
                    label(vertical ? '下移 |Move down ' : '右移 |Move right ') +
                    stageTitle(i - 1, columns[i - 1].name)
                  "
                  :disabled="busy || !moveColumn(kind, columns, i - 1, i)"
                  @click="update(moveColumn(kind, columns, i - 1, i))"
                >
                  <ArrowRight />
                </button>
              </div>
            </div>
          </template>
          <div class="fixed">
            <Package /><strong>{{ stageName('archive') }}</strong>
            <small>{{
              kind === 'archive' && !instances.includes('build') && !instances.includes('test')
                ? label('摘要报告|Summary report')
                : kind === 'archive'
                  ? 'artifact.bin'
                  : label('构建制品|Build artifacts')
            }}</small>
          </div>
        </div>
      </div>
      <div class="summary" v-if="missing.length || kind === 'site' || kind === 'archive'">
        <span v-if="kind === 'archive' && !count">{{
          label('自由编排，至少添加一个任务。|Add any task to get started.')
        }}</span>
        <span v-else-if="missing.length"
          >{{ label('必须添加 |Required tasks: ') }}{{ missing.map(stageName).join(' · ') }}</span
        >
        <span v-if="kind === 'archive'">{{ label(archiveNotice) }}</span>
        <span v-if="kind === 'site'">{{
          label('所有打包任务须早于浏览器测试。|All bundles must precede browser tests.')
        }}</span>
      </div>
    </div>
    <p v-if="invalid.length" class="error" role="alert">
      {{ label('请检查以下任务的仓库和路径|Check the repository and path for these tasks') }} ·
      {{ invalid.map((id) => taskName(id, options)).join(' · ') }}
    </p>
    <p v-if="feedback" class="error" role="alert">{{ label(feedback) }}</p>
    <p v-if="error" class="error" role="alert">{{ translateError(error) }}</p>
    <button v-if="conflict" @click="$emit('close')">{{ label('重新加载列表|Reload list') }}</button>
    <PipelineSteps v-if="instances.length" :kind :stages="instances" />
    <PipelineTaskEditor
      v-if="activeTask"
      :task="activeTask"
      :options="options[activeTask]"
      :aliases
      :adding="!!pending"
      :readonly="!editing"
      @remove="remove(activeTask)"
      @apply="applyTask"
      @close="closeTask"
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
      v-if="switching"
      :title="label('切换流水线模板？|Switch pipeline template?')"
      :busy="false"
      error=""
      @close="switching = undefined"
    >
      <p>
        {{
          label(
            '将保留通用任务和参数，并移除当前模板专属任务。|Shared tasks and their settings will be kept. Tasks specific to the current template will be removed.',
          )
        }}
      </p>
      <div class="actions">
        <button @click="switching = undefined">{{ label('取消|Cancel') }}</button>
        <button class="primary" @click="changeKind">{{ label('确认切换|Switch template') }}</button>
      </div>
    </Modal>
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
  display: grid;
  gap: 4px;
  font-weight: 550;
  font-size: 13px;
  min-width: 0;
}
.config label:has(input) {
  width: min(290px, 100%);
}
.config select {
  width: auto;
  min-height: 37px;
}
.hint,
.summary {
  font-size: 13px;
  justify-content: space-between;
  color: var(--muted);
  padding: 10px 18px;
}
.layouts,
.layouts button,
.stats,
.parallel {
  display: flex;
  align-items: center;
  gap: 6px;
}
.layouts {
  margin-left: auto;
  padding: 3px;
  gap: 2px;
  background: var(--subtle);
  border-radius: 8px;
}
.layouts button {
  font-size: 12px;
  padding: 5px 9px;
  border: 0;
  background: transparent;
  color: var(--muted);
  min-height: 30px;
  border-radius: 6px;
}
.layouts [aria-pressed='true'] {
  color: var(--link);
  background: var(--surface);
  box-shadow: 0 1px 4px #12457320;
}
.layouts button:hover {
  color: var(--link);
}
.layouts svg,
.stats svg,
.parallel svg {
  width: 14px;
  height: 14px;
}
.stats {
  flex-wrap: wrap;
  font-size: 12px;
}
.stats strong {
  color: var(--ink);
}
.stats strong ~ strong,
.stats svg {
  margin-left: 7px;
}
.parallel {
  color: var(--link);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  margin-inline-start: auto;
}
.parallel svg,
.stats svg {
  transform: rotate(90deg);
  color: var(--link);
}
.flow-scroll {
  container: flow / inline-size;
  overflow: auto;
  overscroll-behavior-x: contain;
  scrollbar-color: var(--line) transparent;
  background-color: var(--canvas);
  background-image: radial-gradient(var(--line) 0.9px, transparent 0.9px);
  background-size: 16px 16px;
  border-top: 1px solid var(--line);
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
  width: 264px;
  min-width: 0;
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
.stage-head strong {
  min-width: 0;
  font-size: 13px;
  overflow-wrap: anywhere;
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
  grid-template-columns: minmax(0, 1fr);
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
  min-width: 0;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 8px;
  min-height: 58px;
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
.task-label > span {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.task-label small {
  display: block;
  font-size: 11px;
  font-weight: 400;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.task.invalid {
  border-color: light-dark(#b62639, #ff8896);
}
.copy-task,
.remove,
.edit-task {
  color: var(--muted);
}
.copy-task:hover,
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
.slot::after {
  content: '';
  position: absolute;
  right: 1px;
  border-top: 4px solid transparent;
  border-bottom: 4px solid transparent;
  border-left: 5px solid var(--muted);
}
.slot.first {
  width: 180px;
}
.slot.first .add-stage {
  width: auto;
  min-height: 36px;
  padding: 6px 12px;
  border-radius: 8px;
}
.add-stage {
  position: relative;
  transition: transform 0.15s;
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
  border-top: 1px solid var(--line);
  font-size: 12px;
}
.error {
  margin-top: 12px;
}

.vertical {
  width: 100%;
  flex-direction: column;
  padding: 18px;
}
.vertical .fixed {
  width: 100%;
  display: flex;
  justify-content: flex-start;
  min-height: 48px;
  gap: 10px;
  padding: 10px 14px;
}
.vertical .fixed small {
  margin-left: auto;
}
.vertical .stage-column {
  width: 100%;
}
.vertical .stage-head {
  min-height: 38px;
  padding: 5px 10px;
}
.vertical .slot {
  height: 42px;
  width: 100%;
}
.vertical .slot.first {
  height: 58px;
}
.vertical .slot::before {
  height: 100%;
  width: 0;
  border-top: none;
  border-left: 2px solid var(--line);
}
.vertical .slot::after {
  bottom: 0;
  right: auto;
  transform: rotate(90deg);
}
.vertical .slot .add-stage:not(:hover) {
  background: var(--surface);
  color: var(--link);
  border: 1px solid var(--line);
  box-shadow: none;
}
.vertical .column-actions .icon svg {
  transform: rotate(90deg);
}
@container flow (min-width:800px) {
  .vertical .branching {
    grid-template-columns: repeat(var(--branches), minmax(0, 1fr));
    padding: 10px;
  }
  .vertical .task::before,
  .vertical .task::after,
  .vertical .branching::before {
    display: none;
  }
  .vertical .stage-column {
    display: grid;
    grid-template-columns: minmax(140px, 18%) minmax(0, 1fr) auto;
    align-items: stretch;
    overflow: hidden;
  }
  .vertical .stage-head {
    flex-wrap: wrap;
    align-content: center;
    padding: 8px;
    border-radius: 0;
    border-right: 1px solid var(--line);
    min-width: 0;
  }
  .vertical .parallel {
    flex-basis: 100%;
    padding-left: 20px;
  }
  .vertical .column-actions {
    padding: 6px;
    justify-content: center;
  }
  .vertical .column-actions .icon {
    padding: 4px;
  }
  .vertical .task {
    flex-wrap: wrap;
  }
  .vertical .task-label {
    flex-basis: calc(100% - 125px);
    min-width: min(98px, calc(100% - 26px));
  }
  .vertical .edit-task {
    margin-left: auto;
  }
}
@container flow (min-width: 610px) and (max-width:799px) {
  .vertical .stage-column {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .vertical .stage-head {
    grid-column: 1/-1;
  }
  .vertical .column-actions {
    padding: 6px;
  }
}
@media (max-width: 600px) {
  .config,
  .hint,
  .summary {
    padding: 10px;
  }
  .config label,
  .config label:has(input),
  .config select {
    width: 100%;
    min-width: 0;
  }
  .hint,
  .summary {
    font-size: 12px;
  }
  .flow {
    padding: 16px 10px;
  }
  .task button {
    min-width: 30px;
    min-height: 36px;
  }
  .bar .actions {
    margin-left: 0;
  }
}
</style>
