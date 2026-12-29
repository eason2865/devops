<script setup lang="ts">
import { Languages } from '@lucide/vue'
import { locale, setLocale } from './i18n'
</script>
<template>
  <button
    data-testid="language"
    class="language"
    :title="locale === 'en' ? '切换到简体中文' : 'Switch to English'"
    @click="setLocale(locale === 'en' ? 'zh-CN' : 'en')"
  >
    <Languages />{{ locale === 'en' ? '中' : 'EN' }}
  </button>
</template>
