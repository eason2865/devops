import {
  BookCheck,
  Boxes,
  Braces,
  CodeXml,
  FileCode2,
  FileCheck2,
  FlaskConical,
  MonitorCheck,
  Package,
  PanelsTopLeft,
  Terminal,
  type LucideIcon,
} from '@lucide/vue'
import { taskType, validBranches, type Pipeline } from './stages'

export const categories = {
  all: '全部|All',
  script: '脚本|Scripts',
  build: '构建|Build',
  test: '测试|Test',
  check: '检查|Checks',
}
type Task = {
  category: Exclude<keyof typeof categories, 'all'>
  icon: LucideIcon
  description: string
}
export const tasks: Record<string, Task> = {
  shell: {
    category: 'script',
    icon: Terminal,
    description: '执行所选仓库中的 .sh 脚本。|Run a .sh script from the selected repository.',
  },
  python: {
    category: 'script',
    icon: FileCode2,
    description: '执行所选仓库中的 .py 脚本。|Run a .py script from the selected repository.',
  },
  node: {
    category: 'script',
    icon: CodeXml,
    description: '执行所选仓库中的 .mjs 脚本。|Run a .mjs script from the selected repository.',
  },
  gotest: {
    category: 'test',
    icon: FlaskConical,
    description: '在指定目录执行 go test ./...。|Run go test ./... in a repository directory.',
  },
  nodetest: {
    category: 'test',
    icon: FlaskConical,
    description: '在指定目录执行 node --test。|Run node --test in a repository directory.',
  },
  files: {
    category: 'check',
    icon: FileCheck2,
    description:
      '确认仓库中的指定文件存在且非空。|Check that a repository file exists and is not empty.',
  },
  verify: {
    category: 'check',
    icon: FileCheck2,
    description:
      '校验 Go 模块，执行 vet、编译和前端类型检查。|Verify modules, run Go vet and build, and check Vue types.',
  },
  guards: {
    category: 'check',
    icon: Braces,
    description: '检查 Python、Bash 和 Shell 脚本语法。|Validate Python, Bash and shell syntax.',
  },
  contract: {
    category: 'check',
    icon: BookCheck,
    description: '核对 API 路由，验证 MCP 契约导出。|Check API routes and validate the MCP export.',
  },
  backend: {
    category: 'build',
    icon: Boxes,
    description:
      '编译 Go 服务端和 Worker 共用的二进制文件。|Compile the Go binary shared by the API and Worker.',
  },
  frontend: {
    category: 'build',
    icon: PanelsTopLeft,
    description:
      '按锁文件安装依赖并构建前端产物。|Install locked packages and build the web application.',
  },
  build: {
    category: 'build',
    icon: Package,
    description:
      '执行 .devops/build.sh、.py 或 .mjs 中唯一的构建脚本。|Run exactly one .devops/build script (.sh, .py or .mjs).',
  },
  test: {
    category: 'test',
    icon: FlaskConical,
    description:
      '执行 .devops/test.sh、.py 或 .mjs 中唯一的测试脚本。|Run exactly one .devops/test script (.sh, .py or .mjs).',
  },
  unit: {
    category: 'test',
    icon: FlaskConical,
    description: '使用 node --test 执行仓库中的测试。|Run repository tests with node --test.',
  },
  bundle: {
    category: 'build',
    icon: Package,
    description: '执行 build.mjs 生成站点页面。|Use build.mjs to generate the site.',
  },
  browser: {
    category: 'test',
    icon: MonitorCheck,
    description: '对打包后的页面执行 smoke.cjs。|Run smoke.cjs against the bundled page.',
  },
}

export interface Column {
  name: string
  branches: string[][]
}

export type Position =
  | { index: number; mode: 'stage' | 'parallel' }
  | { index: number; mode: 'serial'; branch: number; offset: number }

export function nextTask(columns: Column[], type: string) {
  const used = new Set(columns.flatMap((column) => column.branches.flat()))
  if (!used.has(type)) return type
  let copy = 2
  while (used.has(type + '.' + copy)) copy++
  return type + '.' + copy
}

function withoutTask(columns: Column[], task: string) {
  return columns.map((column) => ({
    ...column,
    branches: column.branches.map((lane) => lane.filter((id) => id !== task)),
  }))
}

function compact(columns: Column[]) {
  return columns
    .map((column) => ({
      ...column,
      branches: column.branches.filter((lane) => lane.length),
    }))
    .filter((column) => column.branches.length)
}

export function removeTask(columns: Column[], id: string) {
  const next = compact(withoutTask(columns, id))
  let promoted: string | undefined
  if (taskType(id) === id) {
    // Keep the canonical ID used by hooks and output collection.
    for (const lane of next.flatMap((column) => column.branches)) {
      const i = lane.findIndex((task) => taskType(task) === id)
      if (i >= 0) {
        promoted = lane[i]
        lane[i] = id
        break
      }
    }
  }
  return { columns: next, promoted }
}

export function placeTask(
  kind: Pipeline['kind'],
  columns: Column[],
  task: string,
  target: Position,
) {
  const { index, mode } = target
  if (index < 0 || index > columns.length) return
  // Keep empty lanes and stages until insertion so targets use the original canvas indexes.
  const next = withoutTask(columns, task)
  if (mode === 'stage') {
    const original = columns.find((column) => column.branches.some((lane) => lane.includes(task)))
    next.splice(index, 0, {
      name: original?.branches.flat().length === 1 ? original.name : '',
      branches: [[task]],
    })
  } else if (mode === 'serial') {
    const { branch, offset } = target
    const before = columns[index]?.branches[branch]
    if (!before || offset < 0 || offset > before.length) return
    const source = before.indexOf(task)
    const at = source >= 0 && source < offset ? offset - 1 : offset
    next[index].branches[branch].splice(at, 0, task)
  } else {
    if (!next[index]) return
    next[index].branches.push([task])
  }
  const result = compact(next)
  if (
    validBranches(
      kind,
      result.map((c) => c.branches),
      true,
    ) &&
    JSON.stringify(result) !== JSON.stringify(columns)
  )
    return result
}

export function moveColumn(kind: Pipeline['kind'], columns: Column[], from: number, to: number) {
  if (from < 0 || from >= columns.length || to < 0 || to >= columns.length || from === to) return
  const next = columns.slice()
  next.splice(to, 0, ...next.splice(from, 1))
  if (
    validBranches(
      kind,
      next.map((c) => c.branches),
      true,
    )
  )
    return next
}
