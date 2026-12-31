<script setup lang="ts">
import { ref, watch } from 'vue'
import { Upload } from '@lucide/vue'
import { label } from './navigation'

const props = defineProps<{
  project: string
  original?: string
  server?: string
  ca?: string
}>()
const sealed = defineModel<string>('sealed', { required: true })
const ready = defineModel<boolean>('ready', { required: true })
const encrypt = ref(!!props.original)
const message = ref('')
const identity = ref('')
const address = defineModel<string>({ required: true })
const manual = ref(false)
const raw = ref('')
const picker = ref<HTMLInputElement>()
const choices = ref<string[]>([])
const issue = ref('')
const reading = ref(false)
const dragging = ref(false)
const limit = 1024 * 1024
const tooBig = '配置不能超过 1 MiB|Configuration must be at most 1 MiB'
const unavailable =
  '无法加载 Kubeconfig 工具。请刷新页面后重新导入。|Could not load the kubeconfig tools. Reload the page and import again.'
const invalid =
  '无法识别 Kubeconfig，请检查格式、上下文名称和集群引用。|Invalid kubeconfig. Check the format, context names and cluster references.'
let revision = 0
let source: Parameters<typeof import('./sealConfig').sealConfig>[0] | undefined
let attempt = 0
watch(
  [address, encrypt],
  async ([context, enabled]) => {
    const id = ++attempt
    sealed.value = message.value = identity.value = ''
    ready.value = !enabled
    if (!context || !enabled || !source) return
    if (props.original && props.original !== context) {
      message.value = '请选择原集群上下文|Choose the original context'
      return
    }
    try {
      const tools = await import('./sealConfig').catch(() => undefined)
      if (id !== attempt) return
      if (!tools) {
        message.value = unavailable
        return
      }
      const result = await tools.sealConfig(source, context, props.project)
      if (id !== attempt) return
      if (props.server && (result.server !== props.server || result.ca !== props.ca)) {
        message.value =
          '集群地址或 CA 已改变，请登记新集群|Server or CA changed. Register a new cluster.'
        return
      }
      identity.value = result.server + ' · CA SHA-256 ' + result.ca
      sealed.value = result.sealed
      ready.value = true
    } catch (error) {
      if (id !== attempt) return
      message.value =
        error instanceof RangeError
          ? '所选凭据过大|Selected credentials are too large'
          : '无法加密。请检查部署公钥和 HTTPS 地址，使用内嵌 CA 和令牌或客户端证书与私钥。|Cannot encrypt. Check the deployment key, HTTPS endpoint, embedded CA and token or client certificate and key.'
    }
  },
  { flush: 'sync' },
)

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
  encrypt.value = false
}
function importFile(event: Event) {
  const control = event.target as HTMLInputElement
  const file = control.files?.[0]
  if (!file) return
  control.value = ''
  void readFile(file)
}
function drop(event: DragEvent) {
  dragging.value = false
  const files = event.dataTransfer?.files
  if (!files?.length) return
  event.preventDefault()
  if (files.length !== 1) {
    clear()
    issue.value = '请一次导入一个文件|Import one file at a time'
    return
  }
  void readFile(files[0])
}
async function readFile(file: File) {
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

// Do not send YAML or parser diagnostics to the API.
watch(
  raw,
  (text, _, cleanup) => {
    source = undefined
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
        const yaml = await import('yaml').catch(() => undefined)
        if (id !== revision) return
        if (!yaml) {
          issue.value = unavailable
          return
        }
        const doc = yaml.parseDocument(text, { schema: 'core', logLevel: 'error' })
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
        source = data
        choices.value = names
        address.value =
          props.original && names.includes(props.original)
            ? props.original
            : names.includes(data['current-context'])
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
    <div v-if="!original" class="modes">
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
        <button v-if="raw || reading || issue" type="button" @click="clear">
          {{ label('清空|Clear') }}
        </button>
        <input type="file" ref="picker" hidden @change="importFile" />
        <button type="button" @click="picker?.click()">
          <Upload />{{ label('导入文件|Choose file') }}
        </button>
      </div>
      <textarea
        v-model="raw"
        aria-label="Kubeconfig"
        :class="{ dragging }"
        @dragover.prevent="dragging = !!$event.dataTransfer?.types.includes('Files')"
        @dragleave="dragging = false"
        @drop="drop"
        required
        autocomplete="off"
        autocapitalize="off"
        :spellcheck="false"
        rows="10"
        :placeholder="
          label(
            '粘贴 YAML 或 JSON，或拖放配置文件到这里（最大 1 MiB）|Paste YAML or JSON, or drop a config file here (up to 1 MiB)',
          )
        "
      />
      <label v-if="!original" class="opt"
        ><input type="checkbox" v-model="encrypt" name="encrypt" />{{
          label('加密保存生产部署凭据|Encrypt and save production credentials')
        }}</label
      >
      <small>{{
        label(
          encrypt
            ? '只加密所选上下文的内嵌凭据，解密私钥留在部署机。|Only embedded credentials for the selected context are encrypted. The private key stays on the deployment host.'
            : '仅保存上下文名称，部署端需配置同名上下文。|Save the context name only. Configure it on the deployment host.',
        )
      }}</small>
      <small v-if="identity" class="identity">{{ identity }}</small>
      <p v-if="message" role="alert" class="error">{{ label(message) }}</p>
      <p v-if="issue" role="alert" class="error">{{ label(issue) }}</p>
      <small v-else-if="reading" role="status">{{ label('正在解析…|Reading…') }}</small>
      <label v-else-if="choices.length"
        >{{ label('选择上下文|Select context') }}
        <select v-searchable v-model="address" name="address" required>
          <option disabled value="">{{ label('请选择|Select') }}</option>
          <option v-for="name in choices" :key="name" :value="name">
            {{ name }}
          </option>
        </select></label
      >
    </template>
  </div>
</template>
<style scoped>
.opt {
  display: flex;
  align-items: center;
  gap: 8px;
}
.opt input {
  width: 16px;
  height: 16px;
}
.identity {
  overflow-wrap: anywhere;
}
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
.kube .bar strong {
  margin-right: auto;
}
.kube [hidden] {
  display: none;
}
textarea {
  font:
    13px/1.5 ui-monospace,
    monospace;
  background: var(--canvas);
  border: 1px solid var(--line);
  color: var(--ink);
  padding: 12px 14px;
  border-radius: 8px;
  min-width: 0;
  min-height: 170px;
  max-height: 40vh;
  resize: vertical;
  white-space: pre;
  width: 100%;
  overflow: auto;
}
textarea::placeholder {
  color: var(--muted);
  white-space: normal;
}
textarea:focus,
textarea.dragging {
  outline: 2px solid var(--accent);
  outline-offset: 1px;
}
textarea.dragging {
  background: var(--active);
}
@media (max-width: 680px) {
  textarea {
    font-size: 16px;
  }
}
</style>
