<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import {
  Logs,
  ChevronRight,
  CircleCheck,
  CircleX,
  Clock,
  Loader,
  Ban,
  Minus,
  GitFork,
  CircleHelp,
} from '@lucide/vue'
import type { Run } from './api'
import { label } from './navigation'
import { translateError } from './i18n'
import { taskName, stageTitle } from './stages'
import RunNode from './RunNode.vue'
import CellText from './CellText.vue'

const props = defineProps<{
  run: Run
  path?: string
  initialStage?: string
  pauseLogs?: boolean
  showLogs?: boolean
  compact?: boolean
}>()
defineEmits<{ logs: [stage: string] }>()
const states = {
  pending: { name: '等待|Waiting', icon: Clock },
  running: { name: '运行中|Running', icon: Loader },
  canceled: { name: '已取消|Canceled', icon: Ban },
  interrupted: { name: '中断|Interrupted', icon: Ban },
  skipped: { name: '未执行|Not run', icon: Minus },
  succeeded: { name: '成功|Succeeded', icon: CircleCheck },
  failed: { name: '失败|Failed', icon: CircleX },
  unknown: { name: '未上报|Not reported', icon: CircleHelp },
}
function status(stage: string) {
  const value = props.run.stage_status?.[stage]
  if (value === 'succeeded' || value === 'failed' || value === 'canceled') return value
  if (props.run.status === 'failed' || props.run.status === 'canceled')
    return value === 'running' ? 'interrupted' : 'skipped'
  if (props.run.status === 'succeeded') return 'unknown'
  return value === 'running' ? 'running' : 'pending'
}
function task(id: string) {
  const state = status(id)
  const option = props.run.task_options?.[id]
  const target = [option?.source_alias, option?.path].filter(Boolean).join(' / ')
  return {
    id,
    state,
    target,
    name: taskName(id, props.run.task_options),
    icon: states[state].icon,
    caption: label(states[state].name),
  }
}
const groups = computed(() => {
  const run = props.run
  const tasks = run.groups?.length ? run.groups : (run.stages || []).map((id) => [id])
  function group(title: string, paths: string[][]) {
    const branches = paths.map((ids, index) =>
      ids.map((id, seq) => ({
        ...task(id),
        index,
        seq,
        size: ids.length,
      })),
    )
    return { title, branches, tasks: branches.flat(), chained: branches.some((b) => b.length > 1) }
  }
  const rows = tasks.map((ids, i) =>
    group(
      stageTitle(i, run.group_names?.[i]),
      run.branches?.[i]?.length ? run.branches[i] : ids.map((id) => [id]),
    ),
  )
  // Older jobs may have neither boundary. Only show phases actually reported by the Worker.
  if (run.stage_status?.prepare) rows.unshift(group(label('开始|Start'), [['prepare']]))
  if (run.stage_status?.archive) rows.push(group(label('结束|Finish'), [['archive']]))
  return rows
})
const tasks = computed(() => groups.value.flatMap((group) => group.tasks))
const detailId = useId()
const timeline = ref<HTMLOListElement>()
const chosen = ref(props.initialStage ?? '')
const selected = computed<string>((previous) => {
  if (!props.path || !props.showLogs) return ''
  const list = tasks.value
  return (
    (
      list.find((t) => t.id === chosen.value) ??
      list.find((t) => t.state === 'failed') ??
      list.find((t) => t.state === 'running') ??
      list.find((t) => t.id === previous) ??
      list.find((t) => t.id !== 'prepare' && t.id !== 'archive') ??
      list[0]
    )?.id ?? ''
  )
})
async function selectNode(id: string, event: MouseEvent) {
  const button = event.currentTarget as HTMLElement
  chosen.value = id
  await nextTick()
  // On small screens the old detail panel may have been above the new selection.
  if (button.getBoundingClientRect().top < 0) button.scrollIntoView({ block: 'center' })
}
watch(
  [selected, timeline],
  ([id, list]) => {
    if (!id) {
      chosen.value = ''
      return
    }
    // Keep the active node visible inside a long timeline without scrolling the page.
    const item = list?.querySelector('[aria-pressed="true"]')
    if (!list || !item || !list.clientHeight) return
    const box = list.getBoundingClientRect()
    const row = item.getBoundingClientRect()
    if (row.top < box.top || row.bottom > box.bottom) list.scrollTop += row.top - box.top - 24
  },
  { flush: 'post' },
)
const passed = computed(() => tasks.value.filter((item) => item.state === 'succeeded').length)
const progress = computed(() => {
  const run = props.run
  if (run.status === 'pending') return label('等待执行器|Waiting for a runner')
  const blocked = tasks.value.filter((item) => item.state === 'failed' || item.state === 'running')
  if (blocked.length) return blocked.map((item) => item.name).join(' + ')
  if (run.status === 'failed')
    return translateError(run.reason || '') || label('未上报失败步骤|No failed step reported')
  if (run.status === 'canceled') return run.reason || label('运行已取消|Run canceled')
  if (run.status === 'running') return label('等待阶段上报|Awaiting stage update')
  if (!tasks.value.length || tasks.value.some((item) => item.state === 'unknown'))
    return label('阶段状态不完整|Incomplete stage data')
  const parallel = groups.value.filter((group) => group.branches.length > 1).length
  return parallel
    ? label('并行组|Parallel groups') + ' · ' + parallel
    : label('全部串行|Sequential')
})
</script>
<template>
  <span
    v-if="compact"
    class="compact"
    :class="{ dense: groups.length > 9 || groups.some((g) => g.chained) }"
  >
    <span v-if="tasks.length" class="flow">
      <span class="track" :style="{ '--groups': groups.length }">
        <span v-for="group in groups" :key="group.tasks[0].id" class="step">
          <span v-for="lane in group.branches" :key="lane[0].id" class="lane">
            <span
              v-for="item in lane"
              :key="item.id"
              :data-state="item.state"
              class="node"
              role="img"
              :title="group.title + ' · ' + item.name + ' · ' + item.caption"
              :aria-label="group.title + ' · ' + item.name + ' · ' + item.caption"
            >
              <component :is="item.icon" /> </span
          ></span>
        </span>
      </span>
      <span
        class="counter"
        :title="label('成功任务数 / 已知任务总数|Successful tasks / known tasks')"
        >{{ passed }}/{{ tasks.length }}</span
      >
    </span>
    <CellText
      class="run-progress"
      :class="{
        danger: run.status === 'failed',
        live: run.status === 'running',
      }"
      :text="progress"
    />
  </span>
  <section v-else class="stage-status">
    <div class="stage-heading">
      <strong>{{ label('执行阶段|Stages') }}</strong>
      <small v-if="run.pipeline_version"
        >{{ label('版本|Version') }} {{ run.pipeline_version }}</small
      >
    </div>
    <div class="stage-layout" :class="{ inspecting: selected }">
      <ol ref="timeline">
        <li v-for="group in groups" :key="group.tasks[0].id">
          <div class="stage-name">
            <strong>{{ group.title }}</strong>
            <small v-if="group.branches.length > 1"
              ><GitFork />{{ label('并行|Parallel') }} × {{ group.branches.length }}</small
            >
          </div>
          <div class="tasks">
            <div
              v-for="item in group.tasks"
              :key="item.id"
              :data-stage="item.id"
              :data-state="item.state"
            >
              <component
                :is="selected ? 'button' : 'div'"
                class="select-node"
                :type="selected ? 'button' : undefined"
                :aria-pressed="selected ? selected === item.id : undefined"
                :aria-controls="selected ? detailId : undefined"
                @click="selectNode(item.id, $event)"
              >
                <span class="task-name"
                  ><small v-if="group.chained"
                    >{{
                      group.branches.length > 1
                        ? label('分支|Branch') + ' ' + (item.index + 1) + ' · '
                        : ''
                    }}{{ item.seq + 1 }}/{{ item.size }}</small
                  >{{ item.name }}<small v-if="item.target">{{ item.target }}</small></span
                >
                <span :class="['badge', item.state]"
                  ><component :is="item.icon" />{{ item.caption }}</span
                >
                <ChevronRight v-if="selected" class="indicator" />
              </component>
              <button
                v-if="showLogs && item.state !== 'skipped'"
                type="button"
                class="text"
                :aria-label="label('查看日志|View logs') + ' · ' + item.name"
                :title="label('查看日志|View logs') + ' · ' + item.name"
                aria-haspopup="dialog"
                @click="$emit('logs', item.id)"
              >
                <Logs />
              </button>
            </div>
          </div>
        </li>
      </ol>
      <RunNode
        v-if="path && selected"
        :id="detailId"
        :run="run"
        :path="path"
        :stage="selected"
        :pause-logs="pauseLogs"
      />
    </div>
  </section>
