<script setup lang="ts">
import { computed } from 'vue'
import CellText from './CellText.vue'
import { utcOffset, windowPhase, type WindowBounds } from './deploymentWindow'
import { locale } from './i18n'
import { label } from './navigation'

const props = defineProps<{ item: WindowBounds; now: number; zone: string; compact?: boolean }>()
const phase = computed(() => windowPhase(props.item, props.now))
const state = computed(() =>
  label(
    {
      unrestricted: '不限时|No restriction',
      invalid: '窗口信息异常|Invalid window',
      upcoming: '窗口未开启|Window upcoming',
      open: '窗口开放中|Window open',
      closed: '窗口已结束|Window closed',
    }[phase.value],
  ),
)
const range = computed(() => {
  const { deploy_from, deploy_until } = props.item
  if (!deploy_from || !deploy_until || phase.value === 'invalid') return ''
  // Some locales place shortOffset directly against the first digit of the
  // hour. Show the offset separately, and keep both when DST changes.
  const start = new Date(deploy_from)
  const end = new Date(deploy_until)
  const options = { hourCycle: 'h23', timeZone: props.zone } as const
  const from = start.toLocaleString(locale.value, options)
  const until =
    start.toDateString() === end.toDateString()
      ? end.toLocaleTimeString(locale.value, options)
      : end.toLocaleString(locale.value, options)
  const left = utcOffset(deploy_from)
  const right = utcOffset(deploy_until)
  return (
    from +
    (left === right ? '' : ' (' + left + ')') +
    ' → ' +
    until +
    ' (' +
    right +
    ') · ' +
    props.zone
  )
})
</script>

<template>
  <div v-if="phase !== 'unrestricted'" class="deployment-window" :data-phase="phase">
    <small v-if="compact">
      <CellText :text="state" :detail="range" />
    </small>
    <template v-else>
      <span>{{ label('部署窗口|Deployment window') }} · {{ state }}</span>
      <small v-if="range">{{ range }}</small>
      <small v-if="range">{{
        label(
          '仅限制新部署，结束时刻不含在内。回执和回退不受影响。|Applies to new deployments only, excluding the end time. Reporting and rollback remain available.',
        )
      }}</small>
    </template>
  </div>
</template>

<style scoped>
.deployment-window {
  display: grid;
  min-width: 0;
  gap: 4px;
  overflow-wrap: anywhere;
}
.deployment-window[data-phase='open'] small:first-child {
  color: var(--link);
}
</style>
