export const roles = {
  observer: '观察者',
  maintainer: '维护者',
  developer: '开发者',
  tester: '测试人员',
  publisher: '发布者',
  approver: '审批人',
}

export type Role = keyof typeof roles
export interface Principal {
  id: string
  display_name: string
}
export interface User extends Principal {
  is_admin: boolean
}
export interface Project {
  id: string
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
export interface Run {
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
  if (err instanceof ApiError)
    return err.message + (err.requestId ? '（请求编号 ' + err.requestId + '）' : '')
  return '网络连接失败，请确认服务可用后重试。'
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const timeout = AbortSignal.timeout(15000)
  const signal = init.signal ? AbortSignal.any([init.signal, timeout]) : timeout
  const response = await fetch('/api' + path, { cache: 'no-store', ...init, signal })
  if (response.status === 204) return undefined as T
  const payload = await response.json().catch(() => null)
  if (!response.ok || !payload) {
    if (
      response.status === 401 ||
      ((response.status === 403 || response.status === 404) && /^\/projects\/\d+\//.test(path))
    ) {
      window.dispatchEvent(new CustomEvent('access-change', { detail: response.status }))
    }
    throw new ApiError(
      response.status,
      payload?.error?.message || '请求失败，请检查服务状态。',
      payload?.error?.code,
      payload?.request_id,
    )
  }
  return payload.data
}

export interface Page<T> {
  items: T[]
  next_cursor: string
}

export async function page<T>(path: string, cursor = '', signal?: AbortSignal): Promise<Page<T>> {
  const next = cursor ? (path.includes('?') ? '&' : '?') + new URLSearchParams({ cursor }) : ''
  const data = await request<Page<T> | T[]>(path + next, { signal })
  if (Array.isArray(data)) return { items: data, next_cursor: '' }
  return { items: data.items ?? [], next_cursor: data.next_cursor || '' }
}

// Keep one key per unresolved form submission so a lost response can be retried safely.
export function mutation() {
  let previous = ''
  let key = ''
  return async function submit<T>(path: string, data?: unknown, method = 'POST', version?: string) {
    const body = JSON.stringify(data)
    const signature = JSON.stringify([method, path, version, body])
    if (signature !== previous) {
      key = crypto.randomUUID()
      previous = signature
    }
    const headers: Record<string, string> = { 'Idempotency-Key': key, 'X-Requested-With': 'fetch' }
    if (body) headers['Content-Type'] = 'application/json'
    if (version !== undefined) headers['If-Match'] = '"' + version + '"'
    try {
      const result = await request<T>(path, { method, body, headers })
      previous = ''
      return result
    } catch (error) {
      if (error instanceof ApiError && error.status < 500 && error.status !== 429) previous = ''
      throw error
    }
  }
}
