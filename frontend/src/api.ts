import { t } from './i18n'
import type { RuntimeSources } from './repositorySources'
import { actionErrors } from './errorMessages'

export const roles = {
  get observer() {
    return t('shell.observer')
  },
  get maintainer() {
    return t('shell.maintainer')
  },
  get developer() {
    return t('shell.developer')
  },
  get tester() {
    return t('shell.tester')
  },
  get publisher() {
    return t('shell.publisher')
  },
  get approver() {
    return t('shell.approver')
  },
}

export type Role = 'admin' | keyof typeof roles | `custom_${string}`
export function roleLabel(code: Role, project: Project) {
  if (code === 'admin') return t('shell.admin')
  return project.role_names?.[code] ?? roles[code as keyof typeof roles] ?? code
}
export function permits(project: Project, code: string) {
  return project.permissions?.includes(code) === true
}
export interface Principal {
  id: string
  display_name: string
}
export function principalName(person: Principal) {
  return person.display_name ? person.display_name + ' (#' + person.id + ')' : '#' + person.id
}

export interface User extends Principal {
  is_admin: boolean
}
export interface Project {
  id: string
  explicit_member?: boolean
  settings_version: string
  builds_paused: boolean
  permissions: string[]
  role_names?: Record<string, string>
  slug: string
  name: string
  roles: Role[]
}
export interface Member {
  id: string
  principal_id: string
  display_name: string
  roles: Role[]
  version: string
}
export interface TaskOptions {
  inputs?: string[]
  min_coverage?: number
  source_alias?: string
  path?: string
  name: string
  timeout_seconds: number
  parameters: Record<string, string>
}
export interface SourceRevision {
  alias: string
  commit: string
}
export interface RunAccess {
  can_run?: boolean
  run_restricted?: boolean
}
export interface BuildOptions extends RunAccess {
  independent?: boolean
  templates: { name: string; ref: string }[]
  sources: { name: string; ref: string; sha: string; extra_sources?: SourceRevision[] }[]
}
export interface Run {
  runtime_sources?: RuntimeSources
  snapshot_unavailable?: boolean
  branches?: string[][][]
  extra_sources?: SourceRevision[]
  task_options?: Record<string, TaskOptions>
  pipeline_id?: string
  pipeline_name?: string
  groups?: string[][]
  group_names?: string[]
  bundle_status?: 'retained' | 'pending' | 'purged'
  stages?: string[]
  pipeline_version?: string
  variables_version?: string
  stage_status?: Record<string, string>
  id: string
  status: 'pending' | 'running' | 'succeeded' | 'failed' | 'canceled'
  rerun_of: string
  can_cancel: boolean
  can_rerun: boolean
  template_ref: string
  source_ref: string
  sha: string
  artifact_digest: string
  reason: string
  created_at: string
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
    readonly requestId?: string,
  ) {
    super(message)
  }
}

export function explain(err: unknown) {
  if (err instanceof ApiError) {
    const message =
      err.code && Object.hasOwn(actionErrors, err.code) ? actionErrors[err.code] : err.message
    return message + (err.requestId ? '（请求编号 ' + err.requestId + '）' : '')
  }
  if (isRecord(err) && err.name === 'AbortError') return ''
  if (isRecord(err) && err.name === 'TimeoutError') return '请求超时，请稍后重试。'
  return '网络连接失败，请确认服务可用后重试。'
}

let session = new AbortController()
let clock: { at: number; received: number } | undefined

// Use the response date for scheduling reads. Only the API decides if a deadline has passed.
export function serverTime() {
  return clock ? clock.at + (performance.now() - clock.received) : Date.now()
}

