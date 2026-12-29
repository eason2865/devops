<script setup lang="ts">
import { ref, watch } from 'vue'
import { explain, page, type Principal } from './api'
const props = defineProps<{ path: string; label: string; exclude?: string }>()
const selected = defineModel<string>({ required: true })
const matches = ref<Principal[]>([])
const query = ref('')
const error = ref('')
const waiting = ref(true)
const cursor = ref('')
const next = ref('')
watch(query, () => {
  cursor.value = ''
})
watch(
  [query, cursor],
  ([text], _, cleanup) => {
    next.value = ''
    const controller = new AbortController()
    selected.value = ''
    error.value = ''
    waiting.value = true
    matches.value = []
    if (!text.trim()) {
      waiting.value = false
      return
    }
    const timer = setTimeout(async () => {
      try {
        const rows = await page<Principal>(
          props.path + '?q=' + encodeURIComponent(text.trim()),
          cursor.value,
          controller.signal,
        )
        if (!controller.signal.aborted) {
          matches.value = rows.items.filter((p) => p.id !== props.exclude)
          next.value = rows.next_cursor
        }
      } catch (err) {
        if (!controller.signal.aborted) error.value = explain(err)
      } finally {
        if (!controller.signal.aborted) waiting.value = false
      }
    }, 200)
    cleanup(() => {
      clearTimeout(timer)
      controller.abort()
    })
  },
  { immediate: true },
)
</script>
<template>
  <label>{{ label }}<input v-model="query" type="search" placeholder="搜索已有账号" /></label>
  <small v-if="!query.trim()">输入姓名以查找账号</small>
  <small v-else-if="waiting" role="status">查找中…</small>
  <p v-else-if="error" role="alert" class="error">{{ error }}</p>
  <small v-else-if="!matches.length" role="status">没有可选账号，请更换关键词。</small>
  <fieldset v-else class="choices" :aria-label="label">
    <label v-for="person in matches" :key="person.id">
      <input v-model="selected" required type="radio" name="account" :value="person.id" />{{
        person.display_name
      }}
    </label>
  </fieldset>
  <button v-if="next || cursor" type="button" :disabled="waiting" @click="cursor = next">
    {{ next ? '下一批账号' : '返回首批' }}
  </button>
</template>
