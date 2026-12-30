import type { WindowBounds } from './deploymentWindow'
import { label } from './navigation'

export interface ServiceDraft {
  cdName: string
  environmentName: string
  input: WindowBounds & {
    cd_id: string
    cd_version: string
    environment_id: string
    environment_version: string
    target: 'staging' | 'production'
    run_id?: string
    permit_id?: string
    image?: string
    approval_timeout_minutes?: number
    reason: string
  }
}

export interface PlanItem {
  release_id: string
  cd_id: string
  cd_name: string
  environment_id: string
  environment_name: string
  target: 'staging' | 'production'
  wave: number
  approval: string
  state: string
  run_id?: string
  image?: string
}

export interface ReleasePlan {
  id: string
  name: string
  created_by: string
  created_at: string
  status: string
  items: PlanItem[]
}

const states: Record<string, string> = {
  pending: '待审批|Pending approval',
  approved: '已批准|Approved',
  rejected: '已驳回|Rejected',
  withdrawn: '已撤回|Withdrawn',
  expired: '已过期|Expired',
  waiting: '等待放行|Waiting',
  ready: '已放行|Ready',
  running: '发布中|In progress',
  started: '已开始|Started',
  succeeded: '已成功|Succeeded',
  failed: '失败|Failed',
  rolled_back: '已回退|Rolled back',
  superseded: '已被替代|Superseded',
  blocked: '已阻断|Blocked',
}
export function planState(state: string) {
  return label(states[state] || state)
}
export function waveTitle(wave: number) {
  return label('第 ' + wave + ' 批|Wave ' + wave)
}
export function wavesOf<T extends { wave: number }>(items: T[]) {
  const waves: T[][] = []
  for (const item of items) (waves[item.wave - 1] ??= []).push(item)
  return waves.filter(Boolean)
}
export function planGuide(plan: ReleasePlan) {
  if (plan.items.some((item) => ['withdrawn', 'expired', 'rejected'].includes(item.approval)))
    return label(
      '已有申请撤回、过期或驳回。请由申请人撤回剩余待审项，再新建计划。|A request was withdrawn, expired or rejected. Have the requester withdraw remaining pending requests, then create a new plan.',
    )
  if (plan.items.some((item) => item.state === 'superseded'))
    return label(
      '此环境或前序批次已有新部署。旧部署结果不再有效，请核对目标版本并重新申请发布。|A newer deployment replaced this destination or an earlier wave. Check the current version and submit a new request.',
    )
  if (plan.items.some((item) => item.state === 'failed' && item.target === 'production'))
    return label(
      '生产部署失败，需重新申请发布。|Production deployment failed. Submit a new release request.',
    )
  if (plan.items.some((item) => item.state === 'failed' && item.target === 'staging'))
    return label(
      '预发布失败，请核对部署记录和环境后重试。|Staging failed. Check deployments and the environment, then retry.',
    )
  if (plan.status === 'blocked')
    return label(
      '请检查已阻断的申请与部署记录，必要时重新申请。|Check blocked requests and deployment records. Submit new requests if needed.',
    )
  if (plan.status === 'pending')
    return label(
      '逐项审核，全部批准后才会放行首批。|Review each request. All must be approved to unlock the first wave.',
    )
  if (plan.status === 'succeeded')
    return label('所有批次均已部署成功。|All waves were deployed successfully.')
  return label(
    '已放行的服务仍须满足部署窗口和权限要求。手动执行同批服务，全部成功后再开始下一批。|Deploy ready services manually within their windows and permissions. The next wave opens once all succeed.',
  )
}
