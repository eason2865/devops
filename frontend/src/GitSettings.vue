<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { GitBranch, RefreshCw, Pencil } from '@lucide/vue'
import { permits, ApiError, explain, mutation, request, type Project } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import Modal from './Modal.vue'
import RemoteRepositories from './RemoteRepositories.vue'

interface GitConfig {
  repository: string
  branches: string[]
  tags: string[]
  enabled: boolean
  version: string
  last_ref: string
  last_run: string
}

const props = defineProps<{ project: Project; extraSources?: boolean }>()
const emit = defineEmits<{ synced: [] }>()
const showPush = computed(
  () =>
    permits(props.project, 'project.manage') ||
    (permits(props.project, 'pipeline.view') && permits(props.project, 'pipeline.run')),
)
const url = computed(() => '/projects/' + props.project.id + '/git')
const config = ref<GitConfig>()
const draft = ref<{ repository: string; branches: string; tags: string; enabled: boolean }>()
const busy = ref(false)
const error = ref('')
const saved = ref(false)
const submit = mutation()
let controller: AbortController | undefined
const split = (value: string) =>
  value
    .split(',')
    .map((v) => v.trim())
    .filter(Boolean)
const valid = computed(
  () =>
    draft.value &&
    /^[a-z0-9][a-z0-9-]{0,38}\/[a-z0-9_.-]{1,100}$/i.test(draft.value.repository.trim()) &&
    (!draft.value.enabled ||
      split(draft.value.branches).length + split(draft.value.tags).length > 0),
)
async function load() {
  controller?.abort()
  const active = new AbortController()
  controller = active
  saved.value = false
  busy.value = true
  error.value = ''
  draft.value = undefined
  config.value = undefined
  try {
    const data = await request<GitConfig>(url.value, { signal: active.signal })
    if (!active.signal.aborted) config.value = data
  } catch (e) {
    if (!active.signal.aborted) error.value = explain(e)
  } finally {
    if (!active.signal.aborted) busy.value = false
  }
}
function close() {
  draft.value = undefined
  error.value = ''
}
function edit() {
  const c = config.value!
  saved.value = false
  error.value = ''
  draft.value = {
    repository: c.repository,
    branches: c.version === '0' ? 'main' : c.branches.join(', '),
    tags: c.tags.join(', '),
    enabled: c.enabled,
  }
}
async function save() {
  const d = draft.value
  if (!d || !valid.value || !config.value || busy.value) return
  const active = controller
  busy.value = true
  error.value = ''
  try {
    const result = await submit<GitConfig>(
      url.value,
      {
        repository: d.repository.trim(),
        branches: split(d.branches),
        tags: split(d.tags),
        enabled: d.enabled,
        version: config.value.version,
      },
      'PATCH',
    )
    if (active?.signal.aborted) return
    config.value = result
    draft.value = undefined
    saved.value = true
  } catch (e) {
    if (active?.signal.aborted) return
    if (e instanceof ApiError && e.status === 409) {
      const activeUrl = url.value
      await load()
      if (url.value === activeUrl && !error.value) error.value = '数据已变化，请刷新后重新确认。'
    } else
      error.value =
        e instanceof ApiError && e.code === 'invalid_git'
          ? '请检查 GitHub 仓库、分支和标签规则'
          : explain(e)
  } finally {
    if (!active?.signal.aborted) busy.value = false
  }
}
watch(
  [url, showPush],
  () => {
    if (showPush.value) void load()
    else {
      controller?.abort()
      close()
      config.value = undefined
    }
  },
  { immediate: true },
)
onBeforeUnmount(() => controller?.abort())
</script>
<template>
  <RemoteRepositories :project :extra-sources @synced="emit('synced')" />
  <section v-if="showPush" class="card git">
    <div class="bar">
      <h3><GitBranch /> GitHub</h3>
      <div class="actions">
        <button
          type="button"
          :disabled="busy"
          @click="load"
          :aria-label="label('刷新 Git 设置|Refresh Git settings')"
        >
          <RefreshCw />
        </button>
        <button
          v-if="config && permits(project, 'project.manage')"
          type="button"
          :disabled="busy"
          @click="edit"
        >
          <Pencil />{{ label('配置推送触发|Configure pushes') }}
        </button>
      </div>
    </div>
    <p v-if="!draft && error" role="alert" class="error">{{ translateError(error) }}</p>
    <p v-if="saved" role="status" class="success">
      {{ label('Git 设置已保存|Git settings saved') }}
    </p>
    <template v-if="config">
      <dl>
        <dt>{{ label('可信仓库|Trusted repository') }}</dt>
        <dd>{{ config.repository || label('未配置|Not configured') }}</dd>
        <dt>{{ label('推送触发|Push trigger') }}</dt>
        <dd>{{ config.enabled ? label('已启用|Enabled') : label('未启用|Disabled') }}</dd>
        <dt>{{ label('分支|Branches') }}</dt>
        <dd>{{ config.branches.join(', ') || '—' }}</dd>
        <dt>{{ label('标签|Tags') }}</dt>
        <dd>{{ config.tags.join(', ') || '—' }}</dd>
        <dt>Webhook</dt>
        <dd>
          <code>/github/{{ project.id }}</code>
        </dd>
        <dt>{{ label('最近触发|Last triggered build') }}</dt>
        <dd>{{ config.last_run ? '#' + config.last_run + ' · ' + config.last_ref : '—' }}</dd>
      </dl>
      <p>
        {{
          label(
            '需要在受信任的操作机上启动 scripts/github.py。Webhook 密钥和 Git 凭据仅保存在操作机。|Run scripts/github.py on the trusted operator machine. Webhook secrets and Git credentials stay on that machine.',
          )
        }}
      </p>
    </template>
    <p v-else-if="busy" role="status">{{ t('shell.loading') }}</p>
  </section>
  <Modal
    v-if="draft"
    :busy
    :error="
      error === '请检查 GitHub 仓库、分支和标签规则'
        ? label(
            '请检查 GitHub 仓库、分支和标签规则|Check the GitHub repository, branch and tag filters.',
          )
        : error
    "
    :title="label('GitHub 推送触发|GitHub push trigger')"
    @close="close"
  >
    <form @submit.prevent="save">
      <fieldset :disabled="busy">
        <label
          >{{ label('仓库标识|Repository')
          }}<input
            name="repository"
            required
            maxlength="140"
            v-model="draft.repository"
            placeholder="owner/repository"
        /></label>
        <label
          >{{ label('分支规则|Branch filters')
          }}<input name="branches" v-model="draft.branches" placeholder="main, release/*"
        /></label>
        <label
          >{{ label('标签规则|Tag filters')
          }}<input name="tags" v-model="draft.tags" placeholder="v*"
        /></label>
        <small>{{
          label(
            '每类最多 16 项，以逗号分隔。支持精确匹配或末尾 *。留空表示忽略该类推送。|Up to 16 comma-separated names per type. Use exact names or a trailing *. Leave a field blank to skip that type.',
          )
        }}</small>
        <label class="enable"
          ><input type="checkbox" name="enabled" v-model="draft.enabled" />{{
            label('匹配推送时自动构建|Build matching pushes automatically')
          }}</label
        >
        <small v-if="project.builds_paused">{{
          label('当前项目已暂停新构建。|New builds are paused for this project.')
        }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="close">
          {{ t('workspace.cancel') }}
        </button>
        <button type="submit" class="primary" :disabled="busy || !valid">
          {{ t('workspace.save') }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.git {
  margin: 16px 0;
  overflow-wrap: anywhere;
}
.git .bar {
  padding: 16px 18px 0;
  margin: 0;
}
.git h3,
.enable {
  display: flex;
  align-items: center;
  gap: 8px;
}
.git p {
  margin: 0;
  padding: 14px 18px;
}
.git dl {
  grid-template-columns: minmax(90px, 150px) minmax(0, 1fr);
}
.enable input {
  width: auto;
}
</style>
