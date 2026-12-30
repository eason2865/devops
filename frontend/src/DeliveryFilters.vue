<script setup lang="ts">
import { computed } from 'vue'
import type { Project } from './api'
import type { CDPipeline, DeliverySnapshot } from './CDPipelines.vue'
import { label } from './navigation'
import PipelineFilter from './PipelineFilter.vue'

const props = defineProps<{
  project: Project
  lines: CDPipeline[]
  snapshots: DeliverySnapshot[]
  disabled?: boolean
  placeholder: string
}>()
const search = defineModel<string>('search', { required: true })
const pipeline = defineModel<string>('pipeline', { required: true })
const cd = defineModel<string>('cd', { required: true })
const choices = computed(() => {
  const names = new Map(props.lines.map((line) => [line.id, line.name]))
  // Approval-only users may have snapshots but no access to the CD directory.
  for (const row of props.snapshots)
    if (row.cd_id && row.cd_id !== 'default' && !names.has(row.cd_id))
      names.set(row.cd_id, row.cd_name)
  if (cd.value && cd.value !== 'default' && !names.has(cd.value))
    names.set(cd.value, 'CD #' + cd.value)
  return [...names]
})
</script>

<template>
  <div class="delivery-filters">
    <PipelineFilter
      :placeholder
      v-model:search="search"
      :project
      :snapshots="snapshots.filter((row) => row.source !== 'external')"
      :disabled
      v-model="pipeline"
      class="delivery-ci"
    />
    <select
      v-if="choices.length || cd"
      v-searchable
      class="cd-select"
      :aria-label="label('筛选 CD 流水线|Filter CD pipelines')"
      v-model="cd"
      :disabled
      name="cd_filter"
    >
      <option value="">{{ label('全部 CD 流水线|All CD pipelines') }}</option>
      <option value="default">{{ label('默认发布|Default release') }}</option>
      <option v-for="[id, name] in choices" :key="id" :value="id">{{ name }}</option>
    </select>
  </div>
</template>

<style scoped>
.delivery-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  min-width: 0;
  gap: 8px;
  margin-bottom: 14px;
}
.delivery-ci {
  margin: 0;
}
.cd-select {
  max-width: min(240px, 100%);
  width: auto;
}
</style>
