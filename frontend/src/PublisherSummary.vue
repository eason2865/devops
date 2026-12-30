<script setup lang="ts">
import { principalName } from './api'
import { label } from './navigation'
import type { PublisherPolicy } from './publishers'

defineProps<{ policy?: PublisherPolicy }>()
</script>
<template>
  <small v-if="policy?.publishers?.length" class="publisher-summary" tabindex="0">
    {{ label('指定发布人|Designated publishers') }} ·
    {{ policy.publishers.map(principalName).join(label('、|, ')) }}
  </small>
</template>

<style scoped>
.publisher-summary {
  display: block;
  overflow-wrap: anywhere;
  white-space: normal;
  max-height: 7em;
  overflow: auto;
}
</style>
