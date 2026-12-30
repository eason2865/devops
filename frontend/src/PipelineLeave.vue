<script setup lang="ts">
import { inject, onBeforeUnmount, ref, watch } from 'vue'
import { routerKey } from 'vue-router'
import Modal from './Modal.vue'
import { label } from './navigation'
import { protectPipeline } from './pipelineDrafts'

const props = defineProps<{
  title?: string
  dirty: boolean
  busy: boolean
  configOpen: boolean
  canKeep: boolean
}>()
const emit = defineEmits<{ discard: []; keep: [] }>()
type Reason = 'close' | 'restart' | 'navigate' | 'logout'
const prompt = ref<Reason>()
let resolve: ((leave: boolean) => void) | undefined
let exiting = false

async function ask(reason: Reason) {
  if (exiting) return true
  if (resolve || props.busy) return false
  if (!props.dirty && !props.configOpen) return true
  prompt.value = reason
  return new Promise<boolean>((done) => {
    resolve = done
  })
}
function decide(choice: 'stay' | 'keep' | 'discard') {
  // A confirmed in-canvas exit also updates the URL. Don't prompt twice.
  exiting = choice !== 'stay' && (prompt.value === 'close' || prompt.value === 'restart')
  if (choice === 'keep') emit('keep')
  if (choice === 'discard') emit('discard')
  prompt.value = undefined
  resolve?.(choice !== 'stay')
  resolve = undefined
}
const stopLogout = protectPipeline(() => ask('logout'))
const router = inject(routerKey, null)
const stopNavigation = router?.beforeEach((to, from) => {
  if (
    to.path === from.path &&
    to.query.pipeline_id === from.query.pipeline_id &&
    (to.query.archived === 'true') === (from.query.archived === 'true')
  )
    return true
  return ask('navigate')
})
function warn(event: BeforeUnloadEvent) {
  event.preventDefault()
  event.returnValue = true
}
watch(
  () => props.busy || props.dirty || props.configOpen,
  (guard) => {
    if (guard) window.addEventListener('beforeunload', warn)
    else window.removeEventListener('beforeunload', warn)
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', warn)
  stopLogout()
  stopNavigation?.()
  resolve?.(false)
})
defineExpose({ ask })
</script>
<template>
  <Modal
    v-if="prompt"
    :title="title || label('编排尚未保存|Unsaved pipeline changes')"
    :busy="false"
    error=""
    @close="decide('stay')"
  >
    <p v-if="prompt === 'logout'">
      {{ label('退出登录将清除本标签页中的所有草稿。|Signing out clears all drafts in this tab.') }}
    </p>
    <p v-else-if="prompt === 'restart'">
      {{ label('重选模板将放弃当前编排。|Changing templates discards this pipeline draft.') }}
    </p>
    <p v-else-if="configOpen">
      {{
        label(
          '请先确认当前配置，否则离开后会丢失本次修改。|Apply the current settings before leaving or your changes will be lost.',
        )
      }}
    </p>
    <p v-else-if="canKeep">
      {{
        label(
          '保留草稿后，可在当前标签页继续编辑。刷新、关闭或退出登录会清除草稿。|Resume this draft in this tab. Refreshing, closing the tab or signing out clears it.',
        )
      }}
    </p>
    <div class="actions">
      <button @click="decide('stay')">{{ label('继续编辑|Keep editing') }}</button>
      <button class="destructive" @click="decide('discard')">
        {{ label('放弃修改|Discard') }}
      </button>
      <button
        v-if="canKeep && !configOpen && (prompt === 'close' || prompt === 'navigate')"
        class="primary keep-draft"
        @click="decide('keep')"
      >
        {{ label('保留草稿并离开|Keep draft and leave') }}
      </button>
    </div>
  </Modal>
</template>
<style scoped>
.actions {
  flex-wrap: wrap;
  margin-top: 16px;
}
</style>
