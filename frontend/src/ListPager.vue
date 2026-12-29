<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ArrowRight, ChevronLeft, ChevronRight } from '@lucide/vue'
import { t } from './i18n'
import { label } from './navigation'
const props = defineProps<{ pages: number; disabled?: boolean; cursor?: boolean }>()
const current = defineModel<number>({ required: true })
const target = ref('')
const numbers = computed(() => {
  const size = Math.min(5, props.pages)
  const first = Math.max(1, Math.min(current.value - 2, props.pages - size + 1))
  return Array.from({ length: size }, (_, i) => first + i)
})
watch([current, () => props.pages], () => {
  target.value = ''
})
const destination = computed(() => {
  if (!/^[1-9]\d*$/.test(target.value.trim())) return undefined
  const n = Number(target.value)
  return Number.isInteger(n) && n >= 1 && n <= props.pages ? n : undefined
})
function go(n?: number) {
  if (props.disabled || !n || n < 1 || n > props.pages || n === current.value) return
  current.value = n
}
</script>
<template>
  <nav v-if="pages > 1" class="list-pager" :aria-label="label('列表分页|List pagination')">
    <div class="page-controls">
      <button
        type="button"
        class="direction"
        :aria-label="t('workspace.previous')"
        :title="t('workspace.previous')"
        :disabled="disabled || current <= 1"
        @click="go(current - 1)"
      >
        <ChevronLeft /><span>{{ t('workspace.previous') }}</span>
      </button>
      <button
        v-for="n in numbers"
        :key="n"
        type="button"
        class="page-index"
        :aria-current="n === current ? 'page' : undefined"
        :aria-label="t('workspace.page', { n })"
        :disabled="disabled"
        @click="go(n)"
      >
        {{ n }}
      </button>
      <button
        type="button"
        class="direction"
        :aria-label="t('workspace.next')"
        :title="t('workspace.next')"
        :disabled="disabled || current >= pages"
        @click="go(current + 1)"
      >
        <span>{{ t('workspace.next') }}</span><ChevronRight />
      </button>
    </div>
    <div class="jump" v-if="pages > 5">
      <label>
        {{ cursor ? label('已知页|Known pages') : label('全部页|Pages') }} 1–{{ pages }}
        <input
          v-model="target"
          inputmode="numeric"
          type="text"
          autocomplete="off"
          :disabled="disabled"
          :aria-label="label('跳转页码|Page to go to')"
          :aria-invalid="!!target && !destination"
          :placeholder="String(current)"
          @keydown.enter.prevent.stop="go(destination)"
        />
      </label>
      <button
        type="button"
        :disabled="disabled || !destination || destination === current"
        :aria-label="label('跳转|Go to page')"
        :title="label('跳转|Go to page')"
        @click="go(destination)"
      >
        <ArrowRight />
      </button>
    </div>
  </nav>
</template>
<style scoped>
.list-pager {
  container: pages / inline-size;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px 16px;
  flex-wrap: wrap;
  margin-top: 14px;
  min-width: 0;
  font-size: 13px;
  line-height: 1.3;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}
.page-controls,
.jump,
.jump label {
  display: flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  flex-wrap: wrap;
}
.page-controls,
.jump {
  justify-content: center;
}
.list-pager button {
  flex: none;
  min-height: 34px;
  min-width: 34px;
  gap: 2px;
  padding: 5px 7px;
  font-size: 13px;
  font-weight: 550;
  line-height: 1.25;
  color: var(--ink);
}
.list-pager svg {
  width: 16px;
  height: 16px;
}
button[aria-current='page'] {
  background: var(--active);
  border-color: var(--accent);
  color: var(--active-text);
}
.jump label {
  gap: 8px;
}
.jump input {
  width: 58px;
  text-align: center;
  padding: 5px 4px;
  font-size: 13px;
  min-height: 34px;
}
.jump input[aria-invalid='true'] {
  border-color: #d34e65;
}
@container pages (max-width:430px) {
  .direction span {
    display: none;
  }
  .page-controls {
    gap: 3px;
  }
  .list-pager button {
    min-width: 32px;
    min-height: 36px;
    padding-inline: 4px;
  }
}
@container pages (max-width:260px) {
  .page-controls {
    gap: 2px;
  }
  .list-pager button {
    min-width: 28px;
    padding-inline: 2px;
  }
}
</style>
