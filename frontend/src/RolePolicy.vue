<script setup lang="ts">
import { useLocalPages } from './useLocalPages'
import ListPager from './ListPager.vue'

import { computed, onBeforeUnmount, onBeforeMount, ref } from 'vue'
import { Check, Copy, Eye, KeyRound, Pencil, Plus, RefreshCw, Search } from '@lucide/vue'
import { ApiError, explain, mutation, request, roles, type User } from './api'
import { displayName, translateError } from './i18n'
import { label } from './navigation'
import Modal from './Modal.vue'
import AccountCredential from './AccountCredential.vue'
import AccessRules from './AccessRules.vue'
import AdminList from './AdminList.vue'
import CellText from './CellText.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ tool: string }>()
interface Account extends User {
  active: boolean
  managed: boolean
}
interface Role {
  code: string
  name: string
  builtin: boolean
  permissions: string[]
  version: string
}
interface Policy {
  dependencies: Record<string, string[]>
  users: Account[]
  roles: Role[]
  permissions: string[]
}
interface Rule {
  title: string
}
const rules: Record<string, Rule> = {
  'project.manage': {
    title:
      '管理项目设置、CI 运行和编辑名单、Git 仓库与触发器、变量、集群、主机和环境|Manage project settings, CI run and edit lists, Git repositories and triggers, variables, clusters, hosts and environments',
  },
  'members.view': { title: '查看项目成员|View project members' },
  'members.manage': {
    title: '管理成员并分配角色|Manage members and assign roles',
  },
  'pipeline.view': {
    title:
      '查看流水线、执行日志、仓库和项目变量|View pipelines, run logs, repositories and project variables',
  },
  'pipeline.edit': {
    title:
      '新建或复制 CI，按编辑名单修改和归档 CI，配合发布查看权限管理 CD 流水线|Create or copy CI pipelines. Edit and archive them subject to their edit lists. Manage CD pipelines with release viewing access.',
  },
  'pipeline.run': { title: '运行构建|Start builds' },
  'pipeline.cancel': { title: '取消本人发起的构建|Cancel own builds' },
  'pipeline.rerun': { title: '重新运行构建|Rerun builds' },
  'artifact.download': { title: '下载构建制品|Download build artifacts' },
  'checks.view': { title: '查看复检记录和报告|View checks and reports' },
  'checks.run': {
    title: '发起制品复检|Run artifact checks',
  },
  'release.view': {
    title: '查看发布申请、计划和审批记录|View release requests, plans and reviews',
  },
  'release.create': {
    title:
      '提交发布申请和计划、撤回本人的待审申请|Submit release requests and plans and withdraw your own pending requests',
  },
  'release.approve': {
    title: '审批他人的发布申请|Review releases submitted by others',
  },
  'release.download': {
    title: '领取已批准的预发布制品|Fetch approved staging artifacts',
  },
  'deployments.view': { title: '查看部署记录|View deployment history' },
  'deployments.report': {
    title: '占用生产发布申请并上报部署结果|Reserve production releases and report deployments',
  },
  'monitor.view': {
    title: '查看交付统计、构建队列和服务状态|View delivery metrics, build queue and service health',
  },
  'announcement.manage': { title: '管理项目公告|Manage project announcements' },
}
const areas: Record<string, string> = {
  project: '项目设置|Project settings',
  members: '成员管理|Members',
  pipeline: '流水线|Pipelines',
  artifact: '构建制品|Build artifacts',
  checks: '流水线 · 质量报告|Pipelines · Quality reports',
  release: '发布与审批|Releases and approvals',
  deployments: '部署记录|Deployments',
  monitor: '项目管理 · 概览|Projects · Overview',
  announcement: '公告|Announcements',
}
const titles: Record<string, string> = {
  users: '用户管理|Users',
  roles: '项目角色|Project roles',
  permissions: '权限点|Permissions',
}
const policy = ref<Policy>()
const loading = ref(false),
  busy = ref(false)
const error = ref(''),
  notice = ref(''),
  formError = ref('')
