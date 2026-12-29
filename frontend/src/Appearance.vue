<script setup lang="ts">
import { Moon, Sun } from '@lucide/vue'
import { ref } from 'vue'
import { t } from './i18n'
import LanguagePicker from './LanguagePicker.vue'

const dark = ref(document.documentElement.dataset.theme === 'dark')
function toggle() {
  dark.value = !dark.value
  const theme = dark.value ? 'dark' : 'light'
  document.documentElement.dataset.theme = theme
  try {
    localStorage.setItem('devops.theme', theme)
  } catch {
    // Storage may be unavailable in private windows.
  }
}
</script>

<template>
  <div class="appearance">
    <button
      type="button"
      class="icon"
      :title="t(dark ? 'shell.light' : 'shell.dark')"
      @click="toggle"
    >
      <Sun v-if="dark" /><Moon v-else />
    </button>
    <LanguagePicker />
  </div>
</template>
