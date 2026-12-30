<script setup lang="ts">
import { permits, type Project } from './api'
import { label } from './navigation'

const props = defineProps<{ project: Project; record?: string; release?: boolean; stage?: string }>()
</script>
<template>
  <RouterLink
    v-if="record && permits(project, release ? 'release.view' : 'pipeline.view')"
    :to="
      '/projects/' +
      project.id +
      (release ? '/releases?q=%23' : '/runs?q=%23') +
      record +
      (release ? '' : '&inspect=' + record) +
      (!release && stage ? '&stage=' + encodeURIComponent(stage) : '')
    "
    :aria-label="
      label(props.release ? '发布申请|Release request' : '构建详情|Build details') + ' #' + record
    "
    >#{{ record }}</RouterLink
  >
  <template v-else>#{{ record }}</template>
</template>
