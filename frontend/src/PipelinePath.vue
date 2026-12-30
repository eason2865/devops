<script setup lang="ts">
import { computed } from 'vue'
import { ArrowRight, GitFork } from '@lucide/vue'
import CellText from './CellText.vue'
import { label } from './navigation'
import { branchesFor, stageTitle, taskName, type Pipeline } from './stages'

const props = defineProps<{ pipeline: Pipeline }>()
const groups = computed(() =>
  branchesFor(props.pipeline).map((stage, i) => {
    const names = stage.map((lane) =>
      lane.map((id) => taskName(id, props.pipeline.task_options)).join(' → '),
    )
    const title = props.pipeline.group_names?.[i]?.trim()
    return {
      name: title || names[0],
      size: stage.length,
      detail: stageTitle(i, title) + ' · ' + names.join(' ∥ '),
    }
  }),
)
const detail = computed(() => groups.value.map((group) => group.detail).join('\n'))
const preview = computed(() => {
  const all = groups.value
  if (all.length <= 4) return all
  return [
    all[0],
    all[1],
    { name: '+' + (all.length - 3), size: 0, detail: detail.value },
    all.at(-1)!,
  ]
})
</script>
<template>
  <div class="path">
    <div class="chain">
      <template v-for="(group, i) of preview" :key="i">
        <ArrowRight v-if="i" />
        <span class="stage" :class="{ parallel: group.size > 1, omitted: !group.size }">
          <CellText :text="group.name" :detail="group.detail" />
          <b v-if="group.size > 1"><GitFork />×{{ group.size }}</b>
        </span>
      </template>
    </div>
    <CellText
      :text="
        pipeline.groups.length +
        label(pipeline.groups.length === 1 ? ' 个阶段 · | stage · ' : ' 个阶段 · | stages · ') +
        pipeline.stages.length +
        label(pipeline.stages.length === 1 ? ' 个任务| task' : ' 个任务| tasks')
      "
      :detail="detail"
    />
  </div>
</template>
<style scoped>
.path {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 4px;
  color: var(--muted);
  font-size: 12px;
}
.chain,
.stage,
b {
  display: flex;
  align-items: center;
  gap: 4px;
}
.chain > svg {
  width: 13px;
  height: 13px;
}
.stage {
  min-width: 0;
  padding: 3px 7px;
  color: var(--ink);
  border-radius: 5px;
  background: var(--subtle);
}
.stage :deep(.cell-text) {
  text-decoration: none;
}
.parallel {
  color: var(--active-text);
  background: var(--active);
}
.omitted,
b {
  flex: none;
}
b svg {
  width: 12px;
  height: 12px;
  transform: rotate(90deg);
}
@container admin-list (max-width:810px) {
  .chain,
  .stage,
  b {
    gap: 2px;
  }
  .stage {
    padding: 3px 4px;
  }
}
</style>