// Invalidate reads, pending writes and their response handlers together when the cookie changes.
export function resetSession() {
  const previous = session
  session = new AbortController()
  clock = undefined
  previous.abort()
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function fallback(status: number) {
  switch (status) {
    case 401:
      return '登录已失效，请重新登录。'
    case 403:
      return '当前账号没有操作权限。'
    case 404:
      return '请求的资源不存在或不可见。'
    case 409:
    case 412:
      return '数据已变化，请刷新后重新确认。'
    case 429:
      return '请求过于频繁，请稍后再试。'
    case 502:
    case 503:
    case 504:
      return '服务暂不可用，请稍后重试。'
    default:
      return '请求失败，请检查服务状态。'
  }
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const signals = [session.signal, AbortSignal.timeout(15000)]
  if (init.signal) signals.push(init.signal)
  const signal = AbortSignal.any(signals)
  signal.throwIfAborted()
  const response = await fetch('/api' + path, {
    ...init,
    cache: 'no-store',
    credentials: 'same-origin',
    redirect: 'error',
    signal,
  })
  signal.throwIfAborted()
  const at = Date.parse(response.headers.get('Date') || '')
  if (Number.isFinite(at)) clock = { at, received: performance.now() }
  if (response.status === 204) return undefined as T
  if (response.ok && response.headers.get('Content-Type')?.split(';')[0] === 'application/zip') {
    const file = await response.blob()
    signal.throwIfAborted()
    return file as T
  }
  const payload: unknown = await response.json().catch(() => null)
  // A response may arrive just before session rotation and finish decoding afterwards.
  signal.throwIfAborted()
  const requestId =
    isRecord(payload) && typeof payload.request_id === 'string'
      ? payload.request_id
      : response.headers.get('X-Request-ID') || undefined
  if (!response.ok) {
    if (
      response.status === 401 ||
      ((response.status === 403 || response.status === 404) && /^\/projects\/\d+\//.test(path))
    ) {
      window.dispatchEvent(new CustomEvent('access-change', { detail: response.status }))
    }
    const issue = isRecord(payload) && isRecord(payload.error) ? payload.error : {}
    throw new ApiError(
      response.status,
      typeof issue.message === 'string' && issue.message.trim()
        ? issue.message
        : fallback(response.status),
      typeof issue.code === 'string' ? issue.code : undefined,
      requestId,
    )
  }
  if (!isRecord(payload) || !Object.hasOwn(payload, 'data')) {
    throw new ApiError(
      response.status,
      '服务响应格式异常，请检查接口地址。',
      'invalid_response',
      requestId,
    )
  }
  return payload.data as T
}

export interface Page<T> {
  items: T[]
  next_cursor: string
}

export async function page<T>(path: string, cursor = '', signal?: AbortSignal): Promise<Page<T>> {
  const next = cursor ? (path.includes('?') ? '&' : '?') + new URLSearchParams({ cursor }) : ''
  const data = await request<Page<T> | T[]>(path + next, { signal })
  if (Array.isArray(data)) return { items: data, next_cursor: '' }
  if (
    !isRecord(data) ||
    !Array.isArray(data.items) ||
    (data.next_cursor != null && typeof data.next_cursor !== 'string')
  ) {
    throw new ApiError(200, '列表响应格式异常，请检查接口地址。', 'invalid_response')
  }
  return { ...data, next_cursor: data.next_cursor || '' }
}

// randomUUID may be unavailable in embedded browsers or on a local test network.
export function requestKey() {
  return (
    crypto.randomUUID?.() ??
    Array.from(crypto.getRandomValues(new Uint8Array(16)), (n) =>
      n.toString(16).padStart(2, '0'),
    ).join('')
  )
}

// Keep one key per unresolved form submission so a lost response can be retried safely.
export function mutation() {
  let previous = ''
  let key = ''
  let owner = session
  return async function submit<T>(path: string, data?: unknown, method = 'POST', version?: string) {
    const body = JSON.stringify(data)
    const signature = JSON.stringify([method, path, version, body])
    if (owner !== session || signature !== previous) {
      owner = session
      key = requestKey()
      previous = signature
    }
    const headers: Record<string, string> = {
      'Idempotency-Key': key,
      'X-Requested-With': 'fetch',
    }
    if (body) headers['Content-Type'] = 'application/json'
    if (version !== undefined) headers['If-Match'] = '"' + version + '"'
    try {
      const result = await request<T>(path, { method, body, headers })
      previous = ''
      return result
    } catch (error) {
      if (
        error instanceof ApiError &&
        error.status >= 400 &&
        error.status < 500 &&
        ![408, 429].includes(error.status)
      )
        previous = ''
      throw error
    }
  }
}
