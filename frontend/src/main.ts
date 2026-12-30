import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import { searchable } from './searchable'
import App from './App.vue'
import Projects from './Projects.vue'
import Builds from './Builds.vue'
import Members from './Members.vue'
import Dashboard from './Dashboard.vue'
import ProjectVariables from './ProjectVariables.vue'
import ProjectTools from './ProjectTools.vue'
import { liveTools, releaseTools } from './navigation'
const Releases = () => import('./Releases.vue')
import './style.css'

let stopRestore: (() => void) | undefined
function restorePosition(saved: { left: number; top: number }) {
  // Cursor pages mount before their rows arrive. Wait until the requested
  // offset exists and stop immediately on another navigation or user scroll.
  if (saved.top <= document.documentElement.scrollHeight - innerHeight) return saved
  return new Promise<typeof saved | false>((resolve) => {
    const observer = new ResizeObserver(() => {
      if (saved.top <= document.documentElement.scrollHeight - innerHeight) finish(saved)
    })
    const cancel = () => finish(false)
    const events = ['wheel', 'touchstart', 'keydown', 'pointerdown']
    const timer = window.setTimeout(() => finish(saved), 2000)
    function finish(position: typeof saved | false) {
      observer.disconnect()
      clearTimeout(timer)
      events.forEach((event) => window.removeEventListener(event, cancel))
      stopRestore = undefined
      resolve(position)
    }
    events.forEach((event) => window.addEventListener(event, cancel, { passive: true }))
    stopRestore = cancel
    observer.observe(document.body)
  })
}

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/me/tokens',
      component: () => import('./PersonalTokens.vue'),
      meta: { tool: 'tokens', personal: true },
    },
    {
      path: '/messages',
      component: () => import('./MessageCenter.vue'),
      meta: { tool: 'messages', personal: true },
    },
    { path: '/home', redirect: '/projects' },
    { path: '/projects/:id/home', component: Dashboard, meta: { tool: 'home' } },
    {
      path: '/projects/:id/reports',
      component: () => import('./Checks.vue'),
      meta: { tool: 'reports' },
    },
    {
      path: '/projects/:id/deployments',
      component: () => import('./Deployments.vue'),
      meta: { tool: 'deployments' },
    },
    { path: '/:tool(users|roles|permissions|system)', component: () => import('./RolePolicy.vue') },
    { path: '/audit', component: () => import('./AuditLog.vue'), meta: { tool: 'audit' } },
    { path: '/projects/:id/todos', redirect: (to) => '/projects/' + to.params.id + '/inbox' },
    { path: '/workspace/todos', redirect: '/workspace/inbox' },
    { path: '/projects/:id/monitor', redirect: (to) => '/projects/' + to.params.id + '/home' },
    {
      path: '/projects/:id/templates',
      redirect: (to) => '/projects/' + to.params.id + '/pipelines',
    },
    { path: '/workspace/templates', redirect: '/workspace/pipelines' },
    { path: '/workspace/monitor', redirect: '/home' },
    { path: `/projects/:id/:tool(${releaseTools.join('|')})`, component: Releases },
    {
      path: '/projects/:id/release_plans',
      component: () => import('./ReleasePlans.vue'),
      meta: { tool: 'release_plans' },
    },
    { path: '/recent', redirect: '/projects' },
    { path: '/projects/:id/settings', redirect: '/projects' },
    {
      path: '/projects/:id/pipelines',
      component: () => import('./PipelineEditor.vue'),
      meta: { tool: 'pipelines' },
    },
    {
      path: '/projects/:id/cd_pipelines',
      component: () => import('./CDPipelines.vue'),
      meta: { tool: 'cd_pipelines' },
    },
    {
      path: '/projects/:id/:tool(clusters|vms|environments)',
      component: () => import('./Resources.vue'),
    },
    {
      path: '/projects/:id/services',
      component: () => import('./Services.vue'),
      meta: { tool: 'services' },
    },
    { path: '/runtime', component: () => import('./Services.vue'), meta: { tool: 'runtime' } },

    {
      path: `/workspace/:tool(${liveTools.join('|')})`,
      component: Projects,
      meta: { pick: true },
    },
    { path: '/projects', component: Projects, meta: { tool: 'projects' } },
    { path: '/projects/:id', redirect: (to) => to.path + '/home' },
    { path: '/projects/:id/runs', component: Builds, meta: { tool: 'runs' } },
    { path: '/projects/:id/variables', component: ProjectVariables, meta: { tool: 'variables' } },
    { path: '/projects/:id/members', component: Members, meta: { tool: 'members' } },
    {
      path: '/projects/:id/:tool(repositories|artifacts)',
      component: ProjectTools,
    },
    { path: '/:pathMatch(.*)*', redirect: '/home' },
  ],
  scrollBehavior(to, from, saved) {
    stopRestore?.()
    if (saved) return restorePosition(saved)
    if (
      to.path !== from.path ||
      (to.meta.tool === 'pipelines' && to.query.pipeline_id !== from.query.pipeline_id)
    )
      return { top: 0 }
  },
})

createApp(App).directive('searchable', searchable).use(router).mount('#app')
