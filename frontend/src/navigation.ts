import { permits } from './api'
import { groups } from './modules'
import type { Project, User } from './api'
import { locale } from './i18n'

export function label(pair: string) {
  const [zh, en] = pair.split('|')
  return locale.value === 'en' ? (en ?? zh) : zh
}

export const releaseTools = ['releases', 'requests', 'inbox', 'history']
export const liveTools = [
  ...releaseTools,
  'release_plans',
  'deployments',
  'reports',
  'services',
  'repositories',
  'variables',
  'clusters',
  'vms',
  'environments',
  'cd_pipelines',
  'home',
  'pipelines',
  'artifacts',
  'members',
  'runs',
]
export const adminTools = ['runtime', 'users', 'roles', 'permissions', 'system', 'audit']
const required: Record<string, string> = {
  services: 'monitor.view',
  members: 'members.view',
  pipelines: 'pipeline.view',
  runs: 'pipeline.view',
  artifacts: 'pipeline.view',
  reports: 'checks.view',
  releases: 'release.view',
  release_plans: 'release.view',
  history: 'release.view',
  requests: 'release.view',
  deployments: 'deployments.view',
}
export function menuFor(user: User, project?: Project) {
  return groups.flatMap(([icon, name, items]) => {
    if (icon === 'Settings' && !user.is_admin) return []
    const links = Object.entries(items)
      .filter(([page]) => {
        if (!project && liveTools.includes(page)) return false
        if (project && ['repositories', 'variables'].includes(page))
          return permits(project, 'project.manage') || permits(project, 'pipeline.view')
        if (project && ['clusters', 'vms', 'environments'].includes(page))
          return ['project.manage', 'release.view', 'deployments.view'].some((k) =>
            permits(project, k),
          )
        if (project && page === 'cd_pipelines')
          return ['release.create', 'release.view', 'deployments.view'].some((k) =>
            permits(project, k),
          )
        if (page === 'inbox') return !!project && permits(project, 'release.approve')
        if (project && required[page]) return permits(project, required[page])
        return true
      })
      .map(([id, text]) => ({ id, text }))
    return links.length ? [{ icon, name, links }] : []
  })
}
export function destination(page: string, project?: Project) {
  const base = project ? '/projects/' + project.id : ''
  if (page === 'projects') return '/projects'
  if (page === 'home') return base + '/home'
  if (adminTools.includes(page)) return '/' + page
  if (liveTools.includes(page)) return (base || '/workspace') + '/' + page
  return '/home'
}

// Global pages have no implicit project. Only offer destinations reachable
// in at least one project and let the user choose the actual scope.
export function globalMenu(user: User, projects: Project[]) {
  const visible = new Set<string>()
  for (const project of projects) {
    for (const group of menuFor(user, project)) for (const link of group.links) visible.add(link.id)
  }
  if (!projects.length) return menuFor(user)
  return groups.flatMap(([icon, name, items]) => {
    const links = Object.entries(items)
      .filter(([id]) => visible.has(id))
      .map(([id, text]) => ({ id, text }))
    return links.length ? [{ icon, name, links }] : []
  })
}
