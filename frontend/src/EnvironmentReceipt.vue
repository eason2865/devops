<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { DeliverySnapshot } from './CDPipelines.vue'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { usePages } from './usePages'
import CellText from './CellText.vue'

interface Receipt extends DeliverySnapshot {
  id: string
  action: 'deploy' | 'rollback'
  status: 'succeeded' | 'failed'
  detail: string
  created_at: string
}
const props = defineProps<{
  projectId: string
  environments: { id: string; name: string; version: string }[]
}>()
const selected = ref('')
const environment = computed(
  () => props.environments.find((e) => e.id === selected.value) ?? props.environments[0],
)
const endpoint = computed(() => '/projects/' + props.projectId + '/deployments')
const { items, loading, error, load, reset } = usePages<Receipt>(
  () => endpoint.value + '?environment_id=' + environment.value.id,
  (row) => row.environment_id === environment.value.id,
)
const latest = computed(() => items.value[0])
watch(
  [endpoint, () => environment.value?.id],
  () => {
    reset()
    if (environment.value) {
      selected.value = environment.value.id
      void load()
    }
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>

<template>
  <div class="receipt" v-if="environment">
    <div class="heading">
      <strong>{{ label('最近部署回执|Latest deployment report') }}</strong>
      <select
        v-if="environments.length > 1"
        v-searchable
        v-model="selected"
        :aria-label="label('查看环境回执|View report for environment')"
      >
        <option v-for="e in environments" :key="e.id" :value="e.id">
          {{ e.name }} · v{{ e.version }}
        </option>
      </select>
      <span v-else>{{ environment.name }} · v{{ environment.version }}</span>
    </div>
    <div v-if="loading" role="status">{{ t('shell.loading') }}</div>
    <div v-else-if="error" role="alert" class="error">
      {{ translateError(error) }}
      <button type="button" class="text" @click="load()">{{ t('shell.retry') }}</button>
    </div>
    <div v-else-if="latest" class="result">
      <RouterLink :to="endpoint + '?q=%23' + latest.id"
        >{{ label(latest.action === 'deploy' ? '部署|Deploy' : '回退|Rollback') }} #{{
          latest.id
        }}</RouterLink
      >
      <span class="badge" :class="latest.status">{{
        latest.status === 'succeeded' ? t('runs.succeeded') : t('runs.failed')
      }}</span>
      <span v-if="latest.environment_version !== environment.version"
        >{{ label('历史环境版本|Past environment version') }} · v{{
          latest.environment_version
        }}</span
      >
      <time :datetime="latest.created_at">{{
        new Date(latest.created_at).toLocaleString(locale, { hour12: false })
      }}</time>
      <CellText :text="latest.detail" />
    </div>
    <span v-else>{{
      label('该环境暂无部署回执。|No deployments reported for this environment.')
    }}</span>
  </div>
</template>

<style scoped>
.receipt {
  grid-column: 1/-1;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--line);
}
.heading,
.result {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}
.heading > :last-child {
  max-width: min(100%, 280px);
}
.result > :last-child {
  flex: 1 1 180px;
  min-width: 0;
}
.result time {
  font-size: 12px;
}
</style>
