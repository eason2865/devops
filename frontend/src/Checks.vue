<script setup lang="ts">
import { computed, inject } from 'vue'
import { routeLocationKey, routerKey } from 'vue-router'
import { permits, type Project } from './api'
import { label } from './navigation'
import ArtifactChecks from './ArtifactChecks.vue'
import TestReports from './TestReports.vue'

defineOptions({ inheritAttrs: false })
defineProps<{ project: Project }>()
const route = inject(routeLocationKey, null)
const router = inject(routerKey, null)
const tests = computed(() => route?.query.tab === 'tests')
function switchReport(showTests: boolean) {
  if (tests.value === showTests) return
  void router?.push({
    query: {
      ...route?.query,
      tab: showTests ? 'tests' : undefined,
      report: undefined,
    },
  })
}
</script>

<template>
  <component
    v-if="permits(project, 'checks.view')"
    :is="tests ? TestReports : ArtifactChecks"
    :project
    :key="project.id + ':' + project.permissions.join()"
  >
    <div class="report-heading">
      <h2>{{ label('质量报告|Quality reports') }}</h2>
      <div class="report-tabs" role="group" :aria-label="label('报告类型|Report type')">
        <button :aria-pressed="!tests" @click="switchReport(false)">
          {{ label('制品复检|Artifact checks') }}
        </button>
        <button :aria-pressed="tests" @click="switchReport(true)">
          {{ label('测试结果|Test results') }}
        </button>
      </div>
    </div>
  </component>
</template>

<style scoped>
.report-heading,
.report-tabs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 16px;
}
.report-heading {
  flex: 1 1 220px;
}
.report-tabs {
  gap: 3px;
  padding: 3px;
  background: var(--subtle);
  border: 1px solid var(--line);
  border-radius: 9px;
}
.report-tabs button {
  color: var(--muted);
  background: none;
  border: 1px solid transparent;
  font-size: 13px;
  padding: 4px 9px;
  min-height: 29px;
  border-radius: 6px;
}
.report-tabs button:hover {
  color: var(--link);
}
.report-tabs [aria-pressed='true'] {
  color: var(--link);
  background: var(--surface);
  border-color: var(--line);
}
</style>
