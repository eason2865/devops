<script setup lang="ts">
import { computed, nextTick, ref, onBeforeUnmount, onMounted, watch } from 'vue'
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
  Move,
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
  editAccessNote,
  mayEditPipeline,
  runAccessNote,
  branchesFor,
  validBranches,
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
import PipelineMove from './PipelineMove.vue'
import PipelineSources from './PipelineSources.vue'
import PipelineLeave from './PipelineLeave.vue'
import { failures, issue, type SourceSelection } from './repositorySources'
import { type PipelineDraft } from './pipelineDrafts'
import { archiveProducer, consumersOf, inputConflict, upstreamFiles } from './taskArtifacts'

const props = defineProps<{
  project: Project
  pipeline: Pipeline
  draft?: PipelineDraft
  stale?: boolean
  canKeep?: boolean
  requireSource?: boolean
  copyName?: string
}>()
const emit = defineEmits<{
  close: []
  restart: []
  saved: [requiresSource: boolean]
  keep: [draft: PipelineDraft]
  discard: []
}>()
const leave = ref<InstanceType<typeof PipelineLeave>>()
const source = ref<SourceSelection>()
const editingSource = ref(false)
const checkout = ref<'ready' | 'pending' | 'failed'>(
  props.pipeline.source_required ? 'pending' : 'ready',
)
const restored = ref(false)
const kind = props.pipeline.kind
const aliases = ref<string[]>([])
const original = branchesFor(props.pipeline)
const revoked = ref(false)
const canEdit = computed(() => !revoked.value && mayEditPipeline(props.pipeline, props.project))
const editNote = computed(() => editAccessNote(props.pipeline, props.project))
const editing = computed(() => canEdit.value && checkout.value !== 'pending')
const creating = !props.pipeline.id
const fixed = props.pipeline.id === 'default'
const name = ref('')
const columns = ref<Column[]>([])
const activeTask = ref('')
const pending = ref<Column[]>()
const moving = ref('')
const options = ref<Record<string, TaskOptions>>({})
const dirty = computed(
  () =>
    !!source.value ||
    JSON.stringify(options.value) !== JSON.stringify(props.pipeline.task_options || {}) ||
    name.value.trim() !== (props.pipeline.name || '') ||
    columns.value.length !== props.pipeline.groups.length ||
    columns.value.some(
      (c, i) =>
        c.name.trim() !== (props.pipeline.group_names?.[i] || '') ||
        JSON.stringify(c.branches) !== JSON.stringify(original[i]),
    ),
)
const branches = computed(() => columns.value.map((column) => column.branches))
const instances = computed(() => branches.value.flat(2))
const count = computed(() => instances.value.length)
const inputIssue = computed(() => inputConflict(columns.value, options.value))
const taskColumns = computed(() => pending.value ?? columns.value)
const archiveOutput = computed(() =>
  archiveProducer(
    activeTask.value,
    taskColumns.value.flatMap((column) => column.branches.flat()),
  ),
)
const missing = computed(() =>
  kind === 'unbound' || kind === 'archive'
    ? []
    : stageSets[kind].filter((key) => !instances.value.includes(key)),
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
    (!props.requireSource || !!source.value) &&
    !invalid.value.length &&
    !inputIssue.value &&
    validBranches(kind, branches.value) &&
    (fixed ||
      (name.value.trim() &&
        name.value.trim().toLowerCase() !== 'default' &&
        name.value.trim() !== '默认流水线' &&
        [...name.value.trim()].length <= 64)),
)
const busy = ref(false)
const conflict = ref(false)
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
function longest(column: Column) {
  return Math.max(...column.branches.map((lane) => lane.length))
}
const overflow = computed(() => {
  // Endpoints, padding and gaps are fixed. Only count real stages here.
  const required =
    184 + 110 + 36 + 46 + columns.value.reduce((sum, c) => sum + 32 + longest(c) * 254 + 46, 0)
  return width.value > 0 && required > width.value
})
const vertical = computed(
  () => compact.value || layout.value === 'vertical' || (layout.value === 'auto' && overflow.value),
)
const parallelStages = computed(
  () => columns.value.filter((column) => column.branches.length > 1).length,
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
let settled = false
function reset() {
  if (restored.value) emit('discard')
  restored.value = false
  source.value = undefined
  closeTask()
  options.value = { ...props.pipeline.task_options }
  name.value = props.pipeline.name
  columns.value = original.map((lanes, i) => ({
    branches: lanes.map((lane) => [...lane]),
    name: props.pipeline.group_names?.[i] || '',
  }))
  error.value = feedback.value = ''
  target.value = undefined
}
reset()
if (props.copyName) name.value = props.copyName
if (props.draft && canEdit.value) {
  const draft = structuredCloneDraft(props.draft)
  name.value = draft.name
  options.value = draft.options
  columns.value = draft.columns
  source.value = draft.source
  restored.value = true
}
watch(dirty, (modified) => {
  if (!modified && restored.value) {
    restored.value = false
    emit('discard')
  }
})
// A snapshot must not share mutable Vue proxies with the editor.
function structuredCloneDraft(draft: PipelineDraft): PipelineDraft {
  return JSON.parse(JSON.stringify(draft))
}
function discardDraft() {
  settled = true
  emit('discard')
}
function keepDraft() {
  settled = true
  emit(
    'keep',
    structuredCloneDraft({
      original: props.pipeline,
      name: name.value,
      columns: columns.value,
      options: options.value,
      source: source.value,
      copied: !!(props.copyName || props.draft?.copied),
    }),
  )
}
async function close(action: 'restart' | 'close' = 'close') {
  if (!(await leave.value?.ask(action))) return
  if (action === 'restart') emit('restart')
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
function copyTask(key: string, index: number, branch: number, offset: number) {
  if (!editing.value || busy.value || count.value >= maxTasks) return
  const id = nextTask(columns.value, taskType(key))
  // Prefer another lane for single tasks. A chain copy keeps the original prerequisites.
  const lanes = columns.value[index].branches
  const parallel = lanes.length < 3 && lanes[branch].length === 1
  const next = placeTask(
    kind,
    columns.value,
    id,
    parallel ? { index, mode: 'parallel' } : { index, mode: 'serial', branch, offset: offset + 1 },
  )
  update(next)
  if (!next) return
  const original = options.value[key]
  if (original)
    options.value[id] = {
      ...original,
      parameters: { ...original.parameters },
      ...(original.inputs ? { inputs: [...original.inputs] } : {}),
    }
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
const removalBlocks = computed(() =>
  Object.fromEntries(instances.value.map((task) => [task, removalBlock(task)])),
)
function removalBlock(task: string) {
  // An implicit promotion would also change the filename read by scripts.
  const { promoted } = removeTask(columns.value, task)
  for (const producer of [task, promoted]) {
    if (!producer) continue
    const usedBy = consumersOf(producer, options.value).filter((id) => id !== task)
    if (!usedBy.length) continue
    const links = producer + ' → ' + usedBy.join(', ')
    return producer === task
      ? '请先解除下游任务的产物引用 · ' +
          links +
          '|Remove downstream file references first · ' +
          links
      : '删除会改变下游读取的文件名，请先解除产物引用 · ' +
          links +
          '|Deletion changes the input filename. Remove the references first · ' +
          links
  }
  return ''
}
function remove(task: string) {
  if (!editing.value || busy.value) return
  const blocked = removalBlocks.value[task]
  if (blocked) {
    feedback.value = blocked
    return
  }
  const next = removeTask(columns.value, task)
  delete options.value[task]
  if (next.promoted && options.value[next.promoted]) {
    options.value[task] = options.value[next.promoted]
    delete options.value[next.promoted]
  }
  columns.value = next.columns
  feedback.value = activeTask.value = ''
}
function blockedMove(next: Column[]) {
  const issue = inputConflict(next, options.value)
  if (!issue) return ''
  const pair = issue.source + ' → ' + issue.consumer
  return (
    '产出任务必须在前序阶段或同分支上游 · ' +
    pair +
    '|Keep the producer in an earlier stage or earlier in this branch · ' +
    pair
  )
}
// The two arrows either side of a stage boundary make the same swap.
const stageMoves = computed(() =>
  columns.value.slice(1).map((_, i) => {
    const next = moveColumn(kind, columns.value, i, i + 1)
    const reason = next ? blockedMove(next) : ''
    return { next: reason ? undefined : next, reason: label(reason) }
  }),
)
function update(next?: Column[]) {
  if (!next) {
    feedback.value =
      kind === 'site'
        ? '站点打包必须在浏览器测试之前，且每个阶段最多 3 条并行分支。|Bundle before browser tests. A stage supports up to 3 parallel branches.'
        : '请移动到不同位置，每个阶段最多 3 条并行分支。|Choose another position. A stage supports up to 3 parallel branches.'
    return
  }
  feedback.value = blockedMove(next)
  if (feedback.value) return
  columns.value = next
  feedback.value = error.value = ''
}
function choose(key: string) {
  if (!target.value) return
  const next = placeTask(kind, columns.value, key, target.value)
  target.value = undefined
  if (next && Object.hasOwn(atomicPaths, taskType(key))) {
    pending.value = next
    configure(key)
  } else {
    update(next)
    if (next) reveal(key)
  }
}
function moveTask(position: Position) {
  if (!editing.value || busy.value || !moving.value) return
  const key = moving.value
  const next = placeTask(kind, columns.value, key, position)
  update(next)
  moving.value = ''
  if (next) reveal(key)
}
function candidate(position: Position) {
  const from = dragging.value
  if (!from || !editing.value || busy.value) return
  if (from.task) return placeTask(kind, columns.value, from.task, position)
  const { index, mode } = position
  return moveColumn(
    kind,
    columns.value,
    from.column,
    mode !== 'stage' || index <= from.column ? index : index - 1,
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
function hover(event: DragEvent, position: Position) {
  if (!dragging.value) return
  event.preventDefault()
  const next = candidate(position)
  feedback.value = next ? blockedMove(next) : ''
  const allowed = !!next && !feedback.value
  const { mode, index } = position
  hovered.value = !allowed
    ? ''
    : mode === 'serial' && dragging.value.task
      ? 'after-' + columns.value[index].branches[position.branch][position.offset - 1]
      : (mode === 'stage' ? 'slot' : 'group') + index
  if (event.dataTransfer) event.dataTransfer.dropEffect = allowed ? 'move' : 'none'
}
function stop() {
  dragging.value = undefined
  hovered.value = ''
}
function drop(position: Position) {
  if (dragging.value) update(candidate(position))
  stop()
}
async function save() {
  if (!editing.value || busy.value || conflict.value || !valid.value || !dirty.value) return
  const base = '/projects/' + props.project.id
  const path = fixed
    ? base + '/pipeline'
    : base + '/pipelines' + (creating ? '' : '/' + props.pipeline.id)
  const groups = branches.value.map((stage) => stage.flat())
  const body = {
    ...(creating ? { kind, ...(source.value ? { source: source.value } : {}) } : {}),
    ...(branches.value.some((stage) => stage.some((lane) => lane.length > 1))
      ? { branches: branches.value }
      : {}),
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
    if (!disposed) {
      settled = true
      emit('saved', !!source.value || checkout.value === 'failed')
    }
  } catch (e) {
    if (e instanceof ApiError && e.code === 'ci_edit_forbidden') {
      revoked.value = true
      error.value = explain(e)
      return
    }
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
    else if (e instanceof ApiError && e.code && Object.hasOwn(failures, e.code))
      error.value = issue(e.code)
    else error.value = explain(e)
  } finally {
    busy.value = false
  }
}
onBeforeUnmount(() => {
  // A permissions refresh can remount the page without a navigation guard.
  // Only preserve confirmed canvas changes in the current tab's session.
  if (props.canKeep && dirty.value && !settled) keepDraft()
  observer?.disconnect()
  disposed = true
})
</script>

<template>
  <section class="pipeline-editor" :aria-busy="busy">
    <div class="bar">
      <button class="text back" :disabled="busy" @click="close()">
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
    <PipelineLeave
      ref="leave"
      :dirty
      :busy
      :config-open="editingSource || (editing && !!activeTask)"
      :can-keep="!!canKeep"
      @keep="keepDraft"
      @discard="discardDraft"
    />
    <p v-if="revoked" class="error" role="alert">{{ translateError(error) }}</p>
    <p v-else-if="editNote" class="draft-status">{{ editNote }}</p>
    <p v-if="dirty && !canEdit && canKeep" class="draft-status" role="status">
      {{
        label(
          '编排尚未保存。返回列表时可保留草稿，恢复权限后重新打开。|Your changes are unsaved. Keep a draft when returning to the list and reopen it once access is restored.',
        )
      }}
    </p>
    <p v-else-if="restored" class="draft-status" role="status">
      {{
        label(
          '已恢复本标签页的草稿，保存编排后生效。|Draft restored in this tab. Save the pipeline to apply it.',
        )
      }}
    </p>
    <p v-else-if="stale" class="draft-status" role="status">
      {{
        label(
          '流水线版本已更新，未套用旧版草稿。保存新修改将替换旧草稿。|The pipeline changed. The older draft was not applied. Saving new edits replaces it.',
        )
      }}
    </p>
    <p
      v-if="pipeline.id && (pipeline.run_restricted || pipeline.can_run === false)"
      class="draft-status"
    >
      {{ runAccessNote(pipeline, permits(project, 'pipeline.run')) }}
    </p>
    <p v-if="copyName || draft?.copied" class="draft-status">
      {{
        label(
          '已复制阶段、任务和参数。请确认流水线名称和源码，原流水线的独立仓库绑定、编辑和运行名单不会复制。|Stages, tasks and parameters copied. Check the name and source. Independent source bindings, edit lists and run lists are not copied.',
        )
      }}
    </p>
    <p v-if="checkout === 'pending'" role="status" class="draft-status">
      {{
        label(
          '首次同步完成前无法编辑或运行。请打开源码查看进度。|Editing and running are paused during the first sync. Open Sources to check progress.',
        )
      }}
    </p>
    <p v-else-if="checkout === 'failed'" role="status" class="draft-status">
      {{
        label(
          editing
            ? '首次同步失败。移除附加仓库前，请先修改并保存引用它的任务。重新同步成功后才能运行。|Initial sync failed. Before removing a repository, update and save tasks that reference it. Retry sync before running.'
            : '首次同步失败，需重新同步成功后才能运行。|Initial sync failed. Sync must succeed before this pipeline can run.',
        )
      }}
    </p>
    <p v-else-if="requireSource && !source" role="status" class="draft-status">
      {{
        label(
          '请点击源码选择独立仓库，再保存流水线。|Choose an independent repository in Sources before saving.',
        )
      }}
    </p>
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
        <button
          v-if="creating && editing"
          class="text reselect"
          :disabled="busy"
          @click="close('restart')"
        >
          {{ label('重选模板|Change template') }}
        </button>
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
              ? '拖至任务卡并行，拖至卡片后的 + 串联，双击任务编辑。|Drop on a task to run in parallel or on its + to run next. Double-click to edit.'
              : '同阶段分支并行，分支内依次执行。|Branches run in parallel. Tasks in each branch run in sequence.',
          )
        }}</span>
      </div>
      <div
        class="flow-scroll"
        tabindex="0"
        ref="scroll"
        :aria-label="label('流水线画布|Pipeline canvas')"
      >
        <div class="flow" :class="{ vertical }" @dragend="stop">
          <PipelineSources
            v-model:source="source"
            :project
            :pipeline
            :vertical
            @aliases="aliases = $event"
            @editing="editingSource = $event"
            @checkout="checkout = $event"
            @synced="checkout = 'ready'"
          />
          <template v-for="i in columns.length + 1" :key="i">
            <div
              class="slot"
              :class="{ over: hovered === 'slot' + (i - 1), first: !columns.length && editing }"
              @dragover="hover($event, { index: i - 1, mode: 'stage' })"
              @drop.prevent="drop({ index: i - 1, mode: 'stage' })"
            >
              <button
                v-if="editing"
                :disabled="busy || count >= maxTasks"
                class="add-stage"
                :title="label('插入阶段|Insert stage')"
                :aria-label="label('插入阶段 |Insert stage ') + i"
                @click="target = { index: i - 1, mode: 'stage' }"
              >
                <Plus /><span v-if="!columns.length">{{ label('添加任务|Add task') }}</span>
              </button>
            </div>
            <div
              v-if="i <= columns.length"
              class="stage-column"
              :style="{ '--longest': longest(columns[i - 1]) }"
              :class="{ over: hovered === 'group' + (i - 1) }"
              @dragover="hover($event, { index: i - 1, mode: 'parallel' })"
              @drop.prevent="drop({ index: i - 1, mode: 'parallel' })"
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
                <span v-if="columns[i - 1].branches.length > 1" class="parallel">
                  <GitFork />{{ label('并行|Parallel') }} ×{{ columns[i - 1].branches.length }}
                </span>
                <Pencil v-else-if="editing" />
              </div>
              <div class="branching">
                <div
                  v-for="(lane, branch) in columns[i - 1].branches"
                  :key="branch"
                  class="pipeline-branch"
                  :data-branch="branch"
                  role="group"
                  :aria-label="label('分支 |Branch ') + (branch + 1)"
                >
                  <span v-if="columns[i - 1].branches.length > 1" class="branch-name">
                    {{ label('分支 |Branch ') }}{{ branch + 1 }}
                  </span>
                  <div class="chain">
                    <div class="branch-step" v-for="(key, offset) in lane" :key="key">
                      <div
                        class="task"
                        :class="{ invalid: invalid.includes(key) }"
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
                          <small v-if="options[key]?.min_coverage !== undefined">
                            {{ label('覆盖率|Coverage') }} ≥ {{ options[key].min_coverage }}%
                          </small>
                          <small
                            v-if="options[key]?.inputs?.length"
                            class="file-inputs"
                            :title="options[key].inputs?.join(', ')"
                            >{{ label('输入|Inputs') }} ·
                            {{ options[key].inputs?.join(', ') }}</small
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
                          @click.stop="copyTask(key, i - 1, branch, offset)"
                          @dblclick.stop
                        >
                          <Copy />
                        </button>
                        <button
                          v-if="editing && count > 1"
                          type="button"
                          class="icon move-task"
                          :title="label('移动任务|Move task')"
                          :aria-label="label('移动任务 |Move task ') + taskName(key, options)"
                          :disabled="busy"
                          aria-haspopup="dialog"
                          @click.stop="moving = key"
                          @dblclick.stop
                        >
                          <Move />
                        </button>
                        <button
                          v-if="editing"
                          class="icon remove"
                          :title="label(removalBlocks[key])"
                          :aria-label="label('移除 |Remove ') + taskName(key, options)"
                          :disabled="busy"
                          @click.stop="remove(key)"
                          @dblclick.stop
                        >
                          <Trash2 />
                        </button>
                      </div>
                      <button
                        v-if="editing"
                        class="add-serial"
                        :class="{ over: hovered === 'after-' + key }"
                        type="button"
                        :aria-label="
                          label('添加串行任务，接在 |Add task after ') + taskName(key, options)
                        "
                        :title="label('添加串行任务|Add sequential task')"
                        aria-haspopup="dialog"
                        :disabled="busy || (count >= maxTasks && !dragging?.task)"
                        @dragover.stop="
                          hover($event, {
                            index: i - 1,
                            mode: 'serial',
                            branch,
                            offset: offset + 1,
                          })
                        "
                        @drop.prevent.stop="
                          drop({ index: i - 1, mode: 'serial', branch, offset: offset + 1 })
                        "
                        @click="
                          target = { index: i - 1, mode: 'serial', branch, offset: offset + 1 }
                        "
                      >
                        <Plus />
                      </button>
                      <ArrowRight v-if="offset < lane.length - 1" class="next-task" />
                    </div>
                  </div>
                </div>
              </div>
              <div v-if="editing" class="column-actions">
                <button
                  class="icon"
                  :aria-label="
                    label(vertical ? '上移 |Move up ' : '左移 |Move left ') +
                    stageTitle(i - 1, columns[i - 1].name)
                  "
                  :disabled="busy || !stageMoves[i - 2]?.next"
                  :title="stageMoves[i - 2]?.reason"
                  @click="update(stageMoves[i - 2]?.next)"
                >
                  <ArrowLeft />
                </button>
                <button
                  class="text add-parallel"
                  :disabled="busy || count >= maxTasks || columns[i - 1].branches.length >= 3"
                  @click="target = { index: i - 1, mode: 'parallel' }"
                >
                  <Plus />{{ label('并行分支|Parallel branch') }}
                </button>
                <button
                  class="icon"
                  :aria-label="
                    label(vertical ? '下移 |Move down ' : '右移 |Move right ') +
                    stageTitle(i - 1, columns[i - 1].name)
                  "
                  :disabled="busy || !stageMoves[i - 1]?.next"
                  :title="stageMoves[i - 1]?.reason"
                  @click="update(stageMoves[i - 1]?.next)"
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
    <p v-if="inputIssue" class="error" role="alert">
      {{ label('请修正任务的产物引用|Check the file reference') }} · {{ inputIssue.source }} →
      {{ inputIssue.consumer }}
    </p>
    <p v-if="feedback" class="error canvas-feedback" role="alert">{{ label(feedback) }}</p>
    <p v-if="error && !revoked" class="error" role="alert">{{ translateError(error) }}</p>
    <button v-if="conflict" @click="close()">{{ label('重新加载列表|Reload list') }}</button>
    <PipelineMove
      v-if="moving && editing"
      :task="moving"
      :columns
      :kind
      :options
      @move="moveTask"
      @close="moving = ''"
    />
    <PipelineTaskEditor
      v-if="activeTask"
      :task="activeTask"
      :options="options[activeTask]"
      :all-options="options"
      :upstream="upstreamFiles(taskColumns, activeTask)"
      :archive-output="archiveOutput"
      :removal-block="pending ? '' : label(removalBlocks[activeTask] || '')"
      :aliases
      :adding="!!pending"
      :readonly="!editing"
      @remove="remove(activeTask)"
      @apply="applyTask"
      @close="closeTask"
    />
    <PipelineTasks
      v-if="target && editing && kind !== 'unbound'"
      :kind
      :target
      :columns
      @close="target = undefined"
      @choose="choose"
    />
  </section>
</template>
<style scoped>
.draft-status {
  color: var(--muted);
  font-size: 13px;
  margin: 0 0 12px;
}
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
  width: calc(32px + var(--longest) * 254px);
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
  padding: 0 12px;
}
.pipeline-branch {
  min-width: 0;
  padding: 10px 0;
}
.pipeline-branch + .pipeline-branch {
  border-top: 1px dashed var(--line);
}
.branch-name {
  display: block;
  color: var(--muted);
  font-size: 11px;
  margin-bottom: 5px;
}
.chain {
  display: grid;
  min-width: 0;
  grid-template-columns: repeat(var(--longest), minmax(0, 1fr));
  align-items: stretch;
  row-gap: 6px;
}
.branch-step {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 3px;
}
.next-task {
  color: var(--muted);
  width: 14px;
  margin-right: 3px;
}
.add-serial {
  flex: none;
  padding: 0;
  width: 24px;
  min-height: 24px;
  border-radius: 50%;
  color: var(--link);
  background: var(--surface);
  border: 1px solid var(--line);
}
.add-serial svg {
  width: 15px;
  height: 15px;
}
.add-serial.over,
.add-serial:hover:enabled {
  border-color: var(--accent);
  background: var(--active);
}
.task {
  flex: 1;
  align-self: stretch;
  min-width: 0;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 8px;
  min-height: 58px;
  padding: 6px 4px 6px 10px;
  font-size: 13px;
  font-weight: 550;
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
.task-label .file-inputs {
  color: var(--link);
}
.move-task,
.copy-task,
.remove,
.edit-task {
  color: var(--muted);
}
.move-task:hover,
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
.canvas-feedback {
  position: sticky;
  bottom: 8px;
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
.vertical .chain {
  grid-template-columns: repeat(
    auto-fill,
    minmax(min(100%, max(244px, calc(100% / var(--longest)))), 1fr)
  );
}
@container flow (min-width:610px) {
  .vertical .stage-column {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .vertical .stage-head {
    border-top-right-radius: 0;
    min-width: 0;
  }
  .vertical .column-actions {
    grid-area: 1 / 2;
    padding: 4px 6px;
    border-top-right-radius: 11px;
    background: var(--subtle);
  }
  .vertical .branching {
    grid-column: 1 / -1;
    min-width: 0;
  }
  .vertical .pipeline-branch:has(.branch-name) {
    display: grid;
    align-items: center;
    grid-template-columns: 62px minmax(0, 1fr);
  }
  .vertical .branch-name {
    margin: 0;
  }
}
@container flow (max-width:609px) {
  .vertical .chain {
    grid-template-columns: minmax(0, 1fr);
  }
  .next-task {
    transform: rotate(90deg);
    position: absolute;
    bottom: -11px;
    left: 50%;
  }
  .branch-step {
    position: relative;
  }
  .branch-step + .branch-step {
    margin-top: 9px;
  }
}
@container flow (max-width:375px) {
  .branching {
    padding-inline: 7px;
  }
  .stage-head {
    flex-wrap: wrap;
  }
  .task {
    flex-wrap: wrap;
  }
  .task-label {
    min-width: calc(100% - 26px);
  }
  .edit-task {
    margin-left: auto;
  }
  .add-parallel {
    white-space: normal;
  }
}
@media (max-width: 600px) {
  .config,
  .hint,
  .summary {
    padding: 10px;
  }
  .config label,
  .config label:has(input) {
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
