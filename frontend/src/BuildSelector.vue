<script setup lang="ts">
import type { RemoteOptions } from './useChoicePages'
import type { Run } from './api'
import { locale, t, translateError } from './i18n'
import { pipelineName } from './stages'
import { label } from './navigation'

defineProps<{ runs: Run[]; selected?: Run; verified?: boolean; remote: RemoteOptions }>()
const runId = defineModel<string>({ required: true })

function shortName(run: Run) {
  const name = [...pipelineName(run.pipeline_id, run.pipeline_name)]
  return name.length > 16 ? name.slice(0, 16).join('') + '…' : name.join('')
}
function shortSource(source: string) {
  return source.replace(/^(git@[a-f0-9]{12})[a-f0-9]{28}$/, '$1')
}
</script>

<template>
  <label>
    {{
      verified
        ? label('复检通过的构建|Build with a passing check')
        : label('成功构建|Successful build')
    }}
    <select v-searchable="remote" name="run_id" v-model="runId" required>
      <option value="" disabled>
        {{
          remote.query.trim()
            ? label('筛选|Filter') + ' · ' + remote.query
            : label('选择构建|Choose a build')
        }}
      </option>
      <option v-for="run in runs" :key="run.id" :value="run.id">
        #{{ run.id }} · {{ shortName(run) }} · {{ shortSource(run.source_ref) }}
      </option>
    </select>
  </label>
  <small v-if="remote.error" role="alert">
    {{ translateError(remote.error) }}
    <button type="button" @click="remote.search(remote.query)">{{ t('shell.retry') }}</button>
  </small>
  <small v-else-if="remote.active && !remote.loading && !runs.length" role="status">{{
    label('没有匹配的构建|No matching builds')
  }}</small>
  <div v-if="selected" class="selection" aria-live="polite">
    <strong
      >{{ pipelineName(selected.pipeline_id, selected.pipeline_name)
      }}<template v-if="selected.pipeline_version">
        · v{{ selected.pipeline_version }}</template
      ></strong
    >
    <small
      >{{ t('runs.source') }} ·
      <time :datetime="selected.created_at">{{
        new Date(selected.created_at).toLocaleString(locale, { hour12: false })
      }}</time>
    </small>
    <samp>{{ selected.source_ref }}</samp>
    <small>{{ t('runs.artifactDigest') }}</small>
    <code>{{ selected.artifact_digest }}</code>
  </div>
</template>

<style scoped>
.selection {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 4px;
  overflow-wrap: anywhere;
}
samp {
  margin-bottom: 6px;
}
</style>
