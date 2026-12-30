<script setup lang="ts">
import type { RemoteOptions } from './useChoicePages'
import type { Run } from './api'
import { locale, t } from './i18n'
import { pipelineName } from './stages'
import { label } from './navigation'
import { sourceDescription } from './repositorySources'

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
      <option value="" disabled>{{ label('选择构建|Choose a build') }}</option>
      <option v-for="run in runs" :key="run.id" :value="run.id">
        #{{ run.id }} · {{ shortName(run) }} · {{ shortSource(run.source_ref)
        }}<template v-if="run.runtime_sources"> · {{ label('仅限 CI|CI only') }}</template>
      </option>
    </select>
  </label>
  <details v-if="selected" class="build-details">
    <summary>{{ label('查看源码与制品摘要|Source and artifact digest') }}</summary>
    <div class="selection">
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
      <small v-if="selected.runtime_sources">{{
        sourceDescription(selected.runtime_sources)
      }}</small>
      <samp>{{ selected.source_ref }}</samp>
      <small>{{ t('runs.artifactDigest') }}</small>
      <code>{{ selected.artifact_digest }}</code>
    </div>
  </details>
</template>

<style scoped>
.build-details summary {
  cursor: pointer;
  font-size: 13px;
  color: var(--link);
}
.selection {
  margin-top: 8px;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 4px;
  overflow-wrap: anywhere;
}
samp {
  margin-bottom: 6px;
}
</style>
