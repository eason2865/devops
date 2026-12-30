<script setup lang="ts">
import { computed, ref } from 'vue'
import type { TaskOptions } from './api'
import { inputConflict } from './taskArtifacts'
import { label } from './navigation'
import Modal from './Modal.vue'
import { placeTask, type Column, type Position } from './pipelineTasks'
import { stageTitle, taskName, type Pipeline } from './stages'

const props = defineProps<{
  kind: Pipeline['kind']
  columns: Column[]
  task: string
  options: Record<string, TaskOptions>
}>()
const emit = defineEmits<{ close: []; move: [position: Position] }>()
const selection = ref('')
const choices = computed(() => {
  const seen = new Set<string>()
  const choices: { position: Position; title: string }[] = []
  function include(position: Position, title: string) {
    const next = placeTask(props.kind, props.columns, props.task, position)
    if (!next || inputConflict(next, props.options)) return
    const signature = JSON.stringify(next)
    if (seen.has(signature)) return
    seen.add(signature)
    choices.push({ position, title })
  }
  props.columns.forEach((column, index) => {
    const stage = stageTitle(index, column.name)
    include(
      { mode: 'stage', index },
      label('新阶段，位于以下阶段之前 · |New stage before · ') + stage,
    )
    include({ mode: 'parallel', index }, stage + label(' · 新并行分支| · New parallel branch'))
    column.branches.forEach((lane, branch) => {
      const prefix = stage + label(' · 分支 | · Branch ') + (branch + 1)
      lane.forEach((id, offset) => {
        include(
          { mode: 'serial', index, branch, offset },
          prefix + label(' · 放在此任务之前 · | · Before · ') + taskName(id, props.options),
        )
      })
      include(
        { mode: 'serial', index, branch, offset: lane.length },
        prefix +
          label(' · 接在此任务之后 · | · After · ') +
          taskName(lane[lane.length - 1], props.options),
      )
    })
  })
  include(
    { mode: 'stage', index: props.columns.length },
    label('新阶段，放在最后|New stage at the end'),
  )
  return choices
})
const target = computed(() =>
  selection.value === '' ? undefined : choices.value[Number(selection.value)],
)
</script>

<template>
  <Modal
    class="move-dialog"
    :title="label('移动任务|Move task')"
    :busy="false"
    error=""
    @close="emit('close')"
  >
    <p>{{ taskName(task, options) }}</p>
    <label v-if="choices.length">
      {{ label('目标位置|Destination') }}
      <select v-model="selection" v-searchable name="destination">
        <option disabled value="">{{ label('选择移动位置|Select a destination') }}</option>
        <option v-for="(choice, i) in choices" :key="i" :value="String(i)">
          {{ choice.title }}
        </option>
      </select>
    </label>
    <p v-else>
      {{
        label('当前没有符合依赖顺序的其他位置。|No other position satisfies the task dependencies.')
      }}
    </p>
    <p v-if="target">{{ target.title }}</p>
    <div class="actions">
      <button @click="emit('close')">{{ label('取消|Cancel') }}</button>
      <button class="primary" :disabled="!target" @click="target && emit('move', target.position)">
        {{ label('移动|Move') }}
      </button>
    </div>
  </Modal>
</template>
<style scoped>
.move-dialog {
  overflow-wrap: anywhere;
}
label {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 6px;
}
select {
  min-width: 0;
  width: 100%;
}
.actions {
  justify-content: flex-end;
  margin-top: 16px;
}
</style>
