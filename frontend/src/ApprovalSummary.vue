<script setup lang="ts">
import { computed } from 'vue'
import {
  approvalLabel,
  approvalProgress,
  approverName,
  type ApprovalPolicy,
  type Review,
} from './approval'
import { label } from './navigation'
import { locale } from './i18n'

const props = defineProps<{
  policy?: ApprovalPolicy & { status?: string; created_by?: string; reviews?: Review[] }
  requester?: string
}>()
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
  return person ? approverName(person) : '#' + id
}
</script>

<template>
  <div class="approval-summary">
    <span>
      {{
        policy?.approval_mode === 'all' && policy.status
          ? approvalProgress(policy)
          : approvalLabel(policy?.approval_mode)
      }}
    </span>
    <small v-if="remaining.length">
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
      {{ remaining.map(approverName).join(label('、|, ')) }}
    </small>
    <small v-if="excluded">
      {{ approverName(excluded) }} · {{ label('申请人不参与审批|Requester excluded from review') }}
    </small>
    <div
      v-if="policy?.reviews?.length"
      class="votes"
      role="region"
      :aria-label="label('审批意见|Review notes')"
      tabindex="0"
    >
      <div v-for="review in policy.reviews" :key="review.reviewed_by" class="vote">
        <strong>{{ name(review.reviewed_by) }}</strong>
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
