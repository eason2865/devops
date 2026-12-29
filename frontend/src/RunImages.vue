<script setup lang="ts">
import { ref, onBeforeUnmount } from 'vue'
import { Boxes } from '@lucide/vue'
import { explain, page } from './api'
import { label } from './navigation'
import { locale, translateError } from './i18n'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'
import Modal from './Modal.vue'

const props = defineProps<{ project: string; run: string }>()
type Receipt = { image: string; created_by: string; created_at: string }
const images = ref<Receipt[]>([])
const open = ref(false),
  loading = ref(false),
  error = ref('')
const { pageRows, pageNumber, pageCount } = useLocalPages(
  () => images.value,
  [open, () => props.run],
  10,
)
let controller: AbortController | undefined
function close() {
  controller?.abort()
  open.value = false
}
async function show() {
  controller?.abort()
  controller = new AbortController()
  const { signal } = controller
  error.value = ''
  open.value = loading.value = true
  try {
    const result = await page<Receipt>(
      '/projects/' + props.project + '/runs/' + props.run + '/images',
      '',
      signal,
    )
    if (!signal.aborted) images.value = result.items
  } catch (e) {
    if (!signal.aborted) error.value = explain(e)
  } finally {
    if (!signal.aborted) loading.value = false
  }
}
onBeforeUnmount(close)
</script>
<template>
  <button class="text images" @click="show" :aria-label="label('镜像|Images') + ' #' + run">
    <Boxes />{{ label('镜像|Images') }}
  </button>
  <Modal
    v-if="open"
    :busy="false"
    :error="''"
    :title="label('镜像版本|Image versions') + ' #' + run"
    @close="close"
  >
    <p v-if="error" role="alert" class="error">
      {{ translateError(error) }} <button @click="show">{{ label('重试|Retry') }}</button>
    </p>
    <p v-else-if="loading" role="status">{{ label('正在读取镜像…|Loading images…') }}</p>
    <ul v-else-if="images.length">
      <li v-for="entry in pageRows" :key="entry.image">
        <code>{{ entry.image }}</code>
        <small
          >{{ label('登记人|Registered by') }} #{{ entry.created_by }} ·
          {{ new Date(entry.created_at).toLocaleString(locale) }}</small
        >
      </li>
    </ul>
    <p v-else>
      {{
        label(
          '此构建尚未登记镜像。发布者可在制品复检通过后推送镜像。|No images registered. Publishers can push images after the artifact check passes.',
        )
      }}
    </p>
    <ListPager v-if="!loading && !error" v-model="pageNumber" :pages="pageCount" />
  </Modal>
</template>
<style scoped>
.images {
  font-size: 13px;
  padding: 2px 0;
  min-height: 30px;
}
ul {
  list-style: none;
  padding: 0;
  margin: 0;
}
li {
  padding: 10px 0;
  border-top: 1px solid var(--line);
}
code {
  user-select: all;
  overflow-wrap: anywhere;
  display: block;
}
</style>
