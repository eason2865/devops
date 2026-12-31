<script setup lang="ts">
import { canLeavePipeline, clearPipelineDrafts } from './pipelineDrafts'
import { clearListState } from './useListState'
import Notice from './Notice.vue'
import AccountMenu from './AccountMenu.vue'

import { t, translateError } from './i18n'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import Appearance from './Appearance.vue'
import SingleSignOn from './SingleSignOn.vue'
import TokenLogin from './TokenLogin.vue'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter } from 'vue-router'
import {
  ChevronDown,
  PanelLeft,
  ArrowLeft,
  ChevronRight,
  LayoutGrid,
  Server,
  FolderKanban,
  Workflow,
  Rocket,
  ClipboardCheck,
  Settings,
  Menu,
  X,
  Boxes,
} from '@lucide/vue'
import {
  ApiError,
  explain,
  page,
  mutation,
  request,
  resetSession,
  type User,
  type Project,
} from './api'

import { menuFor, globalMenu, liveTools, destination, label } from './navigation'

const symbols: Record<string, typeof Workflow> = {
  Server,
  FolderKanban,
  Workflow,
  Rocket,
  ClipboardCheck,
  Settings,
}
const route = useRoute()
const router = useRouter()
const me = ref<User>()
const projects = ref<Project[]>([])
const current = ref<Project>()
const error = ref('')
const loading = ref(true)
const menu = ref(false)
const menuTrigger = ref<HTMLButtonElement>()
const closeTrigger = ref<HTMLButtonElement>()
const desktop = window.matchMedia('(min-width: 881px)')
const wide = ref(desktop.matches)
function resizeSidebar() {
  wide.value = desktop.matches
  menu.value = false
}
async function drawer(show: boolean) {
  if (wide.value || menu.value === show) return
  menu.value = show
  await nextTick()
  const target = show ? closeTrigger : menuTrigger
  target.value?.focus()
}
const signOut = mutation()
const compact = ref(false)
try {
  compact.value = localStorage.getItem('devops.compact') === '1'
} catch {}
function collapse() {
  compact.value = !compact.value
  try {
    localStorage.setItem('devops.compact', compact.value ? '1' : '0')
  } catch {}
}
const expanded = ref('')
const tool = computed(() => String(route.meta.tool ?? route.params.tool ?? ''))
const eligible = computed(() =>
  route.meta.pick && me.value
    ? projects.value.filter((p) =>
        menuFor(me.value!, p).some((g) => g.links.some((l) => l.id === tool.value)),
      )
    : projects.value,
)
type Group = ReturnType<typeof menuFor>[number]
function groupCurrent(group: Group) {
  if (active.value?.icon !== group.icon) return
  if (tool.value === 'projects' || group.links.length === 1) return 'page'
  if (expanded.value !== group.icon || (wide.value && compact.value)) return 'location'
}
function groupLabel(group: Group) {
  return label(group.links.length > 1 ? group.name : group.links[0].text)
}
function menuLink(id: string) {
  if (!liveTools.includes(id) || current.value) return destination(id, current.value)
  if (projects.value.length === 1) return destination(id, projects.value[0])
  return '/workspace/' + id
}
function childLink(id: string) {
  const path = menuLink(id)
  const pipeline = route.query.pipeline_id
  const cd = route.query.cd_id
  const ciTools = [
    'runs',
    'reports',
    'artifacts',
    'releases',
    'deployments',
    'requests',
    'inbox',
    'history',
  ]
  const cdTools = ['releases', 'deployments', 'requests', 'inbox', 'history']
  if (!current.value) return path
  return {
    path,
    query: {
      pipeline_id: ciTools.includes(id) && typeof pipeline === 'string' ? pipeline : undefined,
      cd_id: cdTools.includes(id) && typeof cd === 'string' ? cd : undefined,
    },
  }
}
async function followLink(
  event: MouseEvent,
  icon: string,
  navigate: (e: MouseEvent) => Promise<unknown>,
) {
  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  // A draft guard can cancel navigation. Do not select a different group
  // or change the user's rail preference until the link actually opens.
  const failure = await navigate(event)
  if (failure && !isNavigationFailure(failure, NavigationFailureType.duplicated)) return
  if (compact.value && wide.value) collapse()
  menu.value = false
  expanded.value = icon
}
function expand(icon: string) {
  expanded.value = expanded.value === icon ? '' : icon
}
const sectionsForUser = computed(() => {
  if (!me.value) return []
  return current.value ? menuFor(me.value, current.value) : globalMenu(me.value, projects.value)
})
const active = computed(() =>
  sectionsForUser.value.find((g) => g.links.some((l) => l.id === tool.value)),
)
watch(
  [() => active.value?.icon, () => route.path],
  ([icon]) => {
    expanded.value = icon || ''
  },
  { immediate: true },
)
function switchProject(event: Event) {
  const id = (event.target as HTMLSelectElement).value
  ;(event.target as HTMLSelectElement).value = current.value?.id ?? ''
  if (!id) {
    void router.push('/projects')
    return
  }
  const next = projects.value.find((p) => p.id === id)
  if (!me.value || !next) return
  const keep = menuFor(me.value, next).some((g) => g.links.some((l) => l.id === tool.value))
  void router.push(destination(!keep || tool.value === 'projects' ? 'home' : tool.value, next))
}

