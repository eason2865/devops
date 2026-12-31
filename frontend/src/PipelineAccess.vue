<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, explain, mutation, principalName, request, type Principal } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { pipelineName, type Pipeline } from './stages'
import { useChoicePages } from './useChoicePages'
import MemberMultiSelect from './MemberMultiSelect.vue'
import Modal from './Modal.vue'
import PipelineLeave from './PipelineLeave.vue'

interface Member extends Principal {
  eligible?: boolean
}
interface Policy {
  version: string
  members: Member[]
}
const props = defineProps<{
  projectId: string
  pipeline: Pick<Pipeline, 'id' | 'name'>
  action: 'run' | 'edit' | 'cd_edit' | 'cd_request'
}>()
const emit = defineEmits<{ close: []; saved: [] }>()
const cd = props.action.startsWith('cd_')
const base =
  '/projects/' +
  props.projectId +
  '/' +
  { run: 'ci_', edit: 'ci_edit_', cd_edit: 'cd_edit_', cd_request: 'cd_request_' }[props.action]
const editing = {
  title: '编辑权限|Edit access',
  toggle: 'restrict_edits',
  limit: '仅允许指定成员编辑|Limit edits to selected members',
  list: '编辑名单|Edit list',
  empty:
    '暂无可选成员。请先授予项目流水线编辑权限。|No eligible members. Grant pipeline edit permission in the project first.',
  clear:
    '确认解除限制，恢复按项目权限编辑|Remove the restriction and restore project edit permissions',
}
const copy = {
  edit: {
    ...editing,
    hint: '仅限制编排修改、重命名和归档，仍须具备项目编辑权限。运行、复制和源码绑定权限不变。名单同样适用于个人令牌，平台管理员不受名单限制。|Editing, renaming and archiving still require project edit permission. Running, copying and source binding are unaffected. The list applies to token owners. Platform administrators are exempt.',
  },
  run: {
    title: '运行权限|Run access',
    toggle: 'restrict_runs',
    limit: '仅允许指定成员运行|Limit runs to selected members',
    list: '运行名单|Run list',
    empty:
      '暂无可选成员。请先授予项目运行权限。|No eligible members. Grant run permission in the project first.',
    clear:
      '确认解除限制，恢复按项目权限运行|Remove the restriction and restore project run permissions',
    hint: '运行和重跑仍须具备对应项目权限。名单同样适用于个人令牌和 Git 触发账号，平台管理员不受名单限制。|Starting and rerunning builds still requires project permissions. The list also applies to personal token owners and Git trigger accounts. Platform administrators are exempt.',
  },
  cd_edit: {
    ...editing,
    empty:
      '暂无可选成员。请先授予项目流水线编辑和发布查看权限。|No eligible members. Grant pipeline edit and release view permissions first.',
    hint: '修改编排、重命名和启停仍需项目编辑权限。复制和申请权限不变。名单适用于个人令牌，平台管理员不受名单限制。|Editing, renaming and enabling or disabling this CD pipeline still require project edit permission. Copying and requesting releases are unaffected. Token owners are covered. Platform administrators are exempt.',
  },
  cd_request: {
    title: '申请权限|Request access',
    toggle: 'restrict_requests',
    limit: '仅允许指定成员发起发布申请|Limit release requests to selected members',
    list: '申请名单|Request list',
    empty:
      '暂无可选成员。请先授予项目发布申请权限。|No eligible members. Grant permission to request releases in this project first.',
    clear:
      '确认解除限制，恢复按项目权限申请|Remove the restriction and restore project request permissions',
    hint: '适用于此 CD 的各阶段及发布计划，仍须具备项目和环境权限。已有申请不受影响。名单适用于个人令牌，平台管理员不受名单限制。|Applies to every stage of this CD pipeline and to release plans. Project and environment permissions still apply. Existing requests are unaffected. Token owners are covered. Platform administrators are exempt.',
  },
}[props.action]
const path = base + 'access/' + props.pipeline.id
const submit = mutation()
const controller = new AbortController()
const leave = ref<InstanceType<typeof PipelineLeave>>()
const policy = ref<Policy>()
const members = ref<Member[]>([])
const restricted = ref(false)
const clearConfirmed = ref(false)
const conflict = ref(false)
const reviewed = ref(false)
const reading = ref(false)
const saving = ref(false)
const error = ref('')
const candidates = useChoicePages<Member>(() => base + 'candidates')
const selected = computed(() => new Set(members.value.map((m) => m.id)))
const clearing = computed(() => !restricted.value && !!policy.value?.members.length)
const invalid = computed(() => members.value.some((m) => m.eligible === false))
const changed = computed(() => {
  if (!policy.value) return false
  if (!restricted.value) return clearing.value
  const previous = policy.value.members
  return (
    !previous.length ||
    previous.length !== selected.value.size ||
    previous.some((m) => !selected.value.has(m.id))
  )
})
const canSave = computed(() => {
  if (!changed.value || conflict.value || saving.value || reading.value) return false
  if (!restricted.value) return clearConfirmed.value
  return !invalid.value && selected.value.size > 0 && selected.value.size <= 20
})

