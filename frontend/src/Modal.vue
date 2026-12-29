<script setup lang="ts">
import { t, translateError } from './i18n'
import { ref, onMounted, onBeforeUnmount, useId, watch } from 'vue'
import { X } from '@lucide/vue'
const props = defineProps<{ title: string; busy: boolean; error: string }>()
defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const alert = ref<HTMLElement>()
watch(
  () => props.error,
  (message) => {
    if (message) alert.value?.focus()
  },
  { flush: 'post' },
)
onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>
<template>
  <dialog
    ref="dialog"
    :aria-labelledby="titleId"
    :aria-busy="busy"
    @cancel.prevent="!busy && $emit('close')"
  >
    <div class="bar">
      <h2 :id="titleId">{{ title }}</h2>
      <button
        class="icon"
        :aria-label="t('workspace.close')"
        :disabled="busy"
        @click="$emit('close')"
      >
        <X />
      </button>
    </div>
    <p v-if="error" ref="alert" tabindex="-1" role="alert" class="error">
      {{ translateError(error) }}
    </p>
    <slot />
  </dialog>
</template>
