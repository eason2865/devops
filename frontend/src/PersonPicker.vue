<script setup lang="ts">
import ListPager from './ListPager.vue'
import { useCursorPages } from './useCursorPages'
import { t, displayName, translateError } from './i18n'
import { ref, watch } from 'vue'
import { explain, page, type Principal } from './api'
const props = defineProps<{ path: string; label: string; exclude?: string }>()
const selected = defineModel<string>({ required: true })
const matches = ref<Principal[]>([])
const query = ref('')
const error = ref('')
const waiting = ref(true)
const history = useCursorPages()
const { cursor, next, pageNumber, knownPages } = history
const retry = ref(0)
function accountLabel(person: Principal) {
  const name = displayName(person.display_name)
  const duplicate = matches.value.some(
    (p) => p.id !== person.id && displayName(p.display_name) === name,
  )
  return duplicate || cursor.value || next.value ? name + ' · #' + person.id : name
}
watch([query, () => props.path, () => props.exclude], () => {
  history.reset()
})
watch(
  [query, cursor, retry, () => props.path, () => props.exclude],
  ([text], _, cleanup) => {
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
          if (!history.accept(rows)) return
          matches.value = rows.items.filter((p) => p.id !== props.exclude)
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
  <label
    >{{ label
    }}<input
      v-model="query"
      type="search"
      maxlength="100"
      autocomplete="off"
      :placeholder="t('people.search')"
  /></label>
  <small v-if="!query.trim()">{{ t('people.hint') }}</small>
  <small v-else-if="waiting" role="status">{{ t('people.searching') }}</small>
  <p v-else-if="error" role="alert" class="error">
    {{ translateError(error) }}
    <button type="button" @click="retry++">{{ t('shell.retry') }}</button>
  </p>
  <small v-else-if="!matches.length" role="status">{{ t('people.empty') }}</small>
  <fieldset v-else class="choices" :aria-label="label">
    <label v-for="person in matches" :key="person.id">
      <input v-model="selected" required type="radio" name="account" :value="person.id" />{{
        accountLabel(person)
      }}
    </label>
  </fieldset>
  <ListPager
    cursor
    :model-value="pageNumber"
    :pages="knownPages"
    @update:model-value="history.jump"
    :disabled="waiting"
  />
</template>
