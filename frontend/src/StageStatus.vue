<script setup lang="ts">
import { computed } from 'vue'
import { Logs, CircleCheck, CircleX, Clock, Loader, Ban, Minus } from '@lucide/vue'
import type { Run } from './api'
import { label } from './navigation'
import { taskName, stageTitle } from './stages'

const props = defineProps<{ run: Run; showLogs?: boolean }>()
defineEmits<{ logs: [stage: string] }>()
const groups = computed(() => {
  const run = props.run
  const tasks = run.groups?.length ? run.groups : (run.stages || []).map((task) => [task])
  const rows = tasks.map((keys, i) => ({ keys, title: stageTitle(i, run.group_names?.[i]) }))
  if (run.stage_status?.prepare) rows.unshift({ keys: ['prepare'], title: label('开始|Start') })
  if (run.stage_status?.archive) rows.push({ keys: ['archive'], title: label('结束|Finish') })
  return rows
})
const states = {
  pending: { name: '等待|Waiting', icon: Clock },
  running: { name: '运行中|Running', icon: Loader },
  canceled: { name: '已取消|Canceled', icon: Ban },
  interrupted: { name: '中断|Interrupted', icon: Ban },
  skipped: { name: '未执行|Not run', icon: Minus },
  succeeded: { name: '成功|Succeeded', icon: CircleCheck },
  failed: { name: '失败|Failed', icon: CircleX },
}
function status(stage: string) {
  const value = props.run.stage_status?.[stage]
  if (value === 'succeeded' || value === 'failed' || value === 'canceled') return value
  // A stopped runner cannot send another update for the stage it was executing.
  if (props.run.status === 'failed' || props.run.status === 'canceled')
    return value === 'running' ? 'interrupted' : 'skipped'
  return value === 'running' ? 'running' : 'pending'
}
</script>
<template>
  <section class="stage-status">
    <strong
      >{{ label('执行阶段|Stages') }}
      <small v-if="run.pipeline_version"
        >{{ label('版本|Version') }} {{ run.pipeline_version }}</small
      ></strong
    >
    <ol>
      <li v-for="group in groups" :key="group.keys[0]">
        <strong
          >{{ group.title }}
          <small v-if="group.keys.length > 1">{{ label('并行|Parallel') }}</small></strong
        >
        <div v-for="stage in group.keys" :key="stage" :data-stage="stage">
          <span>{{ taskName(stage, run.task_options) }}</span>
          <span :class="['badge', status(stage)]"
            ><component :is="states[status(stage)].icon" />{{
              label(states[status(stage)].name)
            }}</span
          >
          <button
            v-if="showLogs"
            class="text"
            :aria-label="label('查看日志|View logs') + ' · ' + taskName(stage, run.task_options)"
            :title="label('查看日志|View logs')"
            aria-haspopup="dialog"
            @click="$emit('logs', stage)"
          >
            <Logs />
          </button>
        </div>
      </li>
    </ol>
  </section>
</template>
<style scoped>
.stage-status {
  margin: 6px clamp(12px, 2vw, 24px) 14px;
}
small {
  margin-left: 6px;
  font-weight: 450;
}
ol {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(250px, 100%), 1fr));
  gap: 8px;
  padding: 0;
  list-style: none;
}
li {
  overflow-wrap: anywhere;
  min-width: 0;
  background: var(--subtle);
  padding: 10px 12px;
  border-radius: 9px;
  font-size: 14px;
}
li strong {
  font-size: 13px;
}
li strong small {
  color: var(--link);
}
[data-stage] {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 5px;
  min-height: 28px;
}
[data-stage] + [data-stage] {
  border-top: 1px solid var(--line);
  padding-top: 5px;
}
[data-stage] button {
  padding: 4px;
  min-height: 30px;
}
.badge {
  flex-shrink: 0;
  margin-left: auto;
}
</style>
