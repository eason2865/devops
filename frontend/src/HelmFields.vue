<script setup lang="ts">
import { onBeforeUnmount, reactive, useId } from 'vue'
import { FileSearch } from '@lucide/vue'
import { label } from './navigation'
import { type HelmConfig, validHelmField } from './rollout'

const config = defineModel<HelmConfig>({ required: true })
const fields = [
  {
    key: 'release',
    name: 'Release 名称|Release name',
    example: 'orders-prod',
    hint: '小写 DNS 标签，最多 53 个字符。|Lowercase DNS label, up to 53 characters.',
  },
  {
    key: 'chart',
    name: 'Chart 名称|Chart name',
    example: 'orders',
    hint: '小写 DNS 标签，最多 63 个字符。|Lowercase DNS label, up to 63 characters.',
  },
  {
    key: 'version',
    name: 'Chart 版本|Chart version',
    example: '1.2.3',
    hint: '请填写不带 v 的语义化版本号。|Use a SemVer version without a leading v.',
  },
  {
    key: 'image_key',
    name: '完整镜像地址的键|Full image reference key',
    example: 'image.ref',
    hint: '键名用点分隔，以字母或下划线开头，最多 128 个字符。|Use dot-separated keys starting with a letter or underscore, up to 128 characters total.',
  },
] as const
const inputs = [
  { key: 'chart_digest', kind: 'chart', name: 'Chart', accept: '.tgz', limit: 16 },
  { key: 'values_digest', kind: 'values', name: 'Values', accept: '.yaml,.yml', limit: 1 },
] as const
type Source = (typeof inputs)[number]
const id = useId()
const canHash = window.isSecureContext && !!window.crypto?.subtle
function choose(source: Source) {
  document.getElementById(id + source.kind)?.click()
}
const status = reactive<Record<Source['key'], string>>({ chart_digest: '', values_digest: '' })
const revisions = { chart_digest: 0, values_digest: 0 }
function invalidate(key: Source['key']) {
  revisions[key]++
  status[key] = ''
}
onBeforeUnmount(() => inputs.forEach(({ key }) => invalidate(key)))

async function digest(source: Source, event: Event) {
  const picker = event.target as HTMLInputElement
  const file = picker.files?.[0]
  picker.value = ''
  if (!file) return
  const { key, limit } = source
  const current = ++revisions[key]
  // Clear the old digest before reading. A retry or manual paste always takes priority.
  config.value[key] = ''
  if (file.size > limit * 1024 * 1024) {
    status[key] = '文件超出大小限制，请重选文件。|File exceeds the size limit. Choose another file.'
    return
  }
  status[key] = '正在计算摘要…|Calculating digest…'
  try {
    const bytes = await file.arrayBuffer()
    if (current !== revisions[key]) return
    const result = await crypto.subtle.digest('SHA-256', bytes)
    if (current !== revisions[key]) return
    config.value[key] =
      'sha256:' +
      Array.from(new Uint8Array(result), (b) => b.toString(16).padStart(2, '0')).join('')
    status[key] = ''
  } catch {
    if (current === revisions[key])
      status[key] =
        '无法计算摘要，请重选文件或手动粘贴。|Cannot calculate the digest. Choose another file or paste it.'
  }
}
</script>
<template>
  <fieldset class="helm-fields">
    <legend>Helm</legend>
    <small>{{
      label(
        '升级已安装的 Release，仅支持一个单容器 Deployment 和一个 Service。操作机需备好与摘要一致的受信 Chart 包和 Values 文件。|Upgrade an installed release with one single-container Deployment and one Service. The operator needs trusted chart and values files matching these digests.',
      )
    }}</small>
    <label v-for="field in fields" :key="field.key">
      {{ label(field.name) }}
      <input
        v-model="config[field.key]"
        required
        :name="'helm_' + field.key"
        :placeholder="field.example"
        autocomplete="off"
        spellcheck="false"
        :aria-invalid="!!config[field.key] && !validHelmField(field.key, config[field.key])"
      />
      <small
        class="danger"
        v-if="config[field.key] && !validHelmField(field.key, config[field.key])"
        >{{ label(field.hint) }}</small
      >
    </label>
    <small>{{
      canHash
        ? label(
            '粘贴 SHA-256 摘要，或在浏览器本地计算。文件和文件名不会上传。|Paste SHA-256 digests or calculate them locally. Files and filenames stay in this browser.',
          )
        : label(
            '请粘贴 SHA-256 摘要。选取文件计算摘要需使用 HTTPS 或本机访问。|Paste SHA-256 digests. Local file hashing requires HTTPS or localhost.',
          )
    }}</small>
    <div v-for="source in inputs" :key="source.key" class="digest">
      <label :for="id + source.key">{{ source.name }} · SHA-256</label>
      <template v-if="canHash">
        <input
          type="file"
          hidden
          :id="id + source.kind"
          :name="'helm_' + source.kind + '_file'"
          :accept="source.accept"
          @change="digest(source, $event)"
        />
        <button
          type="button"
          class="text"
          :aria-label="label('选择文件|Choose file') + ' · ' + source.name"
          @click="choose(source)"
        >
          <FileSearch />{{ label('选择文件|Choose file') }} (≤ {{ source.limit }} MiB)
        </button>
      </template>
      <input
        :id="id + source.key"
        :name="'helm_' + source.key"
        v-model="config[source.key]"
        required
        placeholder="sha256:…"
        autocomplete="off"
        spellcheck="false"
        @input="invalidate(source.key)"
        :aria-invalid="!!config[source.key] && !validHelmField(source.key, config[source.key])"
      />
      <small v-if="status[source.key]" role="status">{{ label(status[source.key]) }}</small>
      <small
        v-else-if="config[source.key] && !validHelmField(source.key, config[source.key])"
        class="danger"
        >{{
          label(
            '请使用 sha256: 加 64 位小写十六进制字符。|Use sha256: followed by 64 lowercase hexadecimal digits.',
          )
        }}</small
      >
    </div>
  </fieldset>
</template>
<style scoped>
.helm-fields {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 16px;
  border-top: 1px solid var(--line);
  align-items: start;
}
.helm-fields > small,
.digest {
  grid-column: 1 / -1;
}
.digest {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px;
}
.digest button {
  padding: 0;
  min-height: 26px;
  font-size: 13px;
}
.digest input {
  font: 13px/1.5 monospace;
}
@media (max-width: 520px) {
  .helm-fields {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
