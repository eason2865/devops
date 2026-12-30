import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { serverTime } from './api'
import { label } from './navigation'

export interface WindowBounds {
  deploy_from?: string
  deploy_until?: string
}

const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone
const maxSpan = 720 * 60 * 60 * 1000

function utc(ms: number) {
  return new Date(ms).toISOString().slice(0, 19) + 'Z'
}

export function localWindowTime(ms: number) {
  return utc(ms - new Date(ms).getTimezoneOffset() * 60_000).slice(0, 19)
}

// A datetime-local control omits :00. Round-trip through the browser's time
// zone so e.g. a skipped hour is not silently shifted forward on submission.
function instant(value: string) {
  const ms = Date.parse(value)
  return Number.isFinite(ms) &&
    localWindowTime(ms) === (value.length === 16 ? value + ':00' : value)
    ? ms
    : NaN
}

export function utcOffset(value: string) {
  const minutes = new Date(value).getTimezoneOffset()
  if (!Number.isFinite(minutes)) return ''
  const two = (n: number) => String(n).padStart(2, '0')
  const hhmm = two(Math.floor(Math.abs(minutes) / 60)) + ':' + two(Math.abs(minutes) % 60)
  return 'UTC' + (minutes > 0 ? '-' : '+') + hhmm
}

export function windowPhase(item: WindowBounds, now: number) {
  const { deploy_from: from, deploy_until: until } = item
  if (from === undefined && until === undefined) return 'unrestricted'
  const start = Date.parse(from ?? '')
  const end = Date.parse(until ?? '')
  if (!(start < end) || end - start > maxSpan || from !== utc(start) || until !== utc(end))
    return 'invalid'
  return now < start ? 'upcoming' : now < end ? 'open' : 'closed'
}

export function admissionIssue(item: WindowBounds, now: number) {
  switch (windowPhase(item, now)) {
    case 'upcoming':
      return label('请在窗口开启后领取制品。|Wait for the window to open before downloading.')
    case 'closed':
      return label('部署窗口已结束，请重新申请发布。|The window has closed. Submit a new request.')
    case 'invalid':
      return label('部署窗口信息异常，请刷新申请。|Invalid window. Refresh the request.')
    default:
      return ''
  }
}

export function useDeploymentWindow(rows: () => WindowBounds[]) {
  const enabled = ref(false)
  const from = ref('')
  const until = ref('')
  const now = ref(serverTime())
  const zone = ref(browserZone())
  const changedZone = ref(false)
  const start = computed(() => instant(from.value))
  const end = computed(() => instant(until.value))

  watch(enabled, (active) => {
    const time = serverTime()
    zone.value = browserZone()
    changedZone.value = false
    from.value = active ? localWindowTime(time) : ''
    until.value = active ? localWindowTime(time + 3_600_000) : ''
  })
  const issue = computed(() => {
    if (!enabled.value) return ''
    if (changedZone.value)
      return label(
        '本地时区已变更，请取消勾选后重新设置窗口。|Your time zone changed. Clear the checkbox and set the window again.',
      )
    if (!Number.isFinite(start.value) || !Number.isFinite(end.value))
      return label('请填写有效的本地起止时间。|Enter valid local start and end times.')
    if (start.value >= end.value)
      return label('开始时间须早于结束时间。|Start must be earlier than end.')
    if (start.value < now.value - maxSpan)
      return label('开始时间不能早于提交前 30 天。|Start cannot be more than 30 days ago.')
    if (end.value < now.value + 60_000 || end.value > now.value + maxSpan)
      return label(
        '结束时间须在提交后 1 分钟至 30 天内。|End must be 1 minute to 30 days after submission.',
      )
    if (end.value - start.value > maxSpan)
      return label('窗口最长为 30 天（720 小时）。|The window cannot exceed 30 days (720 hours).')
    return ''
  })
  const fields = computed(() =>
    enabled.value && !issue.value
      ? { deploy_from: utc(start.value), deploy_until: utc(end.value) }
      : {},
  )

  // Only the next transition matters. Updating a clock must not refetch the
  // list, change the current page or interrupt a review or withdrawal.
  let timer: number | undefined
  function sync() {
    window.clearTimeout(timer)
    const currentZone = browserZone()
    if (enabled.value && currentZone !== zone.value) changedZone.value = true
    zone.value = currentZone
    const time = serverTime()
    now.value = time
    const edges = rows().flatMap((row) => [
      Date.parse(row.deploy_from ?? ''),
      Date.parse(row.deploy_until ?? ''),
    ])
    if (enabled.value)
      edges.push(
        start.value + maxSpan + 1,
        end.value - 60_000 + 1,
        end.value - maxSpan,
        time + 60_000,
      )
    const next = Math.min(...edges.filter((edge) => edge > time))
    if (Number.isFinite(next))
      timer = window.setTimeout(sync, Math.min(2_147_483_647, Math.ceil(next - time)))
  }
  watch([rows, enabled, start, end], sync, { immediate: true })
  document.addEventListener('visibilitychange', sync)
  window.addEventListener('focus', sync)
  onBeforeUnmount(() => {
    window.clearTimeout(timer)
    document.removeEventListener('visibilitychange', sync)
    window.removeEventListener('focus', sync)
  })
  return { enabled, from, until, now, zone, issue, fields, sync }
}
