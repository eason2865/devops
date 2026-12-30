import { label } from './navigation'

export type ApprovalMode = 'project' | 'any' | 'all'

export interface Approver {
  id: string
  display_name: string
}

export interface ApprovalPolicy {
  approval_mode?: ApprovalMode
  approvers?: Approver[]
}

export interface Review {
  reviewed_by: string
  reviewed_at: string
  decision: 'approved' | 'rejected'
  note: string
}

export function approvalLabel(mode: ApprovalMode = 'project') {
  return label(
    {
      project: '项目审批人 · 任一人|Any project approver',
      any: '指定或签 · 任一人|Any designated approver',
      all: '指定会签 · 全员通过|All designated approvers',
    }[mode],
  )
}

export function approvalProgress(item: ApprovalPolicy & { reviews?: Review[] }) {
  if (item.approval_mode !== 'all') return approvalLabel(item.approval_mode)
  const count = item.reviews?.filter((review) => review.decision === 'approved').length ?? 0
  return label('会签|Approvals') + ' ' + count + '/' + (item.approvers?.length ?? 0)
}

export function approverName(person: Approver) {
  return person.display_name ? person.display_name + ' (#' + person.id + ')' : '#' + person.id
}

export function assigned(policy: ApprovalPolicy, id: string) {
  return (
    !policy.approval_mode ||
    policy.approval_mode === 'project' ||
    !!policy.approvers?.some((person) => person.id === id)
  )
}

// An applicant cannot supply any required vote, even as a platform administrator.
export function approvalBlock(policy: ApprovalPolicy | undefined, id: string) {
  if (!policy?.approval_mode || policy.approval_mode === 'project') return ''
  if (!policy.approvers?.length)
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
