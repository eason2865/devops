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
  'deployments',
  'reports',
  'services',
  'repositories',
  'clusters',
  'vms',
  'environments',
  'cd_pipelines',
  'home',
  'pipelines',
  'templates',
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
  templates: 'pipeline.view',
  artifacts: 'pipeline.view',
  reports: 'checks.view',
  releases: 'release.view',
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
        if (project && page === 'repositories')
          return (
            permits(project, 'project.manage') ||
            (permits(project, 'pipeline.run') && permits(project, 'pipeline.view'))
          )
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
