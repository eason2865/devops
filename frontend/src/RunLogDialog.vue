<script setup lang="ts">
import { ref } from 'vue'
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
const fullscreen = ref(false)
</script>

<template>
  <Modal
    class="run-log"
    :class="{ fullscreen }"
    :title="label('运行日志|Run logs') + ' #' + runId"
    :busy="false"
    error=""
    @close="$emit('close')"
  >
    <RunLog v-bind="props" v-model:fullscreen="fullscreen" />
  </Modal>
</template>

<style scoped>
.run-log {
  width: min(920px, 96vw);
  padding: clamp(14px, 3vw, 22px);
  max-height: 94dvh;
}
.run-log.fullscreen[open] {
  display: flex;
  flex-direction: column;
  width: 100vw;
  height: 100dvh;
  max-width: 100vw;
  max-height: 100dvh;
  border-radius: 0;
  margin: 0;
}
</style>
