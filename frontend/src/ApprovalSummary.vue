<script setup lang="ts">
import { principalName } from './api'
import { computed } from 'vue'
import {
  approvalLabel,
  approvalProgress,
  isSequential,
  levelLabel,
  reviewLevels,
  type ApprovalPolicy,
  type Review,
} from './approval'
import { label } from './navigation'
import { locale } from './i18n'

const props = defineProps<{
  policy?: ApprovalPolicy & { status?: string; created_by?: string; reviews?: Review[] }
  requester?: string
}>()
const sequential = computed(() => isSequential(props.policy))
const levels = computed(() => reviewLevels(props.policy))
const active = computed(() => levels.value.findIndex((level) => !level.passed))
function state(index: number) {
  const level = levels.value[index]
  if (level.rejected) return label('已驳回|Rejected')
  if (level.passed) return label('已通过|Approved')
  if (index !== active.value) return label('未开始|Not started')
  return props.policy?.status === 'pending' ? label('待审批|Pending') : label('已终止|Stopped')
}
function reviewer(id: string) {
  const display = name(id)
  if (id === (props.policy?.created_by ?? props.requester))
    return display + label('（申请人）| (requester)')
  const voted = props.policy?.reviews?.find((review) => review.reviewed_by === id)
  return voted ? display + (voted.decision === 'approved' ? ' ✓' : ' ×') : display
}
const excluded = computed(() =>
  props.policy?.approval_mode === 'any'
    ? props.policy.approvers?.find(
        (person) => person.id === (props.policy?.created_by ?? props.requester),
      )
    : undefined,
)
const remaining = computed(
  () =>
    props.policy?.approvers?.filter(
      (person) =>
        person.id !== excluded.value?.id &&
        !props.policy?.reviews?.some((review) => review.reviewed_by === person.id),
    ) ?? [],
)
function name(id: string) {
  const person = props.policy?.approvers?.find((item) => item.id === id)
  return person ? principalName(person) : '#' + id
}
function voteAuthor(id: string) {
  const index = levels.value.findIndex((level) => level.approver_ids.includes(id))
  return index >= 0 ? levelLabel(index + 1) + ' · ' + name(id) : name(id)
}
</script>

<template>
  <div class="approval-summary">
    <span>
      {{
        policy && (policy.approval_mode === 'all' || sequential) && policy.status
          ? approvalProgress(policy)
          : approvalLabel(policy?.approval_mode)
      }}
    </span>
    <ol v-if="levels.length" class="approval-levels">
      <li
        v-for="(level, i) in levels"
        :key="i"
        :aria-current="policy?.status === 'pending' && i === active ? 'step' : undefined"
      >
        <div>
          <strong
            >{{ levelLabel(i + 1) }} ·
            {{ label(level.mode === 'any' ? '或签|Any one' : '会签|Everyone') }}</strong
          >
          <span v-if="policy?.status" :class="{ danger: level.rejected }">
            {{ state(i) }} {{ level.approved }}/{{ level.required }}
          </span>
        </div>
        <small>{{ level.approver_ids.map(reviewer).join(label('、|, ')) }}</small>
      </li>
    </ol>
    <small v-else-if="sequential" class="danger">
      {{
        label(
          '审批级别不可用，请刷新并核对设置。|Approval levels are unavailable. Refresh and check the settings.',
        )
      }}
    </small>
    <small v-else-if="remaining.length">
      {{
        label(
          !policy?.status
            ? '指定审批人|Reviewers'
            : policy.status === 'pending'
              ? '待审批|Awaiting review'
              : '未审核|No decision',
        )
      }}
      ·
      {{ remaining.map(principalName).join(label('、|, ')) }}
    </small>
    <small v-if="excluded">
      {{ principalName(excluded) }} · {{ label('申请人不参与审批|Requester excluded from review') }}
    </small>
    <div
      v-if="policy?.reviews?.length"
      class="votes"
      role="region"
      :aria-label="label('审批意见|Review notes')"
      tabindex="0"
    >
      <div v-for="review in policy.reviews" :key="review.reviewed_by" class="vote">
        <strong>{{ voteAuthor(review.reviewed_by) }}</strong>
        <span :class="{ danger: review.decision === 'rejected' }">
          {{ label(review.decision === 'approved' ? '已批准|Approved' : '已驳回|Rejected') }}
        </span>
        <small
          ><time :datetime="review.reviewed_at">{{
            new Date(review.reviewed_at).toLocaleString(locale, { hourCycle: 'h23' })
          }}</time></small
        >
        <div>{{ review.note }}</div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.approval-summary {
  display: grid;
  gap: 5px;
  min-width: 0;
  overflow-wrap: anywhere;
  white-space: normal;
}
.approval-levels {
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: 13px;
}
.approval-levels li {
  padding: 5px 10px;
  border-left: 2px solid var(--line);
}
.approval-levels li[aria-current] {
  border-color: var(--accent);
  background: var(--subtle);
}
.approval-levels li > div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 4px 8px;
  flex-wrap: wrap;
}
.votes {
  max-height: min(32vh, 288px);
  overflow: auto;
}
.vote {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  align-items: baseline;
  padding: 6px 0;
  border-top: 1px solid var(--line);
}
.vote div {
  flex-basis: 100%;
  white-space: pre-wrap;
}
</style>
