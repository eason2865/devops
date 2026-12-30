<script setup lang="ts">
import type { Run } from './api'
import { label } from './navigation'
import Modal from './Modal.vue'
import RunLog from './RunLog.vue'

const props = defineProps<{
  path: string
  runId: string
  initialStage?: string
  taskOptions?: Run['task_options']
}>()
defineEmits<{ close: [] }>()
</script>

<template>
  <Modal
    class="run-log"
    :title="label('运行日志|Run logs') + ' #' + runId"
    :busy="false"
    error=""
    @close="$emit('close')"
  >
    <RunLog v-bind="props" />
  </Modal>
</template>

<style scoped>
.run-log {
  width: min(920px, 96vw);
  padding: clamp(14px, 3vw, 22px);
  max-height: 94dvh;
}
</style>
