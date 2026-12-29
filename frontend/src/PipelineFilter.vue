<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from 'vue'
import { RefreshCw } from '@lucide/vue'
import { permits, type Project, type Run } from './api'
import { label } from './navigation'
import { t, translateError } from './i18n'
import { pipelineName, type Pipeline } from './stages'
import { usePages } from './usePages'

const props = defineProps<{
  project: Project
  snapshots?: Pick<Run, 'pipeline_id' | 'pipeline_name'>[]
  disabled?: boolean
}>()
const selected = defineModel<string>({ required: true })
const { items, loading, error, load, reset } = usePages<Pipeline>(
  () => '/projects/' + props.project.id + '/pipelines',
)
const choices = computed(() => {
  const names = new Map<string, string>()
  for (const p of items.value) if (p.kind !== 'unbound') names.set(p.id, pipelineName(p.id, p.name))
  for (const row of props.snapshots || []) {
    const id = row.pipeline_id || 'default'
    if (!names.has(id)) names.set(id, pipelineName(id, row.pipeline_name))
  }
  if (selected.value && !names.has(selected.value))
    names.set(selected.value, pipelineName(selected.value))
  return [...names]
})
watch(
  () => [props.project.id, permits(props.project, 'pipeline.view')],
  () => {
    reset()
    if (permits(props.project, 'pipeline.view')) void load()
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>
<template>
  <div class="pipeline-filter">
    <select v-searchable
      name="pipeline_filter"
      :aria-label="label('筛选 CI 流水线|Filter CI pipelines')"
      v-model="selected"
      :disabled="disabled || loading"
    >
      <option value="">{{ label('全部 CI 流水线|All CI pipelines') }}</option>
      <option v-for="[id, name] in choices" :key="id" :value="id">{{ name }}</option>
    </select>
    <template v-if="error"
      ><small class="error" role="alert">{{ translateError(error) }}</small>
      <button type="button" :aria-label="t('shell.retry')" :disabled="loading" @click="load()">
        <RefreshCw />
      </button>
    </template>
  </div>
</template>
<style scoped>
.pipeline-filter {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  max-width: 100%;
  flex-wrap: wrap;
  margin: 0 0 14px;
}
.pipeline-filter select {
  width: min(258px, 100%);
  max-width: 100%;
  min-width: 0;
  text-overflow: ellipsis;
}
</style>
