import type { TaskOptions } from './api'
import { label } from './navigation'

export const stageSets = {
  stack: ['verify', 'contract', 'guards', 'backend', 'frontend'],
  site: ['unit', 'bundle', 'browser'],
  archive: ['build', 'test'],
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

export interface Pipeline {
  task_options?: Record<string, TaskOptions>
  id: string
  name: string
  archived: boolean
  kind: TemplateKind | 'unbound'
  version: string
  stages: string[]
  groups: string[][]
  group_names: string[]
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
  if (!tasks.every((task) => expected.includes(taskType(task)))) return false
  if (draft) return true
  if (kind === 'archive')
    return tasks.length > 0 && tasks.every((task) => tasks.includes(taskType(task)))
  return expected.every((task) => tasks.includes(task))
}

export function validGroups(kind: Pipeline['kind'], groups: string[][], draft = false) {
  if (groups.some((group) => !group.length || group.length > 3)) return false
  if (!validTasks(kind, groups.flat(), draft)) return false
  const lastBundle = groups.findLastIndex((group) =>
    group.some((task) => taskType(task) === 'bundle'),
  )
  const firstBrowser = groups.findIndex((group) =>
    group.some((task) => taskType(task) === 'browser'),
  )
  return firstBrowser < 0 || lastBundle < firstBrowser
}

export function validOrder(kind: Pipeline['kind'], order: string[]) {
  return validGroups(
    kind,
    order.map((stage) => [stage]),
  )
}
