<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { Plus, Trash2, X } from '@lucide/vue'
import type { TaskOptions } from './api'
import Modal from './Modal.vue'
import TaskArtifacts from './TaskArtifacts.vue'
import { maxInputs, producesFile } from './taskArtifacts'
import { label } from './navigation'
import { tasks } from './pipelineTasks'
import { atomicPaths, stageName, taskType, validTaskPath } from './stages'

const props = defineProps<{
  task: string
  options?: TaskOptions
  allOptions: Record<string, TaskOptions>
  upstream: string[]
  archiveOutput: boolean
  removalBlock?: string
  readonly: boolean
  adding?: boolean
  aliases: string[]
}>()
const emit = defineEmits<{ close: []; remove: []; apply: [options?: TaskOptions] }>()
const type = taskType(props.task)
const rule = atomicPaths[type]
const directory = rule === 'directory'
const source = ref(props.options?.source_alias ?? '')
const unavailable = computed(() => source.value && !props.aliases.includes(source.value))
const path = ref(props.options?.path ?? '')
const inputs = ref([...(props.options?.inputs ?? [])])
const pathValid = computed(() => !rule || validTaskPath(type, path.value))
const name = ref(props.options?.name ?? stageName(type))
const timeout = ref<number | ''>(props.options?.timeout_seconds ?? 900)
const automaticTests = ['unit', 'nodetest', 'gotest'].includes(type)
const collectCoverage = ref(props.options?.min_coverage !== undefined)
const minimum = ref<number | ''>(props.options?.min_coverage ?? 0)
const coverageValid = computed(
  () =>
    !collectCoverage.value ||
    (typeof minimum.value === 'number' &&
      Number.isInteger(minimum.value) &&
      minimum.value >= 0 &&
      minimum.value <= 100),
)
let seq = 0
const params = ref(
  Object.entries(props.options?.parameters ?? {}).map(([key, value]) => ({
    id: ++seq,
    key,
    value,
  })),
)
const list = ref<HTMLElement>()
const nameValid = computed(
  () =>
    name.value.trim().length > 0 &&
    [...name.value.trim()].length <= 64 &&
    !/[\p{Cc}\u2028\u2029]/u.test(name.value),
)
const timeValid = computed(
  () =>
    typeof timeout.value === 'number' &&
    Number.isInteger(timeout.value) &&
    timeout.value >= 1 &&
    timeout.value <= 900,
)
const issues = computed(() =>
  params.value.map(({ key, value }) => {
    if (!/^CI_[A-Z][A-Z0-9_]{0,31}$/.test(key))
      return label(
        '以 CI_ 和大写字母开头，之后最多 31 个大写字母、数字或下划线。|Use CI_ and an uppercase letter, then up to 31 uppercase letters, digits or underscores.',
      )
    if (/(PASSWORD|PASSWD|SECRET|TOKEN|CREDENTIAL|PRIVATE_KEY|API_KEY)/i.test(key))
      return label('不能使用敏感参数名。|Sensitive parameter names are not allowed.')
    if (params.value.filter((item) => item.key === key).length > 1)
      return label('参数名重复。|Duplicate parameter name.')
    if ([...value].length > 256 || /[\p{Cc}\u2028\u2029]/u.test(value))
      return label('请填写不超过 256 个字符的单行值。|Use up to 256 characters on one line.')
    return ''
  }),
)
const valid = computed(
  () =>
    nameValid.value &&
    timeValid.value &&
    coverageValid.value &&
    pathValid.value &&
    inputs.value.length <= maxInputs &&
    inputs.value.every((id, i, ids) => props.upstream.includes(id) && ids.indexOf(id) === i) &&
    !unavailable.value &&
    params.value.length <= 16 &&
    !issues.value.some(Boolean),
)
async function add() {
  if (props.readonly || params.value.length >= 16) return
  params.value.push({ id: ++seq, key: 'CI_', value: '' })
  await nextTick()
  const input = list.value?.querySelectorAll<HTMLInputElement>('[name=parameter_key]')
  input?.[input.length - 1]?.focus()
}
function apply() {
  if (props.readonly || !valid.value) return
  emit('apply', {
    ...(rule && source.value ? { source_alias: source.value } : {}),
    ...(rule && path.value ? { path: path.value } : {}),
    ...(inputs.value.length ? { inputs: inputs.value } : {}),
    ...(collectCoverage.value ? { min_coverage: Number(minimum.value) } : {}),
    name: name.value.trim(),
    timeout_seconds: Number(timeout.value),
    parameters: Object.fromEntries(params.value.map((row) => [row.key, row.value])),
  })
}
</script>

