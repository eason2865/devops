<script setup lang="ts">
import { computed } from 'vue'
import type { Run } from './api'
import { label } from './navigation'
import { sourceDescription } from './repositorySources'
import { stageName, taskName, taskType } from './stages'
import { t } from './i18n'
import RunLog from './RunLog.vue'
import TaskArtifacts from './TaskArtifacts.vue'
import { archiveProducer } from './taskArtifacts'

const props = defineProps<{ run: Run; stage: string; path: string; pauseLogs?: boolean }>()
const boundary = computed(() => props.stage === 'prepare' || props.stage === 'archive')
// Every lookup uses the instance ID from the run, including the suffix of a parallel copy.
const option = computed(() => props.run.task_options?.[props.stage])
const kind = computed(() => taskType(props.stage))
const parameters = computed(() => Object.entries(option.value?.parameters ?? {}))
const source = computed(() => {
  const alias = option.value?.source_alias
  return alias
    ? props.run.extra_sources?.find((s) => s.alias === alias)?.commit
    : props.run.source_ref
})
function displayValue(key: string, value: string) {
  if (
    /(PASSWORD|PASSWD|SECRET|TOKEN|CREDENTIAL|PRIVATE_KEY|API_KEY)/i.test(key) ||
    /pat_[a-z0-9_-]{43}|bearer\s+\S+/i.test(value)
  )
    return '••••••'
  return value
}
</script>

<template>
  <section class="inspector" :aria-label="label('节点详情|Task details')">
    <div class="title">
      <strong>{{ taskName(stage, run.task_options) }}</strong>
      <code>{{ stage }}</code>
    </div>
    <dl class="config">
      <template v-if="!boundary && option?.name && option.name !== stage">
        <dt>{{ label('任务类型|Task type') }}</dt>
        <dd>{{ stageName(kind) }}</dd>
      </template>
      <dt>{{ t('runs.template') }}</dt>
      <dd>{{ run.template_ref || label('未记录|Not recorded') }}</dd>
      <template v-if="stage === 'archive'">
        <dt>{{ t('runs.artifactDigest') }}</dt>
        <dd>
          <code>{{ run.artifact_digest || t('runs.notReady') }}</code>
        </dd>
      </template>
      <template v-else>
        <dt>{{ option?.source_alias || label('主仓库|Main repository') }}</dt>
        <dd>
          <template v-if="run.runtime_sources"
            >{{ sourceDescription(run.runtime_sources, option?.source_alias) }}<br
          /></template>
          <code>{{ source || label('未记录|Not recorded') }}</code>
        </dd>
      </template>
      <template v-if="stage === 'prepare'">
        <template v-for="extra in run.extra_sources" :key="extra.alias">
          <dt>{{ extra.alias }}</dt>
          <dd>
            <template v-if="run.runtime_sources"
              >{{ sourceDescription(run.runtime_sources, extra.alias) }}<br
            /></template>
            <code>{{ extra.commit }}</code>
          </dd>
        </template>
        <dt>{{ t('runs.sourceDigest') }}</dt>
        <dd>
          <code>{{ run.sha || t('runs.notReady') }}</code>
        </dd>
      </template>
      <template v-if="!boundary">
        <template v-if="option?.path || kind === 'gotest' || kind === 'nodetest'">
          <dt>{{ label('路径|Path') }}</dt>
          <dd>
            <code>{{ option?.path || '.' }}</code>
          </dd>
        </template>
        <dt>{{ label('超时|Timeout') }}</dt>
        <dd>
          {{
            option?.timeout_seconds
              ? option.timeout_seconds + label(' 秒| s')
              : label('跟随构建总时限|Build time limit')
          }}
        </dd>
        <template v-if="option?.min_coverage !== undefined">
          <dt>{{ label('最低覆盖率|Min. coverage') }}</dt>
          <dd>{{ option.min_coverage }}% · {{ label('必须上报|Report required') }}</dd>
        </template>
      </template>
    </dl>
    <TaskArtifacts
      v-if="!boundary"
      :task="stage"
      :options="run.task_options ?? {}"
      :model-value="option?.inputs ?? []"
      :archive-output="archiveProducer(stage, run.stages ?? run.groups?.flat() ?? [])"
      readonly
    />
    <div v-if="!boundary" class="parameters">
      <div class="title">
        <strong>{{ label('生效参数|Effective parameters') }}</strong>
        <small v-if="run.variables_version && run.variables_version !== '0'">
          {{ label('项目变量版本|Project variables version') }}
          {{ run.variables_version }}
        </small>
      </div>
      <dl v-if="parameters.length" class="values">
        <template v-for="[key, value] in parameters" :key="key">
          <dt>
            <code>{{ key }}</code>
          </dt>
          <dd>
            <code v-if="value !== ''">{{ displayValue(key, value) }}</code><small v-else>{{
              label('空字符串|Empty string')
            }}</small>
          </dd>
        </template>
      </dl>
      <small v-else>{{
        option
          ? label('无自定义参数|No custom parameters')
          : label('本次未记录自定义参数|No custom parameters recorded')
      }}</small>
    </div>
    <RunLog
      :key="path + '/' + run.id"
      :path="path"
      :run-id="run.id"
      :fixed-stage="stage"
      :paused="pauseLogs"
    />
  </section>
</template>

<style scoped>
.inspector {
  min-width: 0;
  padding: 12px 14px;
  align-self: start;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 8px;
  font-size: 13px;
  overflow-wrap: anywhere;
  container: inspector / inline-size;
}
.title {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px 10px;
}
.title code {
  color: var(--link);
  background: var(--active);
  padding: 2px 6px;
  border-radius: 4px;
}
dl {
  align-items: baseline;
  gap: 5px 12px;
  grid-template-columns: min(32%, 140px) minmax(0, 1fr);
  padding: 0;
  margin-top: 8px;
}
.config,
.task-artifacts,
.parameters {
  border-bottom: 1px solid var(--line);
  padding-bottom: 10px;
  margin-bottom: 9px;
}
.parameters > small {
  display: block;
  margin-top: 4px;
}
.values {
  grid-template-columns: min(42%, 200px) minmax(0, 1fr);
}
code {
  font-size: 12px;
}
dd code {
  background: none;
  padding: 0;
  white-space: pre-wrap;
}
small {
  color: var(--muted);
  font-size: 12px;
}
@container inspector (max-width: 340px) {
  dl,
  .values {
    grid-template-columns: minmax(0, 1fr);
    gap: 2px;
  }
  dd + dt {
    margin-top: 4px;
  }
}
</style>
