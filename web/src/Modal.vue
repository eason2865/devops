<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { X } from '@lucide/vue'
defineProps<{ title: string; busy: boolean; error: string }>()
defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>
<template>
  <dialog ref="dialog" aria-labelledby="dialog-title" @cancel.prevent="!busy && $emit('close')">
    <div class="bar">
      <h2 id="dialog-title">{{ title }}</h2>
      <button class="icon" aria-label="关闭" :disabled="busy" @click="$emit('close')"><X /></button>
    </div>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <slot />
  </dialog>
</template>
