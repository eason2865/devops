<script setup lang="ts">
import { computed, watch } from 'vue'
import { ArrowUp, ArrowDown, Plus, Trash2, X } from '@lucide/vue'
import { approvalLabel, approverName, levelLabel, type Approver } from './approval'
import { emptyLevel, type ApprovalDraft } from './approvalDraft'
import { label } from './navigation'
import { t, translateError } from './i18n'
import { useChoicePages } from './useChoicePages'

const props = defineProps<{ projectId: string }>()
const draft = defineModel<ApprovalDraft>({ required: true })
const sequential = computed(() => draft.value.mode === 'sequential')
const groups = computed(() => (sequential.value ? draft.value.levels : [draft.value]))
const selected = computed(
  () => new Set(groups.value.flatMap((group) => group.people.map((person) => person.id))),
)
const { items, remote, load, reset } = useChoicePages<Approver>(
  () => '/projects/' + props.projectId + '/approvers',
)
watch(
  () => draft.value.mode !== 'project',
  (designated) => {
    if (designated) void load()
    else reset()
  },
  { immediate: true },
)

function add(event: Event, group: { people: Approver[] }) {
  const select = event.target as HTMLSelectElement
  const person = items.value.find((item) => item.id === select.value)
  select.value = ''
  if (!person || selected.value.has(person.id) || selected.value.size >= 20) return
  group.people.push(person)
  if (remote.query) remote.search('')
}
function move(i: number, direction: number) {
  const levels = draft.value.levels
  levels.splice(i + direction, 0, levels.splice(i, 1)[0])
}
</script>

<template>
  <label>
    {{ label('审批方式|Approval policy') }}
    <select v-searchable name="approval_mode" v-model="draft.mode">
      <option value="project">{{ approvalLabel('project') }}</option>
      <option value="any">{{ approvalLabel('any') }}</option>
      <option value="all">{{ approvalLabel('all') }}</option>
      <option value="sequential">{{ approvalLabel('sequential') }}</option>
    </select>
  </label>
  <div v-if="draft.mode !== 'project'" class="picker">
    <div class="level-actions" v-if="sequential">
      <span>{{ label('审批级别|Levels') }} · {{ groups.length }}/5</span>
      <button
        type="button"
        class="text"
        name="add_level"
        :disabled="groups.length >= 5"
        @click="draft.levels.push(emptyLevel())"
      >
        <Plus />{{ label('添加一级|Add level') }}
      </button>
    </div>
    <small v-if="sequential">
      {{
        label(
          '按顺序逐级审批，驳回即结束。每人只能参与一级。|Levels run in order. A rejection ends the request. Assign each person to one level.',
        )
      }}
      {{ selected.size }}/20
    </small>
    <div
      v-for="(group, i) in groups"
      :key="sequential ? i : 'single'"
      :class="{ 'approval-level': sequential }"
    >
      <div v-if="sequential" class="level-actions">
        <strong>{{ levelLabel(i + 1) }}</strong>
        <select
          v-searchable
          v-model="group.mode"
          :name="'level_mode_' + (i + 1)"
          :aria-label="levelLabel(i + 1) + ' · ' + label('审批方式|Voting rule')"
        >
          <option value="any">{{ label('或签|Any one') }}</option>
          <option value="all">{{ label('会签|Everyone') }}</option>
        </select>
        <button
          v-if="i > 0"
          type="button"
          class="icon"
          name="move_up"
          :aria-label="label('上移|Move up') + ' ' + levelLabel(i + 1)"
          @click="move(i, -1)"
        >
          <ArrowUp />
        </button>
        <button
          v-if="i < groups.length - 1"
          type="button"
          class="icon"
          name="move_down"
          :aria-label="label('下移|Move down') + ' ' + levelLabel(i + 1)"
          @click="move(i, 1)"
        >
          <ArrowDown />
        </button>
        <button
          v-if="groups.length > 2"
          type="button"
          class="icon"
          name="remove_level"
          :aria-label="label('移除|Remove') + ' ' + levelLabel(i + 1)"
          @click="draft.levels.splice(i, 1)"
        >
          <Trash2 />
        </button>
      </div>
      <label>
        <span v-if="!sequential"
          >{{ label('指定审批人|Designated approvers') }} · {{ selected.size }}/20</span
        >
        <select
          v-searchable="remote"
          :name="sequential ? 'approver_' + (i + 1) : 'approver'"
          :aria-label="
            (sequential ? levelLabel(i + 1) + ' · ' : '') + label('指定审批人|Designated approvers')
          "
          :disabled="selected.size >= 20"
          @change="add($event, group)"
        >
          <option value="" disabled selected>
            {{ label('按名称或 #账号 ID 搜索添加|Search by name or #user ID') }}
          </option>
          <option
            v-for="person in items"
            :key="person.id"
            :value="person.id"
            :disabled="selected.has(person.id)"
          >
            {{ approverName(person) }}
          </option>
        </select>
      </label>
      <div v-if="group.people.length" class="approval-chips">
        <button
          v-for="(person, position) in group.people"
          :key="person.id"
          type="button"
          :aria-label="label('移除|Remove') + ' ' + approverName(person)"
          @click="group.people.splice(position, 1)"
        >
          <span>{{ approverName(person) }}</span><X />
        </button>
      </div>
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
    <small v-else-if="selected.size >= 20">
      {{
        label(
          '已达 20 人上限，请移除成员后再添加。|Remove a reviewer before adding more. The limit is 20.',
        )
      }}
    </small>
    <small v-else-if="!sequential">
      {{
        label(
          draft.mode === 'all'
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
.picker,
.approval-level {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.approval-level {
  padding: 10px;
  border: 1px solid var(--line);
  border-radius: 8px;
}
.level-actions {
  display: flex;
  gap: 4px;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  min-width: 0;
}
.level-actions strong {
  white-space: nowrap;
}
.level-actions select {
  flex: 1;
  min-width: 85px;
  max-width: 200px;
  margin-right: auto;
  margin-left: 4px;
  min-height: 32px;
  padding: 3px 6px;
}
.level-actions button {
  min-height: 30px;
}
.level-actions .icon {
  width: 30px;
  height: 30px;
}
.approval-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 5px;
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
