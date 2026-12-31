import { permits, type Project, type RunAccess, type TaskOptions } from './api'
import { actionErrors } from './errorMessages'
import { translateError } from './i18n'
import { label } from './navigation'

export const stageSets = {
  stack: ['verify', 'contract', 'guards', 'backend', 'frontend'],
  site: ['unit', 'bundle', 'browser'],
  archive: ['build', 'test'],
}

// Template gates and user-configurable tasks share the same instance IDs.
export const atomicPaths: Record<string, string> = {
  shell: '.sh',
  python: '.py',
  node: '.mjs',
  gotest: 'directory',
  nodetest: 'directory',
  files: 'file',
}

export function validTaskPath(type: string, path: string) {
  const rule = atomicPaths[type]
  if (!path) return rule === 'directory'
  return (
    path.length <= 200 &&
    path
      .split('/')
      .every((part) => /^[a-zA-Z0-9_.-]+$/.test(part) && !['.', '..', '.sources'].includes(part)) &&
    (rule === 'directory' || rule === 'file' || path.endsWith(rule))
  )
}

export type TemplateKind = keyof typeof stageSets
export const templateNames: Record<TemplateKind, string> = {
  site: 'Site',
  stack: 'Kubernetes CI',
  archive: 'Archive CI',
}
export const archiveRef = 'local-archive@1'
export const archiveNotice =
  '仅用于 CI。可下载包含 artifact.bin 的 ZIP，不支持直接发布。|CI only. Download the ZIP containing artifact.bin. Direct releases are unavailable.'

const names: Record<string, string> = {
  shell: 'Shell 脚本|Shell script',
  python: 'Python 脚本|Python script',
  node: 'Node.js 脚本|Node.js script',
  gotest: 'Go 测试|Go tests',
  nodetest: 'Node.js 测试|Node.js tests',
  files: '文件检查|File check',
  prepare: '准备源码|Prepare source',
  archive: '归档制品|Archive artifact',
  verify: 'Go 校验与前端类型检查|Go checks and frontend types',
  contract: 'OpenAPI 校验与 MCP 导出|OpenAPI validation and MCP export',
  guards: '脚本语法检查|Script syntax checks',
  backend: '后端构建|Build backend',
  // Archived runs may still contain the two pre-unification stages.
  api: 'API 镜像构建|Build API image',
  worker: 'Worker 镜像构建|Build worker image',
  frontend: '前端构建|Build frontend',
  unit: '单元测试|Unit tests',
  build: '构建脚本|Build script',
  test: '测试脚本|Test script',
  bundle: '站点打包|Bundle site',
  browser: '浏览器冒烟测试|Browser smoke test',
}

export const maxTasks = 24

// The unsuffixed ID is the required task. Extra copies keep stable IDs when moved.
export function taskType(stage: string) {
  return stage.replace(/\.(?:[2-9]|[1-9]\d)$/, '')
}

export function stageName(stage: string) {
  const type = taskType(stage)
  if (!Object.hasOwn(names, type)) return stage
  return label(names[type]) + (stage === type ? '' : ' #' + stage.slice(type.length + 1))
}

export function taskName(stage: string, options?: Record<string, TaskOptions>) {
  const custom = options?.[stage]?.name
  // Freezing project defaults fills unconfigured task names with their instance IDs.
  if (!custom || custom === stage) return stageName(stage)
  const type = taskType(stage)
  return custom + (type === stage ? '' : ' #' + stage.slice(type.length + 1))
}

export interface Pipeline extends RunAccess {
  can_edit?: boolean
  edit_restricted?: boolean
  task_options?: Record<string, TaskOptions>
  id: string
  name: string
  archived: boolean
  source_required?: boolean
  kind: TemplateKind | 'unbound'
  version: string
  stages: string[]
  groups: string[][]
  branches?: string[][][]
  group_names: string[]
}

export function mayEditPipeline(p: Pipeline, project: Project) {
  return !p.archived && p.can_edit !== false && permits(project, 'pipeline.edit')
}

export function editAccessNote(p: Pipeline, project: Project) {
  if (!p.id || p.archived || !permits(project, 'pipeline.edit')) return ''
  if (p.can_edit === false) return translateError(actionErrors.ci_edit_forbidden)
  return p.edit_restricted ? label('仅限指定成员编辑|Restricted edit access') : ''
}

export function runAccessNote(access: RunAccess, projectRun: boolean) {
  if (projectRun && access.can_run === false) return translateError(actionErrors.ci_run_forbidden)
  if (access.run_restricted) return label('仅限指定成员运行|Restricted run access')
  return projectRun ? '' : label('缺少项目运行权限|Project run permission required')
}

export function pipelineName(id?: string, name?: string) {
  return !id || id === 'default' ? label('默认流水线|Default pipeline') : name || '#' + id
}
export function stageTitle(index: number, title?: string) {
  return title?.trim() || label('阶段 |Stage ') + (index + 1)
}
function validTasks(kind: Pipeline['kind'], tasks: string[], draft: boolean) {
  if (kind === 'unbound' || !Object.hasOwn(stageSets, kind)) return false
  if (tasks.length > maxTasks || new Set(tasks).size !== tasks.length) return false
  const expected = stageSets[kind]
  if (
    !tasks.every(
      (task) => expected.includes(taskType(task)) || Object.hasOwn(atomicPaths, taskType(task)),
    )
  )
    return false
  if (draft) return true
  if (!tasks.length || !tasks.every((task) => tasks.includes(taskType(task)))) return false
  return kind === 'archive' || expected.every((task) => tasks.includes(task))
}

// Before branch chains, every task in a group was a separate lane.
export function branchesFor({ branches, groups }: Pick<Pipeline, 'branches' | 'groups'>) {
  return branches?.length ? branches : groups.map((group) => group.map((id) => [id]))
}

export function validBranches(kind: Pipeline['kind'], branches: string[][][], draft = false) {
  if (
    branches.some(
      (stage) => !stage.length || stage.length > 3 || stage.some((lane) => !lane.length),
    )
  )
    return false
  if (!validTasks(kind, branches.flat(2), draft)) return false
  if (kind !== 'site') return true
  // A browser can only depend on an earlier stage or an earlier task in its own branch.
  const positions = branches.flatMap((stage, index) =>
    stage.flatMap((lane, branch) =>
      lane.map((task, order) => ({ type: taskType(task), index, branch, order })),
    ),
  )
  const bundles = positions.filter((task) => task.type === 'bundle')
  return positions
    .filter((task) => task.type === 'browser')
    .every((test) =>
      bundles.every(
        (build) =>
          build.index < test.index ||
          (build.index === test.index && build.branch === test.branch && build.order < test.order),
      ),
    )
}

export function validGroups(kind: Pipeline['kind'], groups: string[][], draft = false) {
  return validBranches(kind, branchesFor({ groups }), draft)
}

export function validOrder(kind: Pipeline['kind'], order: string[]) {
  return validGroups(
    kind,
    order.map((stage) => [stage]),
  )
}
