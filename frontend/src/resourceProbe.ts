import { onBeforeUnmount } from 'vue'
import { label } from './navigation'

export const probeLabels = {
  ok: '正常|Healthy',
  degraded: '节点异常|Degraded',
  failed: '探测失败|Failed',
  stale: '已过期|Stale',
  unreported: '连接未探测|Not probed',
  disabled: '已停止探测|Inactive',
}

export interface ProbeSummary {
  status: 'ok' | 'degraded' | 'failed' | 'stale'
  observed_at: string
  server_time: string
  expires_at: string
  reporter_id: string
  error?: string
  node_count?: number
  ready_count?: number
}

export interface ProbeResource {
  id: string
  api_server?: string
  ca_sha256?: string
  kind: 'kubernetes' | 'vm'
  address: string
  version: string
  enabled: boolean
  probe?: ProbeSummary
}

export const probeState = (row: ProbeResource) =>
  !row.enabled ? 'disabled' : (row.probe?.status ?? 'unreported')

export const probeText = (row: ProbeResource) => label(probeLabels[probeState(row)])

export function useProbeExpiry() {
  // Use the server's clock, even when the browser clock is ahead or behind.
  const timers = new Map<string, number>()
  function updateProbe(row: ProbeResource, report?: ProbeSummary) {
    window.clearTimeout(timers.get(row.id))
    row.probe = report
    if (!row.enabled || !report || report.status === 'stale') return
    const remaining = Date.parse(report.expires_at) - Date.parse(report.server_time)
    function expire() {
      if (row.probe) row.probe.status = 'stale'
    }
    if (!(remaining > 0)) expire()
    else timers.set(row.id, window.setTimeout(expire, remaining))
  }
  onBeforeUnmount(() => timers.forEach((timer) => window.clearTimeout(timer)))
  return updateProbe
}
