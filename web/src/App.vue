<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import TokenLogin from './TokenLogin.vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeftRight,
  ChevronRight,
  FolderKanban,
  LayoutGrid,
  LogOut,
  Menu,
  PlayCircle,
  Users,
  X,
} from '@lucide/vue'
import {
  ApiError,
  explain,
  page,
  mutation,
  request,
  roles,
  type User,
  type Principal,
  type Project,
} from './api'

const demo = import.meta.env.DEV || import.meta.env.VITE_LOCAL_DEMO === 'true'
const route = useRoute()
const router = useRouter()
const me = ref<User>()
const projects = ref<Project[]>([])
const current = ref<Project>()
const cursors = ref([''])
const nextCursor = ref('')
function navigate(next: boolean) {
  if (next) cursors.value.push(nextCursor.value)
  else cursors.value.pop()
  void refresh()
}
const accounts = ref<Principal[]>([])
const error = ref('')
const loading = ref(true)
const menu = ref(false)
const login = mutation()
let generation = 0
let timer: number

async function refresh() {
  const active = ++generation
  try {
    const user = await request<User>('/me')
    const result = await page<Project>('/projects', cursors.value.at(-1))
    const id = route.params.id
    let project = result.items.find((p) => p.id === id)
    if (id && !project && typeof id === 'string' && /^[0-9]+$/.test(id)) {
      try {
        project = await request<Project>('/projects/' + id)
      } catch (err) {
        if (!(err instanceof ApiError && err.status === 404)) throw err
      }
    }
    if (active !== generation) return
    projects.value = result.items
    nextCursor.value = result.next_cursor
    current.value = project
    me.value = user
    error.value = ''
  } catch (err) {
    if (active !== generation) return
    me.value = undefined
    projects.value = []
    if (!(err instanceof ApiError && err.status === 401)) error.value = explain(err)
  } finally {
    if (active === generation) loading.value = false
  }
}

async function signedIn() {
  loading.value = true
  error.value = ''
  cursors.value = ['']
  await refresh()
}

async function switchAccount(principal_id?: string) {
  generation++
  menu.value = false
  loading.value = true
  me.value = undefined
  projects.value = []
  error.value = ''
  try {
    cursors.value = ['']
    if (demo && principal_id) await login('/dev/login', { principal_id })
    else await login('/auth/logout')
    await router.replace('/projects')
    await refresh()
  } catch (err) {
    loading.value = false
    error.value = explain(err)
  }
}
function accessChange(e: Event) {
  if (!me.value) return
  if ((e as CustomEvent).detail === 401) {
    generation++
    me.value = undefined
    projects.value = []
  } else void refresh()
}
function sync() {
  if (!document.hidden && me.value) void refresh()
}
watch(
  () => route.path,
  () => {
    menu.value = false
    current.value = projects.value.find((p) => p.id === route.params.id)
    if (me.value) void refresh()
  },
)
onMounted(async () => {
  window.addEventListener('access-change', accessChange)
  document.addEventListener('visibilitychange', sync)
  timer = window.setInterval(sync, 15000)
  await refresh()
  if (demo) {
    try {
      accounts.value = (await page<Principal>('/dev/accounts')).items
    } catch (err) {
      if (!me.value) error.value = explain(err)
    }
  }
})
onUnmounted(() => {
  clearInterval(timer)
  window.removeEventListener('access-change', accessChange)
  document.removeEventListener('visibilitychange', sync)
})
</script>

