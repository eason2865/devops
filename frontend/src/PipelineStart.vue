<script lang="ts">
import type { TemplateKind } from './stages'

export interface PipelinePreset {
  id: string
  kind?: TemplateKind
  branches?: string[][][]
  target?: 'staging' | 'production'
}
</script>
<script setup lang="ts">
import { computed } from 'vue'
import {
  ArrowRight,
  FilePlus2,
  Layers,
  GitFork,
  PackageCheck,
  Rocket,
  FlaskConical,
  type LucideIcon,
} from '@lucide/vue'
import Modal from './Modal.vue'
import { label } from './navigation'

const props = defineProps<{ ciKind?: TemplateKind }>()
defineEmits<{ choose: [preset: PipelinePreset]; close: [] }>()
type Choice = PipelinePreset & { icon: LucideIcon; title: string; description: string }
const choices = computed<Choice[]>(() => {
  const kind = props.ciKind
  if (!kind)
    return [
      {
        id: 'staging',
        target: 'staging',
        icon: PackageCheck,
        title: '非生产环境部署|Non-production deployment',
        description:
          '选择一个环境，发布已验证的构建制品。|Deploy a verified build to one non-production environment.',
      },
      {
        id: 'promote',
        icon: GitFork,
        title: '多环境晋级|Progressive delivery',
        description:
          '先验证构建，再将同一版本晋级至生产。|Verify the build in a lower environment before promoting it to production.',
      },
      {
        id: 'production',
        target: 'production',
        icon: Rocket,
        title: '生产镜像发布|Production image',
        description:
          '使用已登记的镜像或已获许可的外部镜像。|Deploy a registered image or a permitted external image.',
      },
    ]
  const templates: Choice[] = []
  if (kind === 'site')
    templates.push(
      {
        id: 'site',
        kind,
        icon: Layers,
        title: '站点构建|Site build',
        description:
          '单元测试、站点打包、浏览器冒烟测试。|Run unit tests, bundle the site and smoke-test the page.',
        branches: [[['unit']], [['bundle']], [['browser']]],
      },
      {
        id: 'site-parallel',
        kind,
        icon: GitFork,
        title: '站点并行验证|Parallel site checks',
        description:
          '单元测试与「打包 → 浏览器冒烟测试」并行。|Run unit tests alongside a bundle → browser smoke test branch.',
        branches: [[['unit'], ['bundle', 'browser']]],
      },
    )
  if (kind === 'stack')
    templates.push(
      {
        id: 'stack',
        kind,
        icon: Layers,
        title: '前后端构建|Application build',
        description:
          '依次执行脚本检查、编译校验、接口校验和前后端构建。|Check scripts, code and contracts, then build the frontend and backend.',
        branches: ['guards', 'verify', 'contract', 'frontend', 'backend'].map((id) => [[id]]),
      },
      {
        id: 'stack-parallel',
        kind,
        icon: GitFork,
        title: '并行校验与构建|Parallel checks and builds',
        description:
          '三项校验并行，通过后前后端并行构建。|Run three checks in parallel, then build both components concurrently.',
        branches: [
          [['guards'], ['verify'], ['contract']],
          [['frontend'], ['backend']],
        ],
      },
    )
  if (kind === 'archive')
    templates.push({
      id: 'scripts',
      kind,
      icon: Layers,
      title: '脚本构建与测试|Build and test scripts',
      description:
        '依次执行仓库中的构建与测试脚本，归档构建输出。|Run the repository build and test scripts, then archive the build output.',
      branches: [[['build']], [['test']]],
    })
  templates.push(
    {
      id: 'go-tests',
      kind: 'archive',
      icon: FlaskConical,
      title: 'Go 测试|Go tests',
      description:
        '在仓库根目录或指定目录运行 go test ./...，仅用于 CI。|Run go test ./... at the root or in a subdirectory. CI only.',
      branches: [[['gotest']]],
    },
    {
      id: 'node-tests',
      kind: 'archive',
      icon: FlaskConical,
      title: 'Node.js 测试|Node.js tests',
      description:
        '在仓库根目录或指定目录运行 node --test，仅用于 CI。|Run node --test at the root or in a subdirectory. CI only.',
      branches: [[['nodetest']]],
    },
  )
  return templates
})
</script>
<template>
  <Modal
    class="pipeline-start"
    :title="label(ciKind ? '新建 CI 流水线|New CI pipeline' : '新建 CD 流水线|New CD pipeline')"
    :busy="false"
    error=""
    @close="$emit('close')"
  >
    <button
      class="choice blank"
      data-preset="blank"
      type="button"
      @click="
        $emit('choose', ciKind ? { id: 'blank', kind: 'archive', branches: [] } : { id: 'blank' })
      "
    >
      <FilePlus2 />
      <span
        ><strong>{{ label('空白自建|Start from scratch') }}</strong
        ><small>{{
          label(
            ciKind
              ? '从空画布添加任务和分支，仅用于 CI。|Add tasks and branches to a blank canvas. CI only.'
              : '自行添加环境并安排发布顺序。|Add environments in your own deployment order.',
          )
        }}</small></span
      >
      <ArrowRight />
    </button>
    <h3>{{ label('内置模板|Built-in templates') }}</h3>
    <button
      v-for="item in choices"
      :key="item.id"
      type="button"
      class="choice"
      :data-preset="item.id"
      @click="$emit('choose', item)"
    >
      <component :is="item.icon" />
      <span
        ><strong>{{ label(item.title) }}</strong
        ><small>{{ label(item.description) }}</small></span
      >
      <ArrowRight />
    </button>
  </Modal>
</template>
<style scoped>
.pipeline-start {
  width: min(580px, 95vw);
  max-height: 92dvh;
  padding: clamp(14px, 3vw, 22px);
}
.choice {
  width: 100%;
  display: grid;
  grid-template-columns: 22px minmax(0, 1fr) 18px;
  align-items: center;
  gap: 12px;
  padding: 12px 14px;
  white-space: normal;
  overflow-wrap: anywhere;
  text-align: left;
}
.choice + .choice {
  margin-top: 8px;
}
.blank {
  background: var(--subtle);
}
.choice svg {
  color: var(--link);
}
.choice:hover {
  border-color: var(--accent);
  background: var(--subtle);
}
small {
  display: block;
  color: var(--muted);
  font-weight: 400;
  margin-top: 3px;
}
h3 {
  font-size: 13px;
  margin: 18px 0 9px;
  color: var(--muted);
}
</style>