const trail = computed(
  () =>
    active.value?.links.find((l) => l.id === tool.value)?.text ??
    (tool.value === 'messages'
      ? '消息中心|Message center'
      : tool.value === 'tokens'
        ? '个人访问令牌|Personal access tokens'
        : ''),
)
watch(
  () => [current.value?.name, me.value && trail.value ? label(trail.value) : ''],
  ([name, page]) => {
    document.title = [page, name && name !== 'DevOps' ? name : '', 'DevOps']
      .filter(Boolean)
      .join(' · ')
  },
  { immediate: true },
)
function back() {
  const previous = window.history.state?.back
  if (
    typeof previous === 'string' &&
    /^\/(projects|workspace|users|audit|roles|permissions|runtime|messages|system|me)(\/|[?#]|$)/.test(
      previous,
    )
  )
    router.back()
  else
    void router.push(
      current.value && tool.value !== 'home' ? destination('home', current.value) : '/projects',
    )
}
let activeRefresh: AbortController | undefined
let channel: BroadcastChannel | undefined
let timer: number

let directoryAt = 0
function clearIdentity() {
  clearListState()
  clearPipelineDrafts()
  directoryAt = 0
  resetSession()
  expanded.value = ''
  me.value = undefined
  menu.value = false
  projects.value = []
  current.value = undefined
  error.value = ''
}

async function refresh(force = true) {
  activeRefresh?.abort()
  const controller = new AbortController()
  activeRefresh = controller
  const { signal } = controller
  try {
    const user = await request<User>('/me', { signal })
    if (signal.aborted) return
    if (me.value && user.id !== me.value.id) clearIdentity()
    const id = route.params.id
    // Refresh permissions on the active project without walking every page of the directory.
    if (
      !force &&
      me.value?.is_admin === user.is_admin &&
      directoryAt &&
      (id || Date.now() - directoryAt < 120000)
    ) {
      if (typeof id === 'string' && /^[1-9]\d*$/.test(id)) {
        try {
          const project = await request<Project>('/projects/' + id, { signal })
          if (signal.aborted) return
          const index = projects.value.findIndex((p) => p.id === id)
          if (index < 0) projects.value.unshift(project)
          else projects.value[index] = project
          current.value = project
        } catch (err) {
          if (signal.aborted) return
          if (!(err instanceof ApiError) || ![403, 404].includes(err.status)) throw err
          current.value = undefined
          projects.value = projects.value.filter((p) => p.id !== id)
          directoryAt = 0
        }
      }
      me.value = user
      error.value = ''
      return
    }
    // Keep selection and search independent of list pagination.
    const all: Project[] = []
    let cursor = ''
    do {
      const result = await page<Project>('/projects?limit=100', cursor, signal)
      if (signal.aborted) return
      all.push(...result.items)
      cursor = result.next_cursor
    } while (cursor)
    directoryAt = Date.now()
    projects.value = all
    current.value = all.find((p) => p.id === route.params.id)
    me.value = user
    if (user.is_admin && !all.length && route.path === '/home') void router.replace('/projects')
    error.value = ''
  } catch (err) {
    if (signal.aborted) return
    if (err instanceof ApiError && err.status === 401) clearIdentity()
    else error.value = explain(err)
  } finally {
    if (!signal.aborted) {
      loading.value = false
      activeRefresh = undefined
    }
  }
}

function reloadIdentity() {
  clearIdentity()
  loading.value = true
  return refresh()
}

async function signedIn() {
  channel?.postMessage('changed')
  await reloadIdentity()
}

async function logout() {
  if (!(await canLeavePipeline())) return
  activeRefresh?.abort()
  clearIdentity()
  loading.value = true
  try {
    await signOut('/auth/logout')
    channel?.postMessage('changed')
    await router.replace('/projects')
    await refresh()
  } catch (err) {
    if (!explain(err)) return
    loading.value = false
    error.value = explain(err)
  }
}

function accessChange(e: Event) {
  if (!me.value) return
  if ((e as CustomEvent).detail === 401) {
    activeRefresh?.abort()
    clearIdentity()
    loading.value = false
  } else void refresh()
}

function sync() {
  if (!document.hidden && me.value && !activeRefresh) void refresh(false)
}
watch(
  () => route.path,
  () => {
    menu.value = false
    current.value = projects.value.find((p) => p.id === route.params.id)
    if (me.value?.is_admin && !projects.value.length && route.path === '/home') {
      void router.replace('/projects')
    } else if (me.value) void refresh(false)
  },
)
onMounted(async () => {
  desktop.addEventListener('change', resizeSidebar)
  if (typeof BroadcastChannel !== 'undefined') {
    channel = new BroadcastChannel('devops-session')
    channel.onmessage = () => void reloadIdentity()
  }
  window.addEventListener('access-change', accessChange)
  document.addEventListener('visibilitychange', sync)
  timer = window.setInterval(sync, 15000)
  await refresh()
})
onUnmounted(() => {
  desktop.removeEventListener('change', resizeSidebar)
  clearListState()
  activeRefresh?.abort()
  resetSession()
  channel?.close()
  clearInterval(timer)
  window.removeEventListener('access-change', accessChange)
  document.removeEventListener('visibilitychange', sync)
})
</script>

<template>
  <main v-if="!me" class="gate">
    <div class="identity">
      <div class="brand"><img src="/mark.svg" width="36" alt="" />DevOps</div>
      <img src="/pipeline.svg" class="pipeline" alt="" />
      <div class="signature">{{ t('shell.pipeline') }}</div>
    </div>
    <Appearance />
    <section class="auth">
      <h1>{{ t('shell.welcome') }}</h1>
      <p v-if="loading" role="status">{{ t('shell.loading') }}</p>
      <template v-else>
        <p v-if="error" class="error" role="alert">
          {{ translateError(error) }}
        </p>
        <TokenLogin @authenticated="signedIn" />
        <SingleSignOn />
      </template>
    </section>
  </main>
  <div v-else class="shell" :class="{ compact }" @keydown.esc="drawer(false)">
    <a class="skip" href="#content" :inert="menu">{{ t('shell.skip') }}</a>
    <header :inert="menu">
      <button
        class="mobile"
        :aria-label="t('shell.nav')"
        :aria-expanded="menu"
        ref="menuTrigger"
        @click="drawer(true)"
      >
        <Menu />
      </button>
      <button
        class="icon desktop"
        :aria-expanded="!compact"
        :title="label('折叠或展开侧栏|Toggle sidebar')"
        @click="collapse"
      >
        <PanelLeft />
      </button>
      <label
        v-if="!route.meta.personal && projects.length && active?.icon !== 'Settings'"
        class="project-picker"
        ><Boxes />
        <select
          v-searchable
          :aria-label="label('切换项目|Switch project')"
          :value="current?.id ?? ''"
          @change="switchProject"
        >
          <option value="">{{ t('shell.all') }}</option>
          <option v-for="p in eligible" :key="p.id" :value="p.id" :data-search="p.slug">
            {{ p.name }}
          </option>
        </select></label
      >
      <nav
        class="breadcrumbs"
        v-if="trail && tool !== 'projects'"
        :aria-label="label('面包屑|Breadcrumb')"
      >
        <button
          class="icon"
          :title="label('返回|Back')"
          :aria-label="label('返回|Back')"
          @click="back"
        >
          <ArrowLeft />
        </button>
        <RouterLink
          to="/projects"
          :title="label('全部项目|All projects')"
          :aria-label="label('全部项目|All projects')"
          ><LayoutGrid
        /></RouterLink>
        <template v-if="current && tool !== 'home'">
          <ChevronRight />
          <RouterLink
            :to="destination('home', current)"
            :aria-label="current.name + ' · ' + label('概览|Overview')"
            :title="current.name + ' · ' + label('概览|Overview')"
            >{{ label('概览|Overview') }}</RouterLink
          >
        </template>
        <template v-if="route.meta.personal">
          <ChevronRight /><span>{{ label('我的账号|My account') }}</span>
        </template>
        <template v-else-if="active && (active.icon !== 'FolderKanban' || !current)">
          <ChevronRight />
          <RouterLink
            v-if="active.links.length > 1 && active.links[0].id !== tool"
            :to="menuLink(active.links[0].id)"
            >{{ label(active.name) }}</RouterLink
          >
          <span v-else>{{ label(active.name) }}</span>
        </template>
        <ChevronRight /><span aria-current="page">{{ label(trail) }}</span>
      </nav>
      <span class="push"></span>
      <Notice :me="me" :key="me.id" />
      <Appearance />
    </header>
    <div v-if="menu" class="shade" @click="drawer(false)"></div>
    <aside :class="{ open: menu }">
      <div class="brand">
        <img src="/mark.svg" width="32" alt="" /><span>DevOps</span
        ><button
          :aria-label="t('shell.close')"
          class="mobile push"
          ref="closeTrigger"
          @click="drawer(false)"
        >
          <X />
        </button>
      </div>
      <nav class="modules" :aria-label="t('shell.nav')">
        <template v-for="(g, i) in sectionsForUser" :key="g.icon">
          <div v-if="i === 0 || g.icon === 'Settings'" class="nav-caption">
            {{ label(g.icon === 'Settings' ? '平台|Platform' : '项目空间|Project workspace') }}
          </div>
          <div
            class="module"
            :class="{
              current: active?.icon === g.icon,
              chosen: groupCurrent(g),
            }"
          >
            <RouterLink custom :to="childLink(g.links[0].id)" v-slot="{ href, navigate }">
              <a
                :href="href"
                :aria-current="groupCurrent(g)"
                :aria-label="groupLabel(g)"
                :title="groupLabel(g)"
                @click="followLink($event, g.icon, navigate)"
              >
                <component :is="symbols[g.icon]" /><span>{{ groupLabel(g) }}</span>
              </a>
            </RouterLink>
            <button
              v-if="g.links.length > 1"
              class="branch-toggle"
              :aria-expanded="expanded === g.icon"
              :aria-label="label(g.name) + label('菜单| menu')"
              @click="expand(g.icon)"
            >
              <ChevronDown class="push" />
            </button>
          </div>
          <div v-if="expanded === g.icon && g.links.length > 1" class="subnav">
            <RouterLink
              v-for="l in g.links.filter((l) => l.id !== 'projects')"
              :key="l.id"
              :to="childLink(l.id)"
              custom
              v-slot="{ href, navigate }"
            >
              <a
                :href="href"
                :class="{ selected: tool === l.id }"
                :aria-current="tool === l.id ? 'page' : undefined"
                @click="followLink($event, g.icon, navigate)"
                >{{ label(l.text) }}</a
              >
            </RouterLink>
          </div>
        </template>
      </nav>
      <AccountMenu :me="me" :key="me.id" @logout="logout" @navigate="menu = false" />
    </aside>
    <main :inert="menu" id="content" tabindex="-1">
      <p v-if="error" class="error" role="alert">
        {{ translateError(error) }}
        <button @click="refresh()">{{ t('shell.retry') }}</button>
      </p>
      <section v-if="route.params.id && !current" class="card empty">
        <h2>{{ t('shell.unavailable') }}</h2>
        <p>{{ t('shell.removed') }}</p>
        <RouterLink to="/projects">{{ t('shell.back') }}</RouterLink>
      </section>
      <section v-else-if="!active && !route.meta.personal" class="card empty">
        <h2>
          {{ label('页面不存在或无权访问|Page unavailable or access denied') }}
        </h2>
        <RouterLink to="/home">{{ label('返回项目列表|Back to projects') }}</RouterLink>
      </section>
      <RouterView v-else v-slot="{ Component }">
        <component
          :is="Component"
          :key="
            [
              me.id,
              me.is_admin,
              route.path,
              current?.roles.join(),
              current?.permissions?.join(),
            ].join(':')
          "
          :tool="tool"
          :me="me"
          :projects="eligible"
          :project="current"
          v-bind="route.meta.pick ? { pick: tool, pickName: label(trail) } : {}"
          @refresh="refresh()"
        />
      </RouterView>
    </main>
  </div>
</template>
