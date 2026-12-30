<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Download, GitFork } from '@lucide/vue'
import { label } from './navigation'
import { stageName } from './stages'

const props = defineProps<{ kind: string; stages: string[] }>()
const stage = ref(props.stages[0])
const mode = ref('full')
const file = ref('pipeline.json')
const archive = computed(() => props.kind === 'archive')
const owner = computed(() => ['build', 'test'].find((id) => props.stages.includes(id)))
watch(
  () => props.stages,
  (stages) => {
    if (!stages.includes(stage.value)) stage.value = stages[0]
  },
)

const files = computed<Record<string, string>>(() => {
  const site = props.kind === 'site'
  const scripts: Record<string, string> = {}
  if (archive.value) {
    if (props.stages.includes('build'))
      scripts['build.sh'] = 'set -eu\ncksum .devops/build.sh > "$DEVOPS_ARTIFACT"\n'
    if (props.stages.includes('test'))
      scripts['test.sh'] = 'set -eu\nnode --test > "$DEVOPS_ARTIFACT"\n'
  }
  const required = archive.value
    ? ['.devops/steps/syntax.sh', '.devops/pipeline.json']
    : site
      ? ['build.mjs', 'smoke.cjs']
      : ['scripts/build.sh', 'deploy/k8s/init.sh']
  const config = {
    parameters: { MODE: { choices: ['quick', 'full'], default: 'quick' } },
    inputs: { MODE: mode.value },
    before: {
      [stage.value]: [
        { name: 'files', script: 'files.py', pass: ['MODE'] },
        {
          parallel: [
            { name: 'syntax', script: 'syntax.sh', timeout: 30 },
            { name: 'extra', script: 'extra.sh', when: { MODE: 'full' }, timeout: 30 },
          ],
        },
      ],
    },
  }
  return {
    ...scripts,
    'pipeline.json': JSON.stringify(config, null, 2) + '\n',
    'steps/files.py': [
      'import os',
      'from pathlib import Path',
      '',
      'files = ' + JSON.stringify(required),
      'if os.environ["DEVOPS_PARAM_MODE"] == "quick":',
      '    files = files[:1]',
      'for name in files:',
      '    if not Path(name).is_file():',
      '        raise SystemExit(1)',
      '',
    ].join('\n'),
    'steps/syntax.sh': (site ? 'node --check ' : 'bash -n ') + required[0] + '\n',
    'steps/extra.sh': archive.value
      ? 'python3 -m json.tool .devops/pipeline.json >/dev/null\n'
      : (site ? 'node --check ' : 'sh -n ') + required[1] + '\n',
  }
})
watch(files, (items) => {
  if (!Object.hasOwn(items, file.value)) file.value = 'pipeline.json'
})
const url = computed(
  () => 'data:text/plain;charset=utf-8,' + encodeURIComponent(files.value[file.value]),
)
</script>

<template>
  <details class="steps">
    <summary>
      <GitFork />{{
        label(
          archive
            ? '仓库脚本、前置检查与参数|Repository scripts, checks and parameters'
            : '自定义步骤与参数|Custom steps and parameters',
        )
      }}
    </summary>
    <div class="content">
      <p v-if="archive && owner">
        {{
          label(
            '主仓库的 .devops/ 中需为所选的 build 或 test 提供同名脚本，扩展名为 .sh、.py 或 .mjs。下方示例使用 Shell 脚本，pipeline.json 和 steps/ 为可选前置检查。|Provide one matching .sh, .py or .mjs script under .devops/ in the primary repository for each selected build or test task. The sample uses shell scripts. The pre-checks in pipeline.json and steps/ are optional.',
          )
        }}
        {{
          label(
            '本次由以下任务将非空文件写入 $DEVOPS_ARTIFACT，最大 1 MiB。|The following task must write a nonempty file of at most 1 MiB to $DEVOPS_ARTIFACT.',
          )
        }}
        <code>{{ owner }}</code>
      </p>
      <p v-else>
        <template v-if="archive">
          {{
            label(
              '仅使用通用任务时会自动归档摘要报告，无需提供 build 或 test 脚本。|When using only shared tasks, a summary report is archived automatically. No build or test script is needed.',
            )
          }}
        </template>
        {{
          label(
            '在受信任的 Git 仓库中添加前置检查。将下面四个示例文件放入 .devops/，审核提交后同步源码。画布保存编排与任务配置，不会写入 Git。|Add checks in a trusted Git repository. Save all four sample files under .devops/, review the commit and sync the source. Saving the layout and task settings does not write to Git.',
          )
        }}
      </p>
      <div class="options">
        <label
          >{{ label('示例插入位置|Run example before') }}
          <select v-searchable v-model="stage" name="before">
            <option v-for="name in stages" :key="name" :value="name">
              {{ stageName(name) }} · {{ name }}
            </option>
          </select></label
        >
        <label
          >{{ label('示例参数|Sample input') }} · MODE
          <select v-searchable v-model="mode" name="mode">
            <option value="quick">quick</option>
            <option value="full">full</option>
          </select></label
        >
      </div>
      <div class="flow">
        <span>files</span> →
        <span>{{
          mode === 'full'
            ? label('并行执行 syntax 与 extra|syntax and extra in parallel')
            : label('执行 syntax，跳过 extra|syntax only, extra skipped')
        }}</span>
        → <span>{{ stageName(stage) }}</span>
      </div>
      <div class="files">
        <select v-searchable v-model="file" name="file" :aria-label="label('示例文件|Sample file')">
          <option v-for="(_, path) in files" :key="path" :value="path">.devops/{{ path }}</option>
        </select>
        <a :href="url" :download="file.split('/').at(-1)"
          ><Download />{{ label('下载当前文件|Download file') }}</a
        >
      </div>
      <pre tabindex="0" :aria-label="file">{{ files[file] }}</pre>
      <small>{{
        label(
          '步骤只在构建 Job 内执行。各自使用独立源码副本，失败将阻断构建。参数值随 Git 提交保存，请勿填入密钥。|Checks run on independent source copies in the build Job. A failed check stops the build. Inputs are versioned in Git. Never include secrets.',
        )
      }}</small>
    </div>
  </details>
</template>

<style scoped>
.steps {
  border-top: 1px solid var(--line);
  margin-top: 14px;
  font-size: 13px;
}
.steps summary {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 4px;
  font-weight: 600;
  color: var(--link);
}
.steps summary::after {
  margin-left: auto;
  flex: none;
}
.content {
  display: grid;
  gap: 12px;
  grid-template-columns: minmax(0, 1fr);
  padding-top: 6px;
}
.options {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 300px), 1fr));
  gap: 10px;
}
select {
  width: 100%;
  min-width: 0;
  text-overflow: ellipsis;
}
.options label {
  min-width: 0;
  display: grid;
  gap: 4px;
}
.flow,
.files,
a {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.files select {
  flex: 1 1 240px;
  max-width: 360px;
}
.flow span {
  padding: 4px 8px;
  border-radius: 6px;
  background: var(--active);
  color: var(--active-text);
}
pre {
  margin: 0;
  max-height: min(38dvh, 320px);
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  padding: 14px;
  border-radius: 8px;
  background: var(--subtle);
  font-size: 12px;
}
</style>