function display(m: Member) {
  return principalName(m) + (m.eligible === false ? label(' · 已失效| · Ineligible') : '')
}

function close() {
  if (saving.value) return
  if (changed.value) void leave.value?.ask('close')
  else emit('close')
}

function refreshCandidates() {
  candidates.reset()
  if (restricted.value) void candidates.load()
}

watch(restricted, () => {
  clearConfirmed.value = false
  refreshCandidates()
})

async function read() {
  if (reading.value || saving.value) return
  reading.value = true
  error.value = ''
  try {
    const result = await request<Policy>(path, { signal: controller.signal })
    if (controller.signal.aborted) return
    if (policy.value) {
      // Keep the draft separate from the latest policy after a version conflict.
      reviewed.value = true
      clearConfirmed.value = false
      refreshCandidates()
    } else {
      members.value = result.members
      restricted.value = !!result.members.length
    }
    policy.value = result
    conflict.value = false
  } catch (err) {
    error.value = explain(err)
  } finally {
    reading.value = false
  }
}

async function save() {
  if (!canSave.value || !policy.value) return
  saving.value = true
  error.value = ''
  try {
    await submit(
      path,
      { version: policy.value.version, member_ids: restricted.value ? [...selected.value] : [] },
      'PATCH',
    )
    if (!controller.signal.aborted) emit('saved')
  } catch (err) {
    conflict.value =
      err instanceof ApiError && err.code === (cd ? 'cd_access_changed' : 'ci_access_changed')
    error.value = explain(err)
  } finally {
    saving.value = false
  }
}
onMounted(read)
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <Modal :title="label(copy.title)" :busy="saving" :error @close="close">
    <form class="ci-access" @submit.prevent="save">
      <strong>{{ pipelineName(pipeline.id, pipeline.name) }}</strong>
      <p v-if="reading" role="status">{{ t('shell.loading') }}</p>
      <button v-else-if="!policy || conflict" name="refresh_access" type="button" @click="read">
        {{
          conflict
            ? label('查看最新名单，保留草稿|Load current list and keep draft')
            : t('shell.retry')
        }}
      </button>
      <fieldset v-if="policy" :disabled="reading || saving">
        <p v-if="reviewed" role="status" class="comparison">
          {{ label('最新名单|Current list') }} ·
          {{ policy.members.map(display).join(', ') || label('按项目权限|Project permissions')
          }}<br />
          {{
            label(
              '已保留下方草稿。保存将替换最新设置。|Your draft is below. Saving replaces the current settings.',
            )
          }}
        </p>
        <label class="toggle"
          ><input type="checkbox" :name="copy.toggle" v-model="restricted" />
          {{ label(copy.limit) }}</label
        >
        <template v-if="restricted">
          <MemberMultiSelect
            v-model="members"
            :name="cd ? 'cd_member' : 'ci_member'"
            :title="label(copy.list)"
            :items="candidates.items.value"
            :selected
            :remote="candidates.remote"
            :display
            chips="ci-chips"
            :placeholder="label('按名称或 #成员编号搜索添加|Search by name or #member ID')"
          />
          <small v-if="candidates.error.value" role="alert" class="error">
            {{ translateError(candidates.error.value) }}
            <button type="button" class="text" @click="candidates.load">
              {{ t('shell.retry') }}
            </button>
          </small>
          <small
            v-else-if="
              !candidates.loading.value &&
              !candidates.remote.query &&
              !candidates.items.value.length
            "
            role="status"
          >
            {{ label(copy.empty) }}
          </small>
          <small v-if="invalid" class="error" role="alert">{{
            label('请移除失效成员。|Remove ineligible members first.')
          }}</small>
          <small v-else-if="!members.length">{{
            label('至少选择一位成员。|Select at least one member.')
          }}</small>
          <small v-else-if="selected.size >= 20">{{
            label(
              '已达 20 人上限，请先移除成员再添加。|Remove a member before adding more. The limit is 20.',
            )
          }}</small>
        </template>
        <label v-if="clearing" class="toggle">
          <input type="checkbox" name="confirm_unrestrict" v-model="clearConfirmed" />
          {{ label(copy.clear) }}
        </label>
        <small class="hint">
          {{ label(copy.hint) }}
        </small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="saving" @click="emit('close')">
          {{ changed ? label('放弃修改|Discard changes') : t('workspace.cancel') }}
        </button>
        <button
          :name="cd ? 'save_cd_access' : 'save_ci_access'"
          class="primary"
          :disabled="!canSave"
        >
          {{ label('保存权限|Save access') }}
        </button>
      </div>
    </form>
  </Modal>
  <PipelineLeave
    ref="leave"
    :title="label('权限修改尚未保存|Unsaved access changes')"
    :dirty="changed"
    :busy="saving"
    :config-open="false"
    :can-keep="false"
    @discard="emit('close')"
  />
</template>

<style scoped>
.ci-access,
.comparison {
  overflow-wrap: anywhere;
}
.toggle {
  display: flex;
  align-items: center;
  gap: 8px;
}
.comparison {
  padding: 10px;
  background: var(--subtle);
  border-radius: 6px;
}
</style>
