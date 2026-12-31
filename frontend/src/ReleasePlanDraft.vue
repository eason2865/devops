<script setup lang="ts">
import { computed, ref, onBeforeUnmount } from 'vue'
import { ArrowUp, ArrowDown, Pencil, Plus, RefreshCw, Trash2 } from '@lucide/vue'
import {
  ApiError,
  explain,
  mutation,
  page,
  permits,
  serverTime,
  type Project,
  type User,
} from './api'
import { actionErrors } from './errorMessages'
import type { CDPipeline } from './CDPipelines.vue'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { wavesOf, waveTitle, type ReleasePlan, type ServiceDraft } from './releasePlan'
import Releases from './Releases.vue'
import { useDeploymentWindow } from './deploymentWindow'
import DeploymentWindow from './DeploymentWindow.vue'
import CellText from './CellText.vue'
import PipelineLeave from './PipelineLeave.vue'

const props = defineProps<{ project: Project; me: User }>()
const emit = defineEmits<{ cancel: []; created: [plan: ReleasePlan] }>()
const name = ref('')
const services = ref<(ServiceDraft & { wave: number })[]>([])
const { now, zone } = useDeploymentWindow(() => services.value.map((row) => row.input))
const waves = computed(() => wavesOf(services.value))
const editing = ref<number>()
const busy = ref(false)
const error = ref('')
const denied = ref(new Set<string>())
const accessUnknown = ref(false)
const restricted = computed(() => services.value.some(({ input }) => denied.value.has(input.cd_id)))
const leave = ref<InstanceType<typeof PipelineLeave>>()
const dirty = computed(() => !!name.value || services.value.length > 0)
const length = computed(() => [...name.value.trim()].length)
const canSubmit = computed(
  () =>
    !busy.value &&
    !accessUnknown.value &&
    !restricted.value &&
    !editingService.value &&
    length.value >= 1 &&
    length.value <= 80 &&
    services.value.length >= 2 &&
    services.value.length <= 20 &&
    permits(props.project, 'release.view') &&
    permits(props.project, 'release.create'),
)
const editingService = computed(() => {
  const i = editing.value
  return i === undefined
    ? undefined
    : { original: services.value[i], reserved: services.value.filter((_, index) => index !== i) }
})
function apply(service: ServiceDraft) {
  const i = editing.value
  if (i === undefined || busy.value) return
  const wave = services.value[i]?.wave || waves.value.length || 1
  services.value.splice(i, 1, { ...service, wave })
  denied.value.delete(service.input.cd_id)
  editing.value = undefined
  error.value = ''
}
function order() {
  services.value = waves.value.flatMap((group, i) =>
    group.map((item) => ({ ...item, wave: i + 1 })),
  )
  error.value = ''
}
function move(index: number, to: number) {
  const current = services.value[index]
  const other = services.value[to]
  if (!other) return
  services.value[index] = { ...other, wave: current.wave }
  services.value[to] = { ...current, wave: other.wave }
  error.value = ''
}
function remove(index: number) {
  services.value.splice(index, 1)
  order()
}
async function cancel() {
  if (await leave.value?.ask('close')) emit('cancel')
}
const submit = mutation()
let active = true
onBeforeUnmount(() => {
  active = false
})
async function refreshAccess() {
  busy.value = true
  error.value = ''
  try {
    const { items } = await page<CDPipeline>('/projects/' + props.project.id + '/cd_pipelines')
    if (!active) return
    accessUnknown.value = false
    const allowed = new Set(
      items.filter((line) => line.can_request === true).map((line) => line.id),
    )
    denied.value = new Set(
      services.value.map(({ input }) => input.cd_id).filter((id) => !allowed.has(id)),
    )
  } catch (err) {
    accessUnknown.value = true
    error.value = explain(err)
  } finally {
    busy.value = false
  }
}
async function save() {
  if (!canSubmit.value) return
  const now = serverTime()
  let earliest = now
  for (const wave of waves.value) {
    for (const { input, cdName } of wave) {
      if (!input.deploy_until) continue
      const end = Date.parse(input.deploy_until)
      if (end < now + 60000 || end <= earliest) {
        error.value =
          cdName +
          ' · ' +
          label(
            '请检查窗口结束时间，须至少还剩一分钟且晚于前序批次开始时间。|The window must close at least a minute from now and after all earlier waves can start.',
          )
        return
      }
    }
    earliest = Math.max(
      earliest,
      ...wave.map(({ input }) => (input.deploy_from ? Date.parse(input.deploy_from) : now)),
    )
  }
  busy.value = true
  error.value = ''
  try {
    const result = await submit<ReleasePlan>('/projects/' + props.project.id + '/release_plans', {
      name: name.value.trim(),
      waves: waves.value.map((wave) => wave.map((s) => s.input)),
    })
    if (active) emit('created', result)
  } catch (err) {
    if (active && err instanceof ApiError && err.code === 'cd_request_forbidden') {
      await refreshAccess()
      if (!error.value && !restricted.value) error.value = explain(err)
    } else error.value = explain(err)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <PipelineLeave
    ref="leave"
    :title="label('发布计划尚未提交|Unsaved release plan')"
    :dirty
    :busy
    :config-open="!!editingService"
    :can-keep="false"
  />
  <div class="bar">
    <h2>{{ label('新建发布计划|New release plan') }}</h2>
    <div class="actions">
      <button :disabled="busy" @click="cancel">{{ t('workspace.cancel') }}</button>
      <button name="submit_plan" class="primary" :disabled="!canSubmit" @click="save">
        {{ busy ? label('正在提交…|Submitting…') : label('提交计划|Submit plan') }}
      </button>
    </div>
  </div>
  <p v-if="error" class="error" role="alert">{{ translateError(error) }}</p>
  <p v-if="restricted || accessUnknown" class="error" role="alert">
    {{
      accessUnknown
        ? label('无法核对 CD 申请权限，请重试。|Unable to check request access. Try again.')
        : translateError(actionErrors.cd_request_forbidden)
    }}
    <button name="refresh_cd_access" :disabled="busy" @click="refreshAccess">
      <RefreshCw />{{ label('重新检查权限|Recheck access') }}
    </button>
  </p>
  <fieldset :disabled="busy">
    <div class="draft-top">
      <label
        >{{ label('计划名称|Plan name') }}
        <input
          name="plan_name"
          v-model="name"
          :placeholder="label('输入 1–80 个字符|Enter 1–80 characters')"
          :aria-invalid="length > 80"
          required
        />
        <small :class="{ danger: length > 80 }">{{ length }}/80</small>
      </label>
      <button
        name="add_service"
        :disabled="services.length >= 20"
        @click="editing = services.length"
      >
        <Plus />{{ label('添加服务|Add service') }}
      </button>
    </div>
    <p class="hint">
      {{
        label(
          '选择 2–20 个服务，每条 CD 和每个环境只能使用一次。全部批准后手动部署，同批可并行，上一批全部成功后放行下一批。|Choose 2–20 services with distinct pipelines and destinations. After all approvals, deploy manually in parallel within each wave. Each wave must succeed before the next starts.',
        )
      }}
    </p>
    <div v-if="services.length" class="card records-list">
      <div class="record labels">
        <span>{{ label('批次|Wave') }}</span><span>{{ label('CD / 环境|CD / Destination') }}</span>
        <span>{{ label('来源 / 理由|Source / Reason') }}</span><span>{{
          t('workspace.actions')
        }}</span>
      </div>
      <div v-for="(item, i) in services" :key="item.input.cd_id" class="record">
        <select
          v-searchable
          name="wave"
          :aria-label="label('批次|Wave') + ' · ' + item.cdName"
          v-model.number="item.wave"
          @change="order"
        >
          <option v-for="n in waves.length" :key="n" :value="n">{{ waveTitle(n) }}</option>
          <option
            v-if="item.wave !== waves.length || waves[item.wave - 1].length > 1"
            :value="waves.length + 1"
          >
            {{ label('+ 新批次|+ New wave') }}
          </option>
        </select>
        <div>
          <strong><CellText :text="item.cdName" /></strong>
          <small v-if="denied.has(item.input.cd_id)" class="danger">
            {{ label('无申请权限|Cannot request') }}
          </small>
          <small
            ><CellText
              :text="
                item.environmentName +
                ' · ' +
                (item.input.target === 'production'
                  ? label('生产|Production')
                  : label('预发布|Staging'))
              "
          /></small>
        </div>
        <div>
          <CellText
            :text="item.input.run_id ? '#' + item.input.run_id : item.input.image || '—'"
            :detail="item.input.image"
          />
          <small><CellText :text="item.input.reason" /></small>
          <DeploymentWindow :item="item.input" :now :zone compact />
        </div>
        <div class="actions">
          <button
            class="icon text"
            :aria-label="label('上移|Move up') + ' ' + item.cdName"
            :disabled="i === 0"
            @click="move(i, i - 1)"
          >
            <ArrowUp />
          </button>
          <button
            class="icon text"
            :aria-label="label('下移|Move down') + ' ' + item.cdName"
            :disabled="i === services.length - 1"
            @click="move(i, i + 1)"
          >
            <ArrowDown />
          </button>
          <button
            name="edit_service"
            class="icon text"
            :aria-label="label('编辑|Edit') + ' ' + item.cdName"
            @click="editing = i"
          >
            <Pencil />
          </button>
          <button
            name="remove_service"
            class="icon text danger"
            :aria-label="label('移除|Remove') + ' ' + item.cdName"
            @click="remove(i)"
          >
            <Trash2 />
          </button>
        </div>
      </div>
    </div>
    <small v-if="services.length"
      >{{ label('服务|Services') }} {{ services.length }} / 20 · {{ label('批次|Waves') }}
      {{ waves.length }}</small
    >
  </fieldset>
  <Releases
    v-if="editingService"
    :project
    :me
    tool="releases"
    :service-editor="editingService"
    @cancel="editing = undefined"
    @service="apply"
  />
</template>
<style scoped>
fieldset {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 14px;
  padding: 0;
  border: none;
  min-width: 0;
}
.draft-top,
.draft-top label {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.draft-top {
  justify-content: space-between;
}
.draft-top label {
  flex: 1 1 320px;
  min-width: 0;
}
.draft-top input {
  flex: 1 1 130px;
  min-width: 0;
  max-width: 360px;
}
.records-list {
  --columns: 120px minmax(0, 1fr) minmax(0, 1fr) 174px;
}
small {
  display: block;
}
@container (max-width:680px) {
  .record {
    --narrow: 102px minmax(0, 1fr);
  }
  .record > :nth-child(3),
  .record > .actions {
    grid-column: 1/-1;
  }
  .record .actions {
    flex-wrap: wrap;
  }
}
</style>