<template>
  <Modal
    class="task-editor"
    :title="
      label(
        readonly
          ? '任务详情|Task details'
          : adding
            ? '配置任务|Configure task'
            : '编辑任务|Edit task',
      )
    "
    :busy="false"
    error=""
    @close="$emit('close')"
  >
    <form @submit.prevent="apply">
      <div class="task-grid">
        <div class="task-info">
          <span class="type"><component :is="tasks[type].icon" />{{ stageName(task) }}</span>
          <code>{{ task }}</code>
          <p>{{ label(tasks[type].description) }}</p>
          <label
            >{{ label('任务名称|Task name') }}
            <input
              name="task_name"
              required
              autofocus
              v-model="name"
              :readonly
              :aria-invalid="!nameValid"
              maxlength="64"
            />
          </label>
          <small v-if="!nameValid" class="danger">{{
            label('请填写 1 至 64 个字符的任务名称。|Enter a name of 1 to 64 characters.')
          }}</small>
          <template v-if="rule">
            <label>
              {{ label('源码仓库|Repository') }}
              <select
                name="source_alias"
                v-searchable
                v-model="source"
                :disabled="readonly"
                :aria-invalid="!!unavailable"
              >
                <option value="">{{ label('主仓库|Primary repository') }}</option>
                <option v-if="unavailable" :value="source" disabled>
                  {{ source }} · {{ label('不可用|Unavailable') }}
                </option>
                <option v-for="alias in aliases" :key="alias" :value="alias">{{ alias }}</option>
              </select>
            </label>
            <small v-if="unavailable" role="alert" class="danger">
              {{
                label(
                  '请核对附加仓库配置，或选择可用的仓库。|Check the additional repositories or select an available repository.',
                )
              }}
            </small>
            <label>
              {{
                label(
                  directory
                    ? '执行目录|Working directory'
                    : rule === 'file'
                      ? '文件路径|File path'
                      : '脚本路径|Script path',
                )
              }}
              <input
                name="path"
                v-model="path"
                :readonly
                :required="!directory"
                :aria-invalid="!!path && !pathValid"
                :placeholder="
                  directory
                    ? label('留空使用仓库根目录|Leave blank for repository root')
                    : rule === 'file'
                      ? 'README.md'
                      : 'scripts/check' + rule
                "
                maxlength="200"
                autocomplete="off"
                spellcheck="false"
              />
            </label>
            <small v-if="path && !pathValid" class="danger" role="alert">
              <template v-if="rule.startsWith('.') && !path.endsWith(rule)">
                {{ label('脚本扩展名必须为 |Expected script extension ') }}<code>{{ rule }}</code>
              </template>
              <template v-else>
                {{
                  label(
                    '使用相对路径。路径段只支持英文字母、数字、点、下划线和短横线，不能为 .、.. 或 .sources。|Use a relative path with ASCII letters, digits, dots, underscores and hyphens. Exclude the segments ., .. and .sources.',
                  )
                }}
              </template>
            </small>
            <small>{{
              label(
                '路径相对于所选仓库根目录。各任务在独立副本中运行。|Paths are relative to the selected repository root. Each task runs in its own checkout.',
              )
            }}</small>
          </template>
          <small v-if="producesFile(task)">
            {{ label('可将 JUnit XML 写入 |For test results, write JUnit XML to ')
            }}<code>$DEVOPS_JUNIT</code
            >{{
              label(
                '。用例失败或报告无效时任务失败。|. Failing cases or an invalid report fail this task.',
              )
            }}
          </small>
          <small v-else-if="automaticTests">{{
            label(
              '自动收集测试用例，运行后可在「质量报告 → 测试结果」查看。|Test cases appear automatically in Quality reports → Test results.',
            )
          }}</small>
        </div>
        <div class="settings">
          <label
            >{{ label('超时时间（秒）|Timeout (seconds)') }}
            <input
              name="timeout_seconds"
              type="number"
              required
              min="1"
              max="900"
              step="1"
              :readonly
              :aria-invalid="!timeValid"
              v-model.number="timeout"
            />
          </label>
          <small :class="{ danger: !timeValid }">{{
            label('请输入 1 至 900 的整数。|Enter a whole number from 1 to 900.')
          }}</small>
          <div v-if="automaticTests || producesFile(task)" class="coverage-setting">
            <label>
              <input
                type="checkbox"
                name="collect_coverage"
                :disabled="readonly"
                v-model="collectCoverage"
              />
              {{ label('检查覆盖率|Check coverage') }}
            </label>
            <label v-if="collectCoverage">
              {{ label('最低覆盖率 (%)|Minimum (%)') }}
              <input
                name="min_coverage"
                type="number"
                required
                min="0"
                max="100"
                step="1"
                :readonly
                :aria-invalid="!coverageValid"
                v-model.number="minimum"
              />
            </label>
            <small v-if="!coverageValid" class="danger" role="alert">{{
              label('请输入 0 至 100 的整数。|Enter a whole number from 0 to 100.')
            }}</small>
            <small v-if="collectCoverage">
              <template v-if="automaticTests">{{
                label(
                  type === 'gotest'
                    ? '自动采集 Go 语句覆盖率。|Go statement coverage is collected automatically.'
                    : '自动采集 LCOV 行覆盖率。|LCOV line coverage is collected automatically.',
                )
              }}</template>
              <template v-else>
                {{
                  label(
                    '脚本须将 Go profile、LCOV、Cobertura XML 或 JaCoCo XML 写入 |Write a Go profile, LCOV, Cobertura XML or JaCoCo XML report to ',
                  )
                }}<code>$DEVOPS_COVERAGE</code>{{ label('，上限 4 MiB。| (up to 4 MiB).') }}
              </template>
              {{
                label(
                  '覆盖率未达标或报告无效时任务失败。设为 0 仍须提供报告。|Low coverage or an invalid report fails the task. A report is required even at 0%.',
                )
              }}
            </small>
          </div>
          <TaskArtifacts
            v-model="inputs"
            :task
            :options="allOptions"
            :upstream
            :archive-output
            :readonly
          />
          <div class="params-heading">
            <strong>{{ label('任务参数|Task parameters') }} · {{ params.length }}/16</strong>
            <button
              v-if="!readonly"
              class="text add-param"
              type="button"
              :disabled="params.length >= 16"
              @click="add"
            >
              <Plus />{{ label('添加参数|Add parameter') }}
            </button>
          </div>
          <small>{{
            label(
              '请勿填写敏感值。任务参数覆盖同名项目变量，合并后每个任务最多 16 个参数。|Do not enter secrets. Task parameters override matching project variables. Each task allows up to 16 parameters after merging.',
            )
          }}</small>
          <div ref="list">
            <div class="param" v-for="(row, index) of params" :key="row.id">
              <input
                v-model="row.key"
                name="parameter_key"
                :aria-label="label('参数名 |Parameter name ') + (index + 1)"
                :readonly
                :aria-invalid="!!issues[index]"
                placeholder="CI_MODE"
                required
                maxlength="35"
                autocomplete="off"
                spellcheck="false"
              />
              <input
                v-model="row.value"
                name="parameter_value"
                :aria-label="label('参数值 |Parameter value ') + (index + 1)"
                :readonly
                :placeholder="label('参数值|Value')"
                maxlength="256"
                autocomplete="off"
              />
              <button
                v-if="!readonly"
                class="icon"
                type="button"
                :aria-label="label('移除参数 |Remove parameter ') + (index + 1)"
                @click="params.splice(index, 1)"
              >
                <X />
              </button>
              <small class="danger" v-if="issues[index]" role="alert">{{ issues[index] }}</small>
            </div>
          </div>
        </div>
      </div>
      <small v-if="removalBlock && !adding && !readonly">{{ removalBlock }}</small>
      <div class="commands" v-if="!readonly">
        <button
          type="button"
          class="text danger remove-task"
          :disabled="!!removalBlock"
          :title="removalBlock"
          v-if="!adding"
          @click="$emit('remove')"
        >
          <Trash2 />{{ label('删除任务|Delete task') }}
        </button>
        <button type="button" class="text" v-if="options && !rule" @click="$emit('apply')">
          {{ label('恢复默认|Restore defaults') }}
        </button>
        <div class="actions">
          <button type="button" @click="$emit('close')">{{ label('取消|Cancel') }}</button>
          <button type="submit" class="primary apply-task" :disabled="!valid">
            {{ label('应用到画布|Apply to canvas') }}
          </button>
        </div>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.task-editor {
  width: min(810px, 96vw);
  max-height: 94dvh;
  padding: clamp(14px, 3vw, 24px);
}
.task-grid {
  display: grid;
  grid-template-columns: minmax(0, 0.92fr) minmax(0, 1.4fr);
  gap: 22px;
}
.task-info {
  background: var(--subtle);
  padding: 16px;
  border-radius: 10px;
  align-self: start;
}
.type {
  display: flex;
  align-items: center;
  gap: 10px;
  font-weight: 650;
  color: var(--link);
}
code {
  display: block;
  font-size: 12px;
  color: var(--muted);
  margin-top: 8px;
}
.task-info p {
  font-size: 13px;
  margin: 8px 0 20px;
}
.task-info small code {
  display: inline;
  color: inherit;
}
.task-info label + label,
.task-info small + label {
  margin-top: 12px;
}
.task-info input,
.task-info select {
  width: 100%;
  min-width: 0;
  text-overflow: ellipsis;
}
.params-heading,
.commands {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.params-heading,
.task-artifacts,
.coverage-setting {
  justify-content: space-between;
  margin: 16px 0 4px;
  border-top: 1px solid var(--line);
  padding-top: 12px;
}
.coverage-setting {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 14px;
  overflow-wrap: anywhere;
}
.coverage-setting label {
  display: flex;
  align-items: center;
}
.coverage-setting input[type='number'] {
  width: 82px;
}
.coverage-setting small {
  flex-basis: 100%;
}
.params-heading .text {
  font-size: 13px;
  padding: 4px;
}
small {
  display: block;
  margin-top: 5px;
  line-height: 1.45;
}
.param {
  display: grid;
  grid-template-columns: 1fr 1fr auto;
  align-items: center;
  gap: 6px;
  margin-top: 10px;
}
.param small {
  grid-column: 1/-1;
}
.param button {
  padding: 6px;
}
input[aria-invalid='true'] {
  border-color: #d34e65;
}
.commands {
  margin-top: 18px;
  border-top: 1px solid var(--line);
  padding-top: 16px;
}
.actions {
  margin: 0 0 0 auto;
  gap: 8px;
}
.commands button {
  padding: 7px 9px;
}
@media (max-width: 695px) {
  .task-grid {
    grid-template-columns: minmax(0, 1fr);
    gap: 14px;
  }
  .task-info {
    padding: 12px;
  }
  .task-info p {
    margin-bottom: 10px;
  }
  .params-heading {
    margin-top: 10px;
  }
  .commands {
    position: sticky;
    bottom: 0;
    background: var(--surface);
    font-size: 13px;
    padding-top: 10px;
  }
}
@media (max-width: 385px) {
  .param {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .param input {
    grid-column: 1;
  }
  .param button {
    grid-area: 1/2;
  }
  .commands button {
    padding: 6px 7px;
  }
}
</style>
