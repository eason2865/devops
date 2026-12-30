<script lang="ts">
export interface CDPipeline {
  id: string
  name: string
  version: string
  enabled: boolean
  environment_id: string
  environment_name: string
  environment_version: string
  target: 'staging' | 'production'
  ready: boolean
}
export interface DeliverySnapshot {
  source?: 'build' | 'external'
  permit_id?: string
  permit_evidence?: string
  permit_expires_at?: string
  pipeline_id?: string
  pipeline_name?: string
  pipeline_version?: string
  cd_id: string
  cd_name: string
  cd_version: string
  environment_id: string
  environment_name: string
  environment_version: string
}
</script>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { CirclePower, ClipboardList, Pencil, Plus, RefreshCw, Rocket } from '@lucide/vue'
import { ApiError, explain, mutation, permits, type Project } from './api'
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'
import { usePages } from './usePages'
import { t, translateError } from './i18n'
import { label } from './navigation'
import Modal from './Modal.vue'
import AdminList from './AdminList.vue'
import CellText from './CellText.vue'

interface Environment {
  id: string
  name: string
  enabled: boolean
  target: 'staging' | 'production'
}
defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project }>()
const path = computed(() => '/projects/' + props.project.id)
const canEdit = computed(
  () => permits(props.project, 'pipeline.edit') && permits(props.project, 'release.view'),
)
const lines = usePages<CDPipeline>(() => path.value + '/cd_pipelines')
const targets = usePages<Environment>(() => path.value + '/environments')
const { items, loading, error } = lines
const { pageRows, pageNumber, pageCount } = useLocalPages(() => items.value, [path])
const draft = ref<{ name: string; environment_id: string; enabled: boolean }>()
const original = ref<CDPipeline>()
const busy = ref(false)
const formError = ref('')
const saved = ref(false)
let generation = 0
let submit = mutation()
const enabledTargets = computed(() => targets.items.value.filter((x) => x.enabled))
const { error: choicesError, loading: waiting } = targets
const valid = computed(() => {
  const d = draft.value
  return (
    !!d &&
    !!d.name.trim() &&
    !!d.environment_id &&
    (!d.enabled || enabledTargets.value.some((x) => x.id === d.environment_id))
  )
})
function environment(kind: string) {
  return kind === 'production' ? label('生产|Production') : label('预发布|Staging')
}
function close() {
  draft.value = undefined
  original.value = undefined
  formError.value = ''
  targets.reset()
}
function reset() {
  generation++
  close()
  busy.value = false
  lines.reset()
  saved.value = false
  submit = mutation()
}
function edit(item?: CDPipeline) {
  if (!canEdit.value) return
  original.value = item
  saved.value = false
  draft.value = {
    name: item?.name || '',
    environment_id: item?.environment_id || '',
    enabled: item?.enabled ?? true,
  }
  void targets.load()
}
async function save(toggle?: CDPipeline) {
  const d = toggle
    ? {
        name: toggle.name,
        environment_id: toggle.environment_id,
        enabled: !toggle.enabled,
      }
    : draft.value
  if (!d || busy.value || !canEdit.value || (!toggle && !valid.value)) return
  const editing = toggle ?? original.value
  const current = generation
  busy.value = true
  formError.value = ''
  saved.value = false
  try {
    await submit(
      path.value + '/cd_pipelines' + (editing ? '/' + editing.id : ''),
      { ...d, name: d.name.trim(), ...(editing ? { version: editing.version } : {}) },
      editing ? 'PATCH' : 'POST',
    )
    if (current !== generation) return
    close()
    saved.value = true
    await lines.load()
  } catch (e) {
    if (current !== generation) return
    const message =
      e instanceof ApiError && e.code === 'cd_name_taken'
        ? label('名称已存在，请更换名称。|Choose another name.')
        : e instanceof ApiError && e.code === 'cd_limit'
          ? label('每项目最多 64 条发布流水线。|A project can have up to 64 CD pipelines.')
          : e instanceof ApiError && e.status === 409
            ? label(
                '配置已变化或不可用，请重新选择。|The configuration changed or is unavailable. Review your selection.',
              )
            : explain(e)
    if (toggle) {
      error.value = message
      return
    }
    formError.value = message
  } finally {
    if (current === generation) busy.value = false
  }
}
watch(
  [path, canEdit],
  () => {
    reset()
    void lines.load()
  },
  { immediate: true },
)
onBeforeUnmount(reset)
</script>
<template>
  <div class="bar">
    <div>
      <h2>{{ label('CD 流水线|CD pipelines') }}</h2>
      <p>
        {{
          label(
            '配置目标环境。申请发布时，可选择本项目任意流水线复检通过的制品。|Configure the destination. Release any verified artifact from this project.',
          )
        }}
      </p>
    </div>
    <div class="actions">
      <button :disabled="loading || busy" :aria-label="t('runs.refresh')" @click="lines.load()">
        <RefreshCw />
      </button>
      <button v-if="canEdit" :disabled="busy" class="primary" @click="edit()">
        <Plus />{{ label('新建 CD 流水线|New CD pipeline') }}
      </button>
    </div>
  </div>
  <p v-if="saved" role="status" class="success">
    {{ label('发布流水线已保存。|CD pipeline saved.') }}
  </p>
  <p v-if="error" role="alert" class="error">
    {{ translateError(error) }} <button @click="lines.load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-if="loading" role="status">{{ t('runs.loading') }}</p>
  <div v-else-if="!items.length && !error" class="card empty">
    <Rocket />
    <h2>{{ label('尚未配置命名 CD 流水线|No named CD pipelines') }}</h2>
    <p>
      {{
        label(
          '可直接申请默认发布，或先启用项目环境并创建 CD 流水线。|Use the default release or enable a project environment to create a CD pipeline.',
        )
      }}
    </p>
  </div>
  <AdminList
    v-else-if="items.length"
    class="cd-list"
    title="CD 流水线|CD pipelines"
    :columns="['名称|Name', '目标环境|Destination', '状态|Status', '操作|Actions']"
  >
    <article v-for="item in pageRows" :key="item.id" role="row">
      <div role="cell" class="name">
        <CellText :text="item.name" /><small>#{{ item.id }} · v{{ item.version }}</small>
      </div>
      <div role="cell" class="target">
        <CellText :text="item.environment_name" /><small
          >{{ environment(item.target) }} · v{{ item.environment_version }}</small
        >
      </div>
      <span role="cell" class="state"
        ><span class="badge" :class="item.ready ? 'succeeded' : 'pending'">{{
          item.ready
            ? label('已启用|Enabled')
            : item.enabled
              ? label('环境不可用|Destination unavailable')
              : label('已停用|Disabled')
        }}</span></span
      >
      <div role="cell" class="actions">
        <RouterLink
          :to="{ path: path + '/releases', query: { cd_id: item.id } }"
          :aria-label="label('发布申请|Release requests') + ' ' + item.name"
          :title="label('发布申请|Release requests')"
          ><ClipboardList
        /></RouterLink>
        <button
          v-if="canEdit"
          class="text"
          :disabled="busy"
          :aria-label="label('编辑|Edit') + ' ' + item.name"
          :title="label('编辑|Edit')"
          @click="edit(item)"
        >
          <Pencil />
        </button>
        <button
          v-if="canEdit"
          class="text"
          :disabled="busy"
          :aria-label="
            (item.enabled ? label('停用|Disable') : label('启用|Enable')) + ' ' + item.name
          "
          :title="item.enabled ? label('停用|Disable') : label('启用|Enable')"
          @click="save(item)"
        >
          <CirclePower />
        </button>
      </div>
    </article>
  </AdminList>
  <ListPager v-model="pageNumber" :pages="pageCount" :disabled="loading || busy" />
  <Modal
    v-if="draft"
    :busy
    :error="formError"
    :title="
      original ? label('编辑 CD 流水线|Edit CD pipeline') : label('新建 CD 流水线|New CD pipeline')
    "
    @close="close"
  >
    <form @submit.prevent="save()">
      <p v-if="choicesError" class="error" role="alert">
        {{ translateError(choicesError) }}
        <button type="button" @click="targets.load()">{{ t('shell.retry') }}</button>
      </p>
      <p v-else-if="waiting" role="status">{{ t('runs.loading') }}</p>
      <fieldset v-else :disabled="busy">
        <label
          >{{ label('流水线名称|Pipeline name')
          }}<input required maxlength="64" name="name" v-model="draft.name"
        /></label>
        <label
          >{{ label('目标环境|Destination')
          }}<select v-searchable v-model="draft.environment_id" name="environment_id" required>
            <option value="" disabled>
              {{ label('选择已启用的环境|Select an enabled environment') }}
            </option>
            <option v-for="e in enabledTargets" :key="e.id" :value="e.id">
              {{ e.name }} · {{ environment(e.target) }}
            </option>
          </select></label
        >
        <small v-if="!enabledTargets.length">{{
          label('请先创建并启用目标环境。|Create and enable a destination first.')
        }}</small>
        <label class="enable"
          ><input type="checkbox" name="enabled" v-model="draft.enabled" />{{
            label('启用此流水线|Enable this pipeline')
          }}</label
        >
        <small v-if="original">{{
          label(
            '保存将更新版本，旧版发布申请需重新提交。|Saving changes the version. Submit new requests for this pipeline.',
          )
        }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="close">
          {{ t('workspace.cancel') }}</button><button
          type="submit"
          class="primary"
          :disabled="busy || waiting || !!choicesError || !valid"
        >
          {{ t('workspace.save') }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.cd-list {
  --columns: 1.35fr 1.35fr minmax(104px, 1fr) 122px;
  --compact-columns: minmax(0, 1fr) auto;
  --compact-areas: 'name state' 'target actions';
}
small {
  display: block;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.enable {
  display: flex;
  align-items: center;
  gap: 8px;
}
.enable input {
  width: auto;
}
.actions a {
  display: inline-flex;
  color: var(--muted);
  padding: 6px;
}
.actions a svg {
  width: 16px;
  height: 16px;
}
@container admin-list (max-width:660px) {
  .name {
    grid-area: name;
  }
  .target {
    grid-area: target;
  }
  .state {
    grid-area: state;
    justify-self: end;
  }
  article .actions {
    grid-area: actions;
    gap: 0;
  }
}
</style>
