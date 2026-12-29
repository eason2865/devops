<script setup lang="ts">
import { ref, watch } from 'vue'
import { Upload } from '@lucide/vue'
import { label } from './navigation'

const address = defineModel<string>({ required: true })
const manual = ref(false)
const raw = ref('')
const picker = ref<HTMLInputElement>()
const choices = ref<string[]>([])
const issue = ref('')
const reading = ref(false)
const limit = 1024 * 1024
const tooBig = '配置不能超过 1 MiB|Configuration must be at most 1 MiB'
const invalid =
  '无法识别 Kubeconfig，请检查格式、上下文名称和集群引用。|Invalid kubeconfig. Check the format, context names and cluster references.'
let revision = 0
function clear() {
  revision++
  issue.value = raw.value = address.value = ''
  choices.value = []
  reading.value = false
}
function switchMode(value: boolean) {
  if (value === manual.value) return
  clear()
  manual.value = value
}
async function importFile(event: Event) {
  const control = event.target as HTMLInputElement
  const file = control.files?.[0]
  if (!file) return
  control.value = ''
  clear()
  const id = revision
  if (file.size > limit) {
    issue.value = tooBig
    return
  }
  reading.value = true
  try {
    const text = await file.text()
    if (id === revision) {
      if (!text.trim()) issue.value = invalid
      else raw.value = text
    }
  } catch {
    if (id === revision) issue.value = invalid
  } finally {
    if (id === revision) reading.value = false
  }
}

// Extract deployment context names locally. Never forward YAML or parser diagnostics.
watch(
  raw,
  (text, _, cleanup) => {
    const id = ++revision
    address.value = issue.value = ''
    choices.value = []
    reading.value = false
    if (!text.trim()) return
    if (new Blob([text]).size > limit) {
      issue.value = tooBig
      return
    }
    reading.value = true
    const timer = setTimeout(async () => {
      try {
        const { parseDocument } = await import('yaml')
        if (id !== revision) return
        const doc = parseDocument(text, { schema: 'core', logLevel: 'error' })
        if (doc.errors.length || doc.warnings.length) throw Error()
        const data = doc.toJS({ maxAliasCount: 0 })
        if (
          data?.kind !== 'Config' ||
          data.apiVersion !== 'v1' ||
          !Array.isArray(data.contexts) ||
          !Array.isArray(data.clusters)
        )
          throw Error()
        const clusters = new Set(data.clusters.map((item: { name: string }) => item.name))
        const names: string[] = []
        for (const item of data.contexts) {
          const name = item?.name
          if (
            typeof name !== 'string' ||
            !/^[a-zA-Z0-9][a-zA-Z0-9_.:@/\-]{0,252}$/.test(name) ||
            !item.context?.cluster ||
            !clusters.has(item.context.cluster) ||
            names.includes(name)
          )
            throw Error()
          names.push(name)
        }
        if (!names.length) throw Error()
        choices.value = names
        address.value = names.includes(data['current-context'])
          ? data['current-context']
          : names.length === 1
            ? names[0]
            : ''
      } catch {
        if (id === revision) issue.value = invalid
      } finally {
        if (id === revision) reading.value = false
      }
    }, 180)
    cleanup(() => clearTimeout(timer))
  },
  { flush: 'sync' },
)
</script>
<template>
  <div class="kube">
    <div class="modes">
      <button type="button" :aria-pressed="!manual" @click="switchMode(false)">
        {{ label('导入 Kubeconfig|Import kubeconfig') }}
      </button>
      <button type="button" :aria-pressed="manual" @click="switchMode(true)">
        {{ label('已有上下文|Existing context') }}
      </button>
    </div>
    <label v-if="manual"
      >{{ label('上下文名称|Context name')
      }}<input
        name="address"
        v-model.trim="address"
        required
        maxlength="253"
        placeholder="docker-desktop"
    /></label>
    <template v-else>
      <div class="bar">
        <strong>Kubeconfig</strong>
        <input type="file" ref="picker" hidden @change="importFile" />
        <button type="button" @click="picker?.click()">
          <Upload />{{ label('导入文件|Choose file') }}
        </button>
      </div>
      <textarea
        v-model="raw"
        aria-label="Kubeconfig"
        required
        autocomplete="off"
        autocapitalize="off"
        :spellcheck="false"
        rows="10"
        :placeholder="
          label(
            '粘贴 YAML 或 JSON，或选择本地配置文件（最大 1 MiB）|Paste YAML or JSON, or choose a local file (up to 1 MiB)',
          )
        "
      />
      <small>{{
        label(
          '仅在浏览器解析，保存所选上下文名称。部署端需配置同名上下文和凭据。|Parsed in your browser. Only the selected context name is saved. Configure matching credentials on the deployment host.',
        )
      }}</small>
      <p v-if="issue" role="alert" class="error">{{ label(issue) }}</p>
      <small v-else-if="reading" role="status">{{ label('正在解析…|Reading…') }}</small>
      <label v-else-if="choices.length"
        >{{ label('选择上下文|Select context') }}
        <select v-searchable v-model="address" name="address" required>
          <option disabled value="">{{ label('请选择|Select') }}</option>
          <option v-for="name in choices" :key="name" :value="name">{{ name }}</option>
        </select></label
      >
    </template>
  </div>
</template>
<style scoped>
.kube {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.modes {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.modes [aria-pressed='true'] {
  background: var(--active);
  color: var(--active-text);
  border-color: transparent;
}
.kube .bar {
  margin: 0;
}
.kube [hidden] {
  display: none;
}
textarea {
  font:
    13px/1.5 ui-monospace,
    monospace;
  min-height: 170px;
  max-height: 40vh;
  resize: vertical;
  white-space: pre;
  width: 100%;
  overflow: auto;
}
</style>
