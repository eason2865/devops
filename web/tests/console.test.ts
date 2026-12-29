// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { mutation, page, type Project, type Role } from '../src/api'
import TokenLogin from '../src/TokenLogin.vue'
import Members from '../src/Members.vue'
import Builds from '../src/Builds.vue'
import Projects from '../src/Projects.vue'

// jsdom does not implement native dialog visibility.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true
}
HTMLDialogElement.prototype.close = function () {
  this.open = false
}
const me = { id: '1', display_name: '陈', is_admin: false }
const project = (role: Role): Project => ({
  id: '17',
  slug: 'demo',
  name: '演示项目',
  roles: [role],
})
const ok = (data: unknown) => Response.json({ data, request_id: 'req' })
const self = { principal_id: '1', id: '4', display_name: '陈', roles: ['maintainer'], version: '1' }
const member = {
  principal_id: '2',
  id: '5',
  display_name: '刘',
  roles: ['observer'],
  version: '9007199254740993',
}
const members = () => ok({ items: [self, member] })
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

it('does not expose creation to non-admin users without projects', () => {
  const wrapper = mount(Projects, { props: { me, projects: [], more: false, previous: false } })
  expect(wrapper.text()).toContain('联系项目维护者')
  expect(wrapper.text()).not.toContain('新建项目')
  wrapper.unmount()
})
it('fetches only one page and escapes cursor values', async () => {
  const fetch = vi.fn().mockResolvedValue(ok({ items: [member], next_cursor: '2' }))
  vi.stubGlobal('fetch', fetch)
  expect((await page('/projects', '1+2')).next_cursor).toBe('2')
  expect(fetch).toHaveBeenCalledTimes(1)
  expect(fetch.mock.calls[0][0]).toBe('/api/projects?cursor=1%2B2')
})
it('retries a lost response with the same key and uses a new key after success', async () => {
  const fetch = vi
    .fn()
    .mockRejectedValueOnce(new TypeError())
    .mockImplementation(() => ok({}))
  vi.stubGlobal('fetch', fetch)
  const submit = mutation()
  await expect(submit('/projects', {})).rejects.toThrow()
  await submit('/projects', {})
  await submit('/projects', {})
  const keys = fetch.mock.calls.map((c) => c[1].headers['Idempotency-Key'])
  expect(keys[0]).toBeTruthy()
  expect(keys[0]).toBe(keys[1])
  expect(keys[1]).not.toBe(keys[2])
})
it('protects own membership and refreshes on stale edits', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(members())
    .mockResolvedValueOnce(Response.json({ error: { message: '版本已更新' } }, { status: 412 }))
    .mockResolvedValueOnce(members())
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(Members, {
    attachTo: document.body,
    props: { project: project('maintainer'), me },
  })
  await flushPromises()
  expect(wrapper.text()).toContain('不能修改本人权限')
  await wrapper.get('[aria-label="修改刘的角色"]').trigger('click')
  await wrapper.get('input[value=developer]').setValue(true)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const init = fetch.mock.calls[1][1]
  expect(init.headers['If-Match']).toBe('"9007199254740993"')
  expect(init.headers['X-Requested-With']).toBe('fetch')
  expect(JSON.parse(init.body).roles).toEqual(['observer', 'developer'])
  expect(wrapper.text()).toContain('版本已更新')
  expect(fetch).toHaveBeenCalledTimes(3)
  wrapper.unmount()
})
it('removes only after confirmation and uses the exact version', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(members())
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(ok({ items: [self] }))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(Members, {
    attachTo: document.body,
    props: { project: project('maintainer'), me },
  })
  await flushPromises()
  await wrapper.get('[aria-label="移除刘"]').trigger('click')
  expect(fetch).toHaveBeenCalledTimes(1)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(fetch.mock.calls[1][1]).toMatchObject({
    method: 'DELETE',
    headers: { 'If-Match': '"9007199254740993"' },
  })
  expect(wrapper.text()).not.toContain('刘')
  wrapper.unmount()
})
it.each(['developer', 'tester', 'publisher', 'observer', 'maintainer', 'approver'] as Role[])(
  'separates build and download rights for %s',
  async (role) => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          ok({ items: [{ id: '9', status: 'succeeded', artifact_digest: 'sha256:a' }] }),
        ),
    )
    const wrapper = mount(Builds, { props: { project: project(role) } })
    await flushPromises()
    expect(wrapper.text().includes('运行构建')).toBe(role === 'developer')
    expect(wrapper.find('a[download]').exists()).toBe(
      ['developer', 'tester', 'publisher'].includes(role),
    )
    wrapper.unmount()
  },
)
it('creates a project only after choosing another account', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(ok({ items: [me, { id: '2', display_name: '刘' }] }))
    .mockResolvedValueOnce(ok(project('observer')))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(Projects, {
    attachTo: document.body,
    props: { me: { ...me, is_admin: true }, projects: [], previous: false, more: false },
  })
  await wrapper.get('.primary').trigger('click')
  await wrapper.get('input[maxlength="100"]').setValue('演示')
  await wrapper.get('input[maxlength="63"]').setValue('demo')
  await wrapper.get('input[type=search]').setValue('刘')
  await vi.waitFor(() => expect(wrapper.findAll('[type=radio]')).toHaveLength(1))
  await wrapper.get('[type=radio]').setValue()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({
    name: '演示',
    slug: 'demo',
    maintainer_id: '2',
  })
  expect(wrapper.text()).toContain('项目仅对加入的成员可见')
  wrapper.unmount()
})