const query = ref('')
const account = ref<Account>()
const credential = ref<{ user?: Account }>()
function refreshUsers() {
  query.value = ''
  notice.value = ''
  void load()
}
const edited = ref<Role>()
const mode = ref<'copy' | 'edit' | 'create' | 'view' | 'account'>()
const name = ref('')
const selected = ref<string[]>([])
const controller = new AbortController()
const { signal } = controller
const submit = mutation()
function title(code: string) {
  return rules[code] ? label(rules[code].title) : code
}
function roleName(role: Role) {
  if (role.code === 'admin') return label('平台管理员|Platform admin')
  return role.builtin && Object.hasOwn(roles, role.code)
    ? roles[role.code as keyof typeof roles]
    : role.name
}
function prerequisites(code: string): string[] {
  const found = new Set<string>()
  function visit(current: string) {
    for (const dep of policy.value?.dependencies?.[current] ?? []) {
      if (dep === code || found.has(dep)) continue
      found.add(dep)
      visit(dep)
    }
  }
  visit(code)
  return [...found]
}
function scopeName(code: string) {
  const key = code.split('.')[0]
  return label(areas[key] || key)
}
function matches(...texts: string[]) {
  return texts.join(' ').toLowerCase().includes(query.value.trim().toLowerCase())
}
const visibleUsers = computed(
  () =>
    policy.value?.users.filter((u) => matches(displayName(u.display_name), u.display_name, u.id)) ||
    [],
)
const visibleRoles = computed(
  () => policy.value?.roles.filter((r) => matches(roleName(r), r.code)) || [],
)
const visibleRules = computed(
  () =>
    policy.value?.permissions.filter((code) => matches(title(code), code, scopeName(code))) || [],
)
const {
  pageRows: pageUsers,
  pageNumber: currentUsers,
  pageCount: countUsers,
} = useLocalPages(() => visibleUsers.value, [query, () => props.tool])
const {
  pageRows: pageRoles,
  pageNumber: currentRoles,
  pageCount: countRoles,
} = useLocalPages(() => visibleRoles.value, [query, () => props.tool])
const {
  pageRows: pageRules,
  pageNumber: currentRules,
  pageCount: countRules,
} = useLocalPages(() => visibleRules.value, [query, () => props.tool])
const empty = computed(() =>
  props.tool === 'users'
    ? !visibleUsers.value.length
    : props.tool === 'roles'
      ? !visibleRoles.value.length
      : props.tool === 'permissions' && !visibleRules.value.length,
)
const groups = computed(() => {
  const grouped = new Map<string, string[]>()
  const grants = policy.value?.permissions || []
  const ordered = new Set([...Object.keys(rules), ...grants])
  for (const code of ordered) {
    if (!grants.includes(code)) continue
    const key = code.split('.')[0]
    if (!grouped.has(key)) grouped.set(key, [])
    grouped.get(key)!.push(code)
  }
  return [...grouped].map(([key, items]) => ({
    title: label(areas[key] || key),
    items,
  }))
})
const prompt = computed(() => {
  switch (mode.value) {
    case 'account':
      return account.value?.active
        ? label('停用账号|Disable account')
        : label('启用账号|Enable account')
    case 'view':
      return label('内置角色 · 只读|Built-in role · Read only')
    case 'edit':
      return label('编辑角色|Edit role')
    case 'copy':
      return label('复制角色|Copy role')
    default:
      return label('新建角色|Create role')
  }
})
function toggle(code: string, checked: boolean) {
  const set = new Set(selected.value)
  if (checked) {
    set.add(code)
    for (const required of prerequisites(code)) set.add(required)
  } else {
    set.delete(code)
    for (const other of set) if (prerequisites(other).includes(code)) set.delete(other)
  }
  selected.value = [...set]
}
function openRole(action: 'edit' | 'view' | 'copy' | 'create', role?: Role) {
  if (role?.code === 'admin' && action !== 'view') return
  formError.value = ''
  notice.value = ''
  edited.value = role
  mode.value = action
  name.value = role ? roleName(role) : ''
  if (action === 'copy') name.value = [...name.value].slice(0, 42).join('') + label(' 副本| Copy')
  selected.value = [...(role?.permissions || [])]
}
function openAccount(user: Account) {
  if (user.is_admin) return
  notice.value = ''
  formError.value = ''
  account.value = user
  mode.value = 'account'
}
async function load() {
  if (loading.value || signal.aborted) return
  loading.value = true
  error.value = ''
  try {
    const data = await request<Policy>('/admin/policy', { signal })
    if (!signal.aborted) policy.value = data
  } catch (e) {
    policy.value = undefined
    error.value = explain(e)
  } finally {
    loading.value = false
  }
}
async function save() {
  const action = mode.value
  if (!action || action === 'view' || busy.value || signal.aborted) return
  formError.value = ''
  busy.value = true
  try {
    if (action === 'account') {
      const u = account.value!
      if (u.is_admin) return
      await submit('/admin/users/' + u.id, { active: !u.active }, 'PATCH')
      notice.value = u.active ? '已停用账号|Account disabled' : '已启用账号|Account enabled'
    } else {
      const body = { name: name.value.trim(), permissions: selected.value }
      if (!body.name) return
      if (action === 'edit') {
        const r = edited.value!
        if (r.builtin) return
        await submit(
          '/admin/roles/' + encodeURIComponent(r.code),
          { ...body, version: r.version },
          'PATCH',
        )
      } else {
        await submit('/admin/roles', body)
      }
      notice.value = '已保存角色|Role saved'
    }
    mode.value = undefined
    query.value = ''
    await load()
  } catch (e) {
    if (e instanceof ApiError && [409, 412].includes(e.status) && e.code !== 'duplicate_role') {
      mode.value = undefined
      await load()
      if (!error.value) error.value = explain(e)
    } else formError.value = explain(e)
  } finally {
    busy.value = false
  }
}
onBeforeMount(() => {
  if (props.tool !== 'system') void load()
})
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <AccessRules v-if="tool === 'system'" />
  <template v-else>
    <div class="bar list-toolbar">
      <h2>{{ label(titles[tool]) }}</h2>
      <label class="search">
        <Search /><input
          type="search"
          v-model="query"
          :aria-label="label('搜索|Search')"
          :placeholder="
            label(
              tool === 'users'
                ? '搜索用户名或 ID|Search name or ID'
                : tool === 'roles'
                  ? '搜索角色名称或标识|Search role or code'
                  : '搜索权限、模块或标识|Search permission or module',
            )
          "
        />
      </label>
      <div class="actions">
        <button
          :disabled="loading || busy"
          :aria-label="label('刷新|Refresh')"
          :title="label('刷新|Refresh')"
          @click="load"
        >
          <RefreshCw />
        </button>
        <button
          v-if="tool === 'users'"
          class="primary"
          :disabled="!policy || busy || loading"
          @click="credential = {}"
        >
          <Plus />{{ label('新建用户|Create user') }}
        </button>
        <button
          v-if="tool === 'roles'"
          class="primary"
          :disabled="!policy || busy || loading"
          @click="openRole('create')"
        >
          <Plus />{{ label('新建角色|Create role') }}
        </button>
      </div>
    </div>
    <p v-if="notice" class="success" role="status">{{ label(notice) }}</p>
    <p v-if="error" class="error" role="alert">{{ translateError(error) }}</p>
    <section v-if="loading" role="status" class="card empty">
      {{ label('加载中…|Loading…') }}
    </section>
    <template v-else-if="policy">
      <section v-if="empty" class="card empty">
        {{ label('没有匹配的结果|No matching results') }}
      </section>
      <AdminList
        v-else-if="tool === 'users'"
        class="account-list"
        :title="titles.users"
        :columns="[
          '用户|User',
          '用户 ID|User ID',
          '账号类型|Account type',
          '状态|Status',
          '操作|Actions',
        ]"
      >
        <article v-for="u in pageUsers" :key="u.id" class="line" role="row">
          <strong role="cell" class="name"><CellText :text="displayName(u.display_name)" /></strong>
          <code role="cell" class="identifier"><CellText :text="'#' + u.id" /></code>
          <span role="cell" class="kind">{{
            u.is_admin ? label('平台管理员|Platform admin') : label('普通用户|User')
          }}</span>
          <span role="cell" :class="['badge state', u.active ? 'succeeded' : 'failed']">{{
            u.active ? label('启用中|Active') : label('已停用|Disabled')
          }}</span>
          <div role="cell" class="actions">
            <button
              v-if="u.active && !u.is_admin && u.managed"
              class="text"
              :aria-label="
                label('重置登录令牌|Reset login token') + ' ' + u.display_name + ' #' + u.id
              "
              :title="label('重置登录令牌|Reset login token')"
              @click="credential = { user: u }"
            >
              <KeyRound />
            </button>
            <button
              v-if="!u.is_admin"
              class="text"
              :class="{ danger: u.active }"
              :aria-label="
                (u.active ? label('停用|Disable') : label('启用|Enable')) +
                ' ' +
                displayName(u.display_name) +
                ' #' +
                u.id
              "
              @click="openAccount(u)"
            >
              {{ u.active ? label('停用|Disable') : label('启用|Enable') }}
            </button>
            <span v-else class="muted">—</span>
          </div>
        </article>
      </AdminList>
      <AdminList
        v-else-if="tool === 'roles'"
        class="role-list"
        :title="titles.roles"
        :columns="['角色名称|Role', '标识|Code', '类型|Type', '权限点|Permissions', '操作|Actions']"
      >
        <article v-for="role in pageRoles" :key="role.code" class="role-card" role="row">
          <strong role="cell" class="name"><CellText :text="roleName(role)" /></strong>
          <code role="cell" class="identifier"><CellText :text="role.code" /></code>
          <span role="cell" class="kind badge" :class="{ succeeded: !role.builtin }">{{
            role.builtin ? label('内置|Built-in') : label('自定义|Custom')
          }}</span>
          <span role="cell" class="state">
            <template v-if="role.code === 'admin'">{{ label('全部权限|Full access') }}</template>
            <CellText
              v-else
              :text="role.permissions.length + ' / ' + policy.permissions.length"
              :detail="
                role.permissions.map(title).join(' · ') ||
                label('仅可查看项目基础信息|Basic project details only')
              "
            />
          </span>
          <div role="cell" class="actions">
            <button
              v-if="role.code !== 'admin'"
              class="text"
              @click="openRole('copy', role)"
              :aria-label="label('复制|Copy') + ' ' + roleName(role)"
            >
              <Copy /><span>{{ label('复制|Copy') }}</span>
            </button>
            <button
              v-if="role.builtin"
              class="text"
              @click="openRole('view', role)"
              :aria-label="label('查看|View') + ' ' + roleName(role)"
            >
              <Eye /><span>{{ label('查看|View') }}</span>
            </button>
            <button
              v-else
              class="text"
              @click="openRole('edit', role)"
              :aria-label="label('编辑|Edit') + ' ' + roleName(role)"
            >
              <Pencil /><span>{{ label('编辑|Edit') }}</span>
            </button>
          </div>
        </article>
      </AdminList>
      <AdminList
        v-else
        class="permission-list"
        :title="titles.permissions"
        :columns="['权限点|Permission', '标识|Code', '所属模块|Module', '前置权限|Prerequisites']"
      >
        <article v-for="code in pageRules" :key="code" class="permission" role="row">
          <strong role="cell" class="name"><CellText :text="title(code)" /></strong>
          <code role="cell" class="identifier"><CellText :text="code" /></code>
          <span role="cell" class="kind"><CellText :text="scopeName(code)" /></span>
          <span role="cell" class="requires muted">
            <CellText
              v-if="prerequisites(code).length"
              :text="prerequisites(code).map(title).join(' · ')"
            />
            <template v-else>{{ label('无前置权限|None') }}</template>
          </span>
        </article>
      </AdminList>
      <ListPager v-if="tool === 'users'" v-model="currentUsers" :pages="countUsers" />
      <ListPager v-else-if="tool === 'roles'" v-model="currentRoles" :pages="countRoles" />
      <ListPager v-else v-model="currentRules" :pages="countRules" />
    </template>
  </template>
  <AccountCredential
    v-if="credential"
    :user="credential.user"
    @changed="refreshUsers"
    @close="credential = undefined"
  />
  <Modal
    v-if="mode && policy"
    class="policy-dialog"
    :title="prompt"
    :busy
    :error="formError"
    @close="mode = undefined"
  >
    <form @submit.prevent="save">
      <template v-if="mode === 'account' && account">
        <strong>{{ displayName(account.display_name) }} #{{ account.id }}</strong>
        <p>
          {{
            account.active
              ? label('该用户将无法继续访问平台。|This user will lose platform access.')
              : label('该用户将可以登录平台。|This user will be able to sign in.')
          }}
        </p>
      </template>
      <fieldset v-else :disabled="busy || mode === 'view'">
        <label
          >{{ label('角色名称|Role name')
          }}<input v-model="name" name="name" maxlength="48" required
        /></label>
        <p v-if="edited?.code === 'admin'">
          {{
            label(
              '拥有平台管理和所有项目的全部权限。由平台账号身份授予，不能复制或通过项目成员分配。|Full platform and project access across all projects. Only platform administrator accounts receive this role. It cannot be copied or assigned through project membership.',
            )
          }}
        </p>
        <p v-else>
          {{
            label(
              '勾选操作会自动授予前置权限。取消前置权限会移除关联操作。|Selecting an action grants its prerequisites. Removing one also clears dependent actions.',
            )
          }}
        </p>
        <div class="pick">
          <strong
            >{{ label('已选|Selected') }} {{ selected.length }} /
            {{ policy.permissions.length }}</strong
          >
          <button v-if="mode !== 'view'" type="button" class="text" @click="selected = []">
            {{ label('清空|Clear') }}
          </button>
        </div>
        <div
          class="grant-list"
          tabindex="0"
          role="group"
          :aria-label="label('项目权限|Project permissions')"
        >
          <div v-for="g in groups" :key="g.title" class="group">
            <strong>{{ g.title }}</strong>
            <label v-for="code in g.items" :key="code">
              <input
                type="checkbox"
                :name="code"
                :checked="selected.includes(code)"
                @change="toggle(code, ($event.target as HTMLInputElement).checked)"
              />
              {{ title(code) }}
            </label>
          </div>
        </div>
        <p
          v-if="mode !== 'view' && selected.includes('members.manage')"
          class="danger"
          role="status"
        >
          {{
            label(
              '此权限允许管理成员并授予项目角色。|This permission allows members to assign project roles to others.',
            )
          }}
        </p>
        <p v-if="!selected.length">
          {{
            label(
              '未选权限，仅可查看项目基础信息。|No permissions selected. Only basic project details will be visible.',
            )
          }}
        </p>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="mode = undefined">
          {{ mode === 'view' ? label('关闭|Close') : label('取消|Cancel') }}
        </button>
        <button
          v-if="mode !== 'view'"
          type="submit"
          :class="mode === 'account' && account?.active ? 'destructive' : 'primary'"
          :disabled="busy || (mode !== 'account' && !name.trim())"
        >
          <Check />{{ mode === 'account' ? prompt : label('保存权限|Save permissions') }}
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.list-toolbar {
  gap: 12px;
  margin-bottom: 16px;
}
.list-toolbar .search {
  width: min(270px, 100%);
  margin-left: auto;
}
.list-toolbar .search input {
  width: 100%;
}
.list-toolbar .actions {
  margin-left: 0;
}
.account-list {
  --columns: minmax(0, 1.4fr) minmax(80px, 1fr) minmax(110px, 1fr) 86px 122px;
  --compact-columns: minmax(0, 1fr) 88px 88px;
  --compact-areas: 'name state actions' 'identifier kind actions';
}
.role-list {
  --columns: minmax(0, 1fr) minmax(0, 1.2fr) 82px 90px 154px;
  --compact-columns: minmax(0, 1fr) 70px 84px;
  --compact-areas: 'name kind actions' 'identifier state actions';
}
.permission-list {
  --columns: minmax(0, 1.3fr) minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1.3fr);
  --last-align: start;
  --compact-columns: minmax(0, 1.2fr) minmax(0, 1fr);
  --compact-areas: 'name kind' 'identifier requires';
}
.muted {
  color: var(--muted);
}
.pick {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
@container admin-list (max-width: 660px) {
  .name {
    grid-area: name;
  }
  .identifier {
    grid-area: identifier;
  }
  .kind {
    grid-area: kind;
    font-size: 12px;
  }
  .state {
    grid-area: state;
  }
  .requires {
    grid-area: requires;
    font-size: 12px;
  }
  .line .actions,
  .role-card .actions {
    grid-area: actions;
    gap: 4px;
  }
  .role-card .actions span {
    display: none;
  }
  .role-card .state {
    font-size: 12px;
    text-align: center;
  }
  .role-card .kind {
    justify-self: center;
  }
}
.policy-dialog {
  width: min(620px, 94vw);
}
.group {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(210px, 100%), 1fr));
  gap: 4px 16px;
  padding-top: 12px;
  border-top: 1px solid var(--line);
}
.group strong {
  grid-column: 1 / -1;
}
.group label {
  display: flex;
  align-items: center;
  min-height: 38px;
  cursor: pointer;
}
.group label:has(:checked) {
  color: var(--link);
}
.pick {
  justify-content: space-between;
}
.grant-list {
  display: grid;
  gap: 14px;
  max-height: clamp(165px, calc(91dvh - 370px), 485px);
  overflow-y: auto;
  overflow-wrap: anywhere;
  padding: 3px 8px;
  background: var(--canvas);
  border: 1px solid var(--line);
  border-radius: 8px;
}
.grant-list .group:first-child {
  border-top: 0;
}
.policy-dialog .actions {
  border-top: 1px solid var(--line);
  margin-top: 14px;
  padding-top: 14px;
  flex-wrap: wrap;
}
@media (max-width: 700px) {
  .list-toolbar .search {
    order: 1;
    width: 100%;
  }
}
</style>