</template>
<style scoped>
.compact {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.flow,
.stage-heading,
.stage-name small,
[data-stage] {
  display: flex;
  align-items: center;
  gap: 8px;
}
.flow {
  min-width: 0;
}
.track {
  min-width: 0;
  width: min(calc(var(--groups) * 32px - 16px), 100%);
  display: flex;
  align-items: center;
}
.step {
  flex: 1 1 0;
  min-width: 0;
  display: grid;
  align-content: center;
  gap: 2px;
  position: relative;
}
.step:last-child {
  flex: 0 1 16px;
}
.step:not(:last-child)::before {
  content: '';
  position: absolute;
  inset-inline: 0;
  height: 2px;
  top: calc(50% - 1px);
  background: var(--line);
}
.step:has(.lane:nth-child(2))::after {
  content: '';
  position: absolute;
  top: 8px;
  bottom: 8px;
  left: min(7px, 50%);
  width: 2px;
  background: var(--line);
}
.lane {
  display: flex;
  gap: 2px;
  min-width: 0;
}
.lane .node {
  min-width: 0;
}
.node {
  z-index: 1;
  display: grid;
  place-items: center;
  color: var(--muted);
  background: var(--surface);
  width: min(16px, 100%);
  aspect-ratio: 1;
  border-radius: 50%;
}
.node svg {
  height: 100%;
  width: 100%;
  stroke-width: 2.4;
}
.node[data-state='succeeded'] {
  color: light-dark(#3769c6, #92baff);
}
.node[data-state='running'] {
  color: var(--link);
  background: var(--active);
}
.node[data-state='failed'] {
  color: light-dark(#c02740, #ff96a7);
}
.node[data-state='pending'],
.node[data-state='skipped'] {
  color: light-dark(#8399a8, #7891a5);
}
.dense .track {
  gap: 2px;
  width: 100%;
}
.dense .step:last-child {
  flex: 1 1 0;
}
.dense .step::before,
.dense .step:has(.lane:nth-child(2))::after,
.dense .node svg {
  display: none;
}
.dense .node {
  width: 100%;
  height: 7px;
  border-radius: 2px;
  background: currentColor;
}
.counter {
  font-size: 12px;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.run-progress {
  font-size: 12px;
  color: var(--muted);
}
.run-progress.danger {
  color: light-dark(#b62639, #ff9aab);
}
.run-progress.live {
  color: var(--link);
}
@media (prefers-reduced-motion: no-preference) {
  .node[data-state='running'] svg {
    animation: spin 1.6s linear infinite;
  }
}
.stage-status {
  margin: 14px 16px;
  container: stage-list/inline-size;
}
.stage-heading {
  margin-bottom: 10px;
}
.stage-status small {
  color: var(--muted);
  font-size: 12px;
}
ol {
  padding: 0;
  margin: 0;
  list-style: none;
}
li {
  display: grid;
  grid-template-columns: minmax(105px, 17%) minmax(0, 1fr);
  gap: 14px;
  padding: 5px 0;
  position: relative;
}
li:not(:last-child)::before {
  content: '';
  position: absolute;
  left: 4px;
  top: 24px;
  bottom: -24px;
  border-left: 1px solid var(--line);
}
.stage-name {
  padding: 11px 0 0 20px;
  position: relative;
  font-size: 13px;
}
.stage-name::before {
  content: '';
  position: absolute;
  top: 16px;
  left: 0;
  height: 7px;
  width: 7px;
  border-radius: 50%;
  border: 1.5px solid var(--link);
  background: var(--surface);
}
.stage-name small {
  gap: 4px;
  color: var(--link);
  margin-top: 3px;
}
.stage-name svg {
  width: 13px;
  height: 13px;
}
.tasks {
  display: grid;
  gap: 6px;
}
[data-stage] {
  border: 1px solid var(--line);
  padding: 3px 6px;
  gap: 2px;
  min-height: 42px;
  border-radius: 7px;
  min-width: 0;
}
[data-stage][data-state='failed'] {
  border-color: light-dark(#efb1bb, #934858);
  background: light-dark(#fff8fa, #291d2b);
}
[data-stage][data-state='running'] {
  border-color: var(--accent);
  background: color-mix(in srgb, var(--active) 33%, transparent);
}
.task-name {
  margin-right: auto;
  min-width: 0;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.task-name small {
  display: block;
}
[data-stage] .badge {
  font-size: 12px;
  padding: 2px 7px;
  flex: none;
}
[data-stage] button.text {
  min-height: 30px;
  padding: 5px;
  position: static;
}
.select-node {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  flex: 1;
  font-weight: 500;
  padding: 4px;
  white-space: normal;
  text-align: left;
  background: transparent;
  border: 0;
  border-radius: 5px;
}
.select-node:hover,
.select-node[aria-pressed='true'] {
  color: var(--link);
}
[data-stage]:has([aria-pressed='true']) {
  border-color: var(--accent);
  background: var(--subtle);
}
.indicator {
  width: 14px;
  color: var(--muted);
}
[aria-pressed='true'] .indicator {
  color: var(--link);
}
.inspecting {
  display: grid;
  grid-template-columns: minmax(268px, 36%) minmax(0, 1fr);
  gap: 18px;
}
.inspecting ol {
  max-height: clamp(340px, 56dvh, 640px);
  overflow-y: auto;
  padding-right: 5px;
  min-width: 0;
}
.inspecting li {
  display: block;
  padding-left: 18px;
}
.inspecting .stage-name {
  padding: 0 0 5px;
  overflow-wrap: anywhere;
}
.inspecting .stage-name::before {
  left: -18px;
  top: 6px;
}
.inspecting li:not(:last-child)::before {
  top: 13px;
  bottom: -14px;
}
.inspecting .stage-name small {
  display: inline-flex;
  margin: 0 0 0 7px;
}
@container stage-list (max-width: 719px) {
  .inspecting {
    display: flex;
    flex-direction: column;
    gap: 0;
  }
  .inspecting ol {
    display: contents;
  }
  .inspecting li:has([aria-pressed='true']) ~ li {
    order: 1;
  }
  .inspecting .inspector {
    width: 100%;
    margin: 4px 0 12px;
  }
  .indicator {
    transform: rotate(90deg);
  }
}
@container stage-list (max-width: 380px) {
  .select-node {
    flex-wrap: wrap;
  }
  .task-name {
    flex: 1 1 80px;
  }
  .indicator {
    display: none;
  }
}
</style>
