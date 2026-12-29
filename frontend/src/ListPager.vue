<script setup lang="ts">
import { t } from './i18n'
import { label } from './navigation'
defineProps<{ pages: number; disabled?: boolean }>()
const current = defineModel<number>({ required: true })
</script>
<template>
  <nav v-if="pages > 1" class="list-pager" :aria-label="label('列表分页|List pagination')">
    <button type="button" :disabled="disabled || current <= 1" @click="current--">
      {{ t('workspace.previous') }}
    </button>
    <span class="page-index" aria-current="page" aria-live="polite"
      >{{ t('workspace.page', { n: current }) }} / {{ pages }}</span
    >
    <button type="button" :disabled="disabled || current >= pages" @click="current++">
      {{ t('workspace.next') }}
    </button>
  </nav>
</template>
<style scoped>
.list-pager {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 14px;
}
.page-index {
  font-size: 13px;
  white-space: nowrap;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}
@media (max-width: 440px) {
  .list-pager {
    justify-content: center;
    gap: 6px;
  }
  .list-pager button {
    padding-inline: 8px;
    font-size: 13px;
  }
}
</style>
