<script setup lang="ts">
import { watch } from 'vue'
import { X } from '@lucide/vue'
import { approvalLabel, approverName, type ApprovalMode, type Approver } from './approval'
import { label } from './navigation'
import { t, translateError } from './i18n'
import { useChoicePages } from './useChoicePages'

const props = defineProps<{ projectId: string }>()
const mode = defineModel<ApprovalMode>('mode', { default: 'project' })
const people = defineModel<Approver[]>('people', { default: () => [] })
const { items, remote, load, reset } = useChoicePages<Approver>(
  () => '/projects/' + props.projectId + '/approvers',
)
const selected = (id: string) => people.value.some((person) => person.id === id)

watch(
  () => mode.value !== 'project',
  (designated) => {
    if (designated) void load()
    else reset()
  },
  { immediate: true },
)

function add(event: Event) {
  const select = event.target as HTMLSelectElement
  const person = items.value.find((item) => item.id === select.value)
  select.value = ''
  if (!person || selected(person.id) || people.value.length >= 20) return
  people.value = [...people.value, person]
  if (remote.query) remote.search('')
}
</script>

<template>
  <label>
    {{ label('审批方式|Approval policy') }}
    <select v-searchable name="approval_mode" v-model="mode">
      <option value="project">{{ approvalLabel('project') }}</option>
      <option value="any">{{ approvalLabel('any') }}</option>
      <option value="all">{{ approvalLabel('all') }}</option>
    </select>
  </label>
  <div v-if="mode !== 'project'" class="picker">
    <label>
      {{ label('指定审批人|Designated approvers') }} · {{ people.length }}/20
      <select v-searchable="remote" name="approver" :disabled="people.length >= 20" @change="add">
        <option value="" disabled selected>
          {{ label('按名称或 #账号 ID 搜索添加|Search by name or #user ID') }}
        </option>
        <option
          v-for="person in items"
          :key="person.id"
          :value="person.id"
          :disabled="selected(person.id)"
        >
          {{ approverName(person) }}
        </option>
      </select>
    </label>
    <div v-if="people.length" class="approval-chips">
      <button
        v-for="person in people"
        :key="person.id"
        type="button"
        :aria-label="label('移除|Remove') + ' ' + approverName(person)"
        @click="people = people.filter((p) => p.id !== person.id)"
      >
        <span>{{ approverName(person) }}</span><X />
      </button>
    </div>
    <small v-if="remote.error" role="alert" class="error">
      {{ translateError(remote.error) }}
      <button type="button" class="text" @click="load">{{ t('shell.retry') }}</button>
    </small>
    <small v-else-if="!remote.loading && !remote.query && !items.length" role="status">
      {{
        label(
          '暂无候选人，请先为成员授予发布审批权限。|Grant release approval permission to project members first.',
        )
      }}
    </small>
    <small v-else>
      {{
        label(
          mode === 'all'
            ? '全员通过才可发布，任一人驳回即结束。必签人不能发起申请。|Every reviewer must approve. One rejection ends review. Required approvers cannot submit a request.'
            : '一人审批即结束，申请人不能自审。|One decision ends review. Requesters cannot review their own requests.',
        )
      }}
    </small>
    <small>{{
      label(
        '启用后，同一通道须使用绑定环境的 CD 流水线。|Once enabled, this channel requires a CD pipeline bound to an environment.',
      )
    }}</small>
  </div>
</template>

<style scoped>
.picker {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.approval-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.approval-chips button {
  max-width: 100%;
  padding: 4px 8px;
  min-height: 30px;
  font-size: 13px;
  background: var(--subtle);
}
.approval-chips span {
  white-space: normal;
  overflow-wrap: anywhere;
}
.approval-chips svg {
  flex: none;
  width: 14px;
  height: 14px;
}
</style>
