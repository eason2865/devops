import { label } from './navigation'

type VoteRule = 'any' | 'all'
export type ApprovalMode = 'project' | VoteRule | 'sequential'

export interface Approver {
  id: string
  display_name: string
}

interface ApprovalLevel {
  mode: VoteRule
  approver_ids: string[]
}

export interface ApprovalPolicy {
  approval_mode?: ApprovalMode
  approvers?: Approver[]
  approval_levels?: ApprovalLevel[]
}

export interface Review {
  reviewed_by: string
  reviewed_at: string
  decision: 'approved' | 'rejected'
  note: string
}

type ApprovalRecord = ApprovalPolicy & { reviews?: Review[]; status?: string }

export function approvalLabel(mode: ApprovalMode = 'project') {
  return label(
    {
      project: '项目审批人 · 任一人|Any project approver',
      any: '指定或签 · 任一人|Any designated approver',
      all: '指定会签 · 全员通过|All designated approvers',
      sequential: '多级审批|Sequential approval',
    }[mode] ?? '审批设置不可用|Approval policy unavailable',
  )
}

export function levelLabel(number: number) {
  return label('第 ' + number + ' 级|Level ' + number)
}

export function approverName(person: Approver) {
  return person.display_name ? person.display_name + ' (#' + person.id + ')' : '#' + person.id
}

export function isSequential(policy?: ApprovalPolicy) {
  return policy?.approval_mode === 'sequential' || !!policy?.approval_levels?.length
}

// IDs are unique across levels. Use the frozen roster and votes, never the
// current environment or the order of names in the member directory.
export function reviewLevels(policy?: ApprovalRecord) {
  const levels = policy?.approval_levels
  if (
    policy?.approval_mode !== 'sequential' ||
    !Array.isArray(levels) ||
    levels.length < 2 ||
    levels.length > 5 ||
    levels.some(
      (level) =>
        !['any', 'all'].includes(level?.mode) ||
        !Array.isArray(level.approver_ids) ||
        !level.approver_ids.length,
    )
  )
    return []
  const ids = levels.flatMap((level) => level.approver_ids)
  const roster = new Set(policy.approvers?.map((person) => person.id))
  if (
    ids.length > 20 ||
    new Set(ids).size !== ids.length ||
    ids.length !== roster.size ||
    ids.some((id) => !roster.has(id))
  )
    return []
  const votes = new Map(policy.reviews?.map((review) => [review.reviewed_by, review.decision]))
  return levels.map((level) => {
    const approved = level.approver_ids.filter((id) => votes.get(id) === 'approved').length
    const required = level.mode === 'any' ? 1 : level.approver_ids.length
    const rejected = level.approver_ids.some((id) => votes.get(id) === 'rejected')
    return { ...level, approved, required, rejected, passed: !rejected && approved >= required }
  })
}

export function approvalProgress(item: ApprovalRecord) {
  if (isSequential(item)) {
    const levels = reviewLevels(item)
    if (!levels.length) return label('审批设置不可用|Approval policy unavailable')
    const active = levels.findIndex((level) => !level.passed)
    const current = active < 0 ? levels.length : active + 1
    return approvalLabel('sequential') + ' ' + current + '/' + levels.length
  }
  if (item.approval_mode !== 'all') return approvalLabel(item.approval_mode)
  const count = item.reviews?.filter((review) => review.decision === 'approved').length ?? 0
  return label('会签|Approvals') + ' ' + count + '/' + (item.approvers?.length ?? 0)
}

export function assigned(policy: ApprovalRecord, id: string) {
  if (isSequential(policy)) {
    const active = reviewLevels(policy).find((level) => !level.passed)
    return !!active && !active.rejected && active.approver_ids.includes(id)
  }
  return (
    !policy.approval_mode ||
    policy.approval_mode === 'project' ||
    (['any', 'all'].includes(policy.approval_mode) &&
      !!policy.approvers?.some((person) => person.id === id))
  )
}

// An applicant cannot supply any required vote, even as a platform administrator.
export function approvalBlock(policy: ApprovalPolicy | undefined, id: string) {
  if (isSequential(policy)) {
    const levels = reviewLevels(policy)
    if (!levels.length)
      return label(
        '多级审批配置不完整，请刷新或检查环境设置。|The approval levels are incomplete. Refresh or check the environment settings.',
      )
    const required = levels.findIndex(
      (level) =>
        level.approver_ids.includes(id) &&
        (level.mode === 'all' || level.approver_ids.length === 1),
    )
    if (required < 0) return ''
    return (
      levelLabel(required + 1) +
      ' · ' +
      label(
        '你是必签审批人，无法自审。请由其他人提交申请。|You are a required approver. Ask another user to submit this request.',
      )
    )
  }
  if (!policy?.approval_mode || policy.approval_mode === 'project') return ''
  if (!policy.approvers?.length || !['any', 'all'].includes(policy.approval_mode))
    return label(
      '没有可用的指定审批人，请检查环境审批设置。|No designated approvers available. Check environment settings.',
    )
  if (policy.approval_mode === 'all' && assigned(policy, id))
    return label(
      '你是必签审批人，无法自审。请由其他人提交申请。|You are a required approver. Ask another user to submit this request.',
    )
  if (policy.approvers.every((person) => person.id === id))
    return label(
      '你是唯一指定审批人，无法自审。请由其他人提交申请。|You are the only designated approver. Ask another user to submit this request.',
    )
  return ''
}
