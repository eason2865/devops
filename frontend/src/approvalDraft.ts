import {
  isSequential,
  levelLabel,
  reviewLevels,
  type ApprovalMode,
  type ApprovalPolicy,
  type Approver,
} from './approval'
import { label } from './navigation'

export interface ApprovalDraft {
  mode: ApprovalMode
  people: Approver[]
  levels: { mode: 'any' | 'all'; people: Approver[] }[]
}

export function emptyLevel(): ApprovalDraft['levels'][number] {
  return { mode: 'any', people: [] }
}

// Keep independent single-level and multi-level drafts when changing modes.
// In particular, never cast a multi-level roster to a single any-of group.
export function approvalDraft(policy?: ApprovalPolicy): ApprovalDraft {
  const people = policy?.approvers ?? []
  const sequential = isSequential(policy)
  const levels = reviewLevels(policy).map((level) => ({
    mode: level.mode,
    people: level.approver_ids.map(
      (id) => people.find((person) => person.id === id) ?? { id, display_name: '' },
    ),
  }))
  return {
    mode: sequential ? 'sequential' : (policy?.approval_mode ?? 'project'),
    people: sequential ? [] : [...people],
    levels: levels.length ? levels : [emptyLevel(), emptyLevel()],
  }
}

export function approvalDraftIssue(draft: ApprovalDraft) {
  if (draft.mode === 'project') return ''
  if (draft.mode !== 'sequential')
    return draft.people.length ? '' : label('请选择至少一名审批人。|Choose at least one approver.')
  const groups = draft.levels
  if (groups.length < 2 || groups.length > 5)
    return label('请配置 2 至 5 级审批。|Configure 2 to 5 approval levels.')
  const empty = groups.findIndex((level) => !level.people.length)
  if (empty >= 0)
    return (
      levelLabel(empty + 1) + ' · ' + label('请选择至少一名审批人。|Choose at least one approver.')
    )
  const ids = groups.flatMap((level) => level.people.map((person) => person.id))
  if (ids.length > 20 || new Set(ids).size !== ids.length)
    return label(
      '每人只能参与一级审批，合计最多 20 人。|Choose up to 20 people, each in only one level.',
    )
  return ''
}

export function approvalFields(draft: ApprovalDraft) {
  if (draft.mode === 'sequential')
    return {
      approval_mode: draft.mode,
      approval_levels: draft.levels.map(({ mode, people }) => ({
        mode,
        approver_ids: people.map((person) => person.id),
      })),
    }
  return {
    approval_mode: draft.mode,
    approver_ids: draft.mode === 'project' ? [] : draft.people.map((person) => person.id),
  }
}