<template>
  <main v-if="!me" class="gate">
    <section class="card auth">
      <img src="/mark.svg" width="46" alt="" />
      <h1>DevOps</h1>
      <p v-if="loading" role="status">正在获取账号信息…</p>
      <template v-else>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
        <TokenLogin v-if="!demo" @authenticated="signedIn" />
        <template v-else-if="accounts.length">
          <p>本地演示 · 选择账号进入项目空间</p>
          <button v-for="account in accounts" :key="account.id" @click="switchAccount(account.id)">
            <span class="avatar">{{ account.display_name.slice(0, 1) }}</span>
            {{ account.display_name }} <ChevronRight class="push" />
          </button>
        </template>
        <template v-else>
          <p v-if="!error">请先通过身份服务登录，再重新加载。</p>
          <button @click="refresh">重新加载</button>
        </template>
      </template>
    </section>
  </main>
  <div v-else class="shell" @keydown.esc="menu = false">
    <a class="skip" href="#content">跳至主内容</a>
    <header>
      <button class="mobile" aria-label="项目导航" :aria-expanded="menu" @click="menu = !menu">
        <Menu />
      </button>
      <RouterLink to="/projects" class="crumb">项目空间</RouterLink>
      <template v-if="current"
        ><ChevronRight /><strong>{{ current.name }}</strong></template
      >
    </header>
    <div v-if="menu" class="shade" @click="menu = false"></div>
    <aside :class="{ open: menu }">
      <div class="brand">
        <img src="/mark.svg" width="32" alt="" />DevOps<button
          aria-label="关闭导航"
          class="mobile push"
          @click="menu = false"
        >
          <X />
        </button>
      </div>
      <nav aria-label="项目">
        <RouterLink to="/projects" exact-active-class="selected" @click="menu = false"
          ><LayoutGrid />全部项目</RouterLink
        >
        <p>本页项目</p>
        <RouterLink
          v-for="p in projects"
          :key="p.id"
          :to="'/projects/' + p.id + '/runs'"
          :class="{ selected: current?.id === p.id }"
          @click="menu = false"
        >
          <FolderKanban /><span>{{ p.name }}</span>
        </RouterLink>
        <p v-if="!projects.length">暂无可访问的项目</p>
      </nav>
      <footer>
        <span class="avatar">{{ me.display_name.slice(0, 1) }}</span>
        <div>
          <strong>{{ me.display_name }}</strong
          ><small>{{ me.is_admin ? '平台管理员' : '平台用户' }}</small>
        </div>
        <label v-if="demo && accounts.length" class="switch push" title="切换演示账号">
          <ArrowLeftRight />
          <select
            aria-label="切换演示账号"
            :value="me.id"
            @change="switchAccount(($event.target as HTMLSelectElement).value)"
          >
            <option v-for="a in accounts" :key="a.id" :value="a.id">{{ a.display_name }}</option>
          </select>
        </label>
        <button class="icon" aria-label="退出登录" title="退出登录" @click="switchAccount()">
          <LogOut />
        </button>
      </footer>
    </aside>
    <main id="content" tabindex="-1">
      <template v-if="current">
        <div class="intro">
          <span class="tile">{{ current.slug.slice(0, 2).toUpperCase() }}</span>
          <div>
            <h1>{{ current.name }}</h1>
            <small>{{ current.slug }}</small>
          </div>
          <div class="tags push">
            <span v-for="r in current.roles" :key="r">{{ roles[r] }}</span>
          </div>
        </div>
        <nav class="tabs" aria-label="项目功能">
          <RouterLink :to="'/projects/' + current.id + '/runs'"><PlayCircle />构建记录</RouterLink>
          <RouterLink :to="'/projects/' + current.id + '/members'"><Users />项目成员</RouterLink>
        </nav>
      </template>
      <section v-if="route.params.id && !current" class="card empty">
        <h2>项目不可访问</h2>
        <p>项目可能已移除或访问权限已变更。</p>
        <RouterLink to="/projects">返回全部项目</RouterLink>
      </section>
      <RouterView v-else v-slot="{ Component }">
        <component
          :is="Component"
          :key="[me.id, route.path, current?.roles.join()].join(':')"
          :me="me"
          :projects="projects"
          :project="current"
          :more="!!nextCursor"
          :previous="cursors.length > 1"
          @page="navigate"
          @refresh="refresh"
        />
      </RouterView>
    </main>
  </div>
</template>
