<script setup lang="ts">
import { label } from './navigation'

defineProps<{ title: string; columns: string[] }>()
</script>

<template>
  <section class="card admin-list" role="table" :aria-label="label(title)">
    <div class="list-head" role="row">
      <span v-for="column in columns" :key="column" role="columnheader">{{ label(column) }}</span>
    </div>
    <slot />
  </section>
</template>

<style scoped>
.admin-list {
  container: admin-list / inline-size;
  font-size: 13px;
  font-variant-numeric: tabular-nums;
}
.list-head,
:slotted(article) {
  display: grid;
  grid-template-columns: var(--columns);
  gap: 0 16px;
  align-items: center;
  padding: 6px 18px;
}
.list-head {
  min-height: 38px;
  color: var(--muted);
  background: var(--subtle);
  font-weight: 500;
}
.list-head :last-child {
  text-align: var(--last-align, end);
}
:slotted(article) {
  min-height: 46px;
  border-top: 1px solid var(--line);
}
:slotted(article:hover),
:slotted(article:focus-within) {
  background: var(--canvas);
}
.admin-list :deep([role='cell']) {
  min-width: 0;
}
.admin-list :deep(code) {
  color: var(--muted);
  font-size: 12px;
}
.admin-list :deep(.badge) {
  padding: 2px 8px;
  font-size: 12px;
}
.admin-list :deep(button) {
  min-height: 32px;
  padding: 4px 6px;
  gap: 5px;
}
.admin-list :deep(button svg) {
  width: 15px;
  height: 15px;
}
@container admin-list (max-width: 660px) {
  .list-head {
    position: absolute;
    width: 1px;
    height: 1px;
    min-height: 0;
    overflow: hidden;
    padding: 0;
    clip-path: inset(50%);
  }
  :slotted(article) {
    padding: 8px 12px;
    gap: 2px 10px;
    grid-template-columns: var(--compact-columns);
    grid-template-areas: var(--compact-areas);
  }
  :slotted(article:first-of-type) {
    border-top: 0;
  }
  .admin-list :deep(button) {
    min-width: 38px;
    min-height: 38px;
  }
}
</style>
