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
const tabs = {
  checks: '制品复检|Artifact checks',
  tests: '测试结果|Test results',
  coverage: '覆盖率|Coverage',
}
const tab = computed(() => {
  const value = route?.query.tab
  return value === 'tests' || value === 'coverage' ? value : 'checks'
})
function switchReport(next: keyof typeof tabs) {
  if (tab.value === next) return
  void router?.push({
    query: {
      ...route?.query,
      tab: next === 'checks' ? undefined : next,
      report: undefined,
    },
  })
}
</script>

<template>
  <component
    v-if="permits(project, 'checks.view')"
    :is="tab === 'checks' ? ArtifactChecks : TestReports"
    :project
    :key="[project.id, tab, ...project.permissions].join(':')"
  >
    <div class="report-heading">
      <h2>{{ label('质量报告|Quality reports') }}</h2>
      <div class="report-tabs" role="group" :aria-label="label('报告类型|Report type')">
        <button
          v-for="(title, key) in tabs"
          :key
          :aria-pressed="tab === key"
          @click="switchReport(key)"
        >
          {{ label(title) }}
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