it('builds from server-supplied template and source references', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(ok({ items: [] }))
    .mockResolvedValueOnce(
      ok({
        templates: [{ ref: 't', name: '测试' }],
        sources: [{ ref: 's', name: '示例', sha: 'abcd' }],
      }),
    )
    .mockResolvedValueOnce(ok({}))
    .mockResolvedValueOnce(ok({ items: [] }))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(Builds, {
    attachTo: document.body,
    props: { project: project('developer') },
  })
  await flushPromises()
  await wrapper.get('.primary').trigger('click')
  await flushPromises()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(fetch.mock.calls[2][0]).toBe('/api/projects/17/runs')
  expect(JSON.parse(fetch.mock.calls[2][1].body)).toEqual({ source_ref: 's', template_ref: 't' })
  wrapper.unmount()
})

const originalRun = { id: '43', status: 'succeeded', can_cancel: false, can_rerun: true }
const queuedRun = {
  id: '44',
  status: 'pending',
  can_cancel: true,
  can_rerun: false,
  rerun_of: '43',
}
const canceledRun = { ...queuedRun, status: 'canceled', can_cancel: false, can_rerun: true }

it.each([
  ['rerun', originalRun, queuedRun, '重跑构建', '重跑自 #43'],
  ['cancel', queuedRun, canceledRun, '取消构建', '已取消'],
] as const)(
  'submits %s with a trimmed reason and shows the refreshed state',
  async (kind, initial, updated, label, after) => {
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(ok({ items: [initial] }))
      .mockResolvedValueOnce(ok(updated))
      .mockResolvedValueOnce(ok({ items: [updated] }))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mount(Builds, {
      attachTo: document.body,
      props: { project: project('developer') },
    })
    await flushPromises()
    const button = wrapper.get('details button')
    expect(button.text()).toBe(label)
    await button.trigger('click')
    const input = wrapper.get('input[name=reason]')
    for (const text of ['   ', '字'.repeat(501)]) {
      await input.setValue(text)
      await wrapper.get('form').trigger('submit')
      expect(fetch).toHaveBeenCalledTimes(1)
    }
    await input.setValue('  校验构建  ')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(fetch.mock.calls[1][0]).toBe('/api/projects/17/runs/' + initial.id + '/' + kind)
    expect(fetch.mock.calls[1][1]).toMatchObject({
      method: 'POST',
      body: JSON.stringify({ reason: '校验构建' }),
    })
    expect(wrapper.get('summary').text()).toContain(after)
    expect(wrapper.find('dialog').exists()).toBe(false)
    wrapper.unmount()
  },
)

it('respects per-run permissions even for developers', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn().mockResolvedValueOnce(ok({ items: [{ ...queuedRun, can_cancel: false }] })),
  )
  const wrapper = mount(Builds, { props: { project: project('developer') } })
  await flushPromises()
  expect(wrapper.find('details button').exists()).toBe(false)
  wrapper.unmount()
})
it('disables a stale cancellation when the run finishes first', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(ok({ items: [queuedRun] }))
    .mockResolvedValueOnce(Response.json({ error: { message: '构建已结束' } }, { status: 409 }))
    .mockResolvedValueOnce(
      ok({ items: [{ ...queuedRun, status: 'succeeded', can_cancel: false }] }),
    )
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(Builds, {
    attachTo: document.body,
    props: { project: project('developer') },
  })
  await flushPromises()
  await wrapper.get('details button').trigger('click')
  await wrapper.get('[name=reason]').setValue('停止')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(wrapper.get('[role=alert]').text()).toContain('构建已结束')
  expect(wrapper.get('summary').text()).toContain('成功')
  expect(wrapper.get('dialog button.destructive').attributes('disabled')).toBeDefined()
  wrapper.unmount()
})

it('exchanges a token for a cookie without retaining the input', async () => {
  const fetch = vi.fn().mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(TokenLogin)
  const input = wrapper.get<HTMLInputElement>('[name=token]')
  expect(input.attributes('type')).toBe('password')
  await input.setValue('  local-token  ')
  await wrapper.get('form').trigger('submit')
  expect(input.element.value).toBe('')
  await flushPromises()
  expect(fetch.mock.calls[0][0]).toBe('/api/auth/login')
  expect(fetch.mock.calls[0][1]).toMatchObject({
    method: 'POST',
    headers: { 'X-Requested-With': 'fetch' },
    body: JSON.stringify({ token: 'local-token' }),
  })
  expect(wrapper.emitted('authenticated')).toHaveLength(1)
  wrapper.unmount()
})

it('rejects empty tokens and never displays server-echoed input', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ error: { message: 'local-token' } }, { status: 401 }))
  vi.stubGlobal('fetch', fetch)
  const wrapper = mount(TokenLogin)
  const input = wrapper.get<HTMLInputElement>('[name=token]')
  await input.setValue('   ')
  await wrapper.get('form').trigger('submit')
  expect(fetch).not.toHaveBeenCalled()
  await input.setValue('local-token')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(wrapper.get('[role=alert]').text()).toContain('令牌无效')
  expect(input.element.value).toBe('')
  expect(wrapper.html()).not.toContain('local-token')
  expect(wrapper.emitted('authenticated')).toBeUndefined()
  wrapper.unmount()
})
