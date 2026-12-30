<script setup lang="ts">
import RecordLink from './RecordLink.vue'
import ListPager from './ListPager.vue'
import CellText from './CellText.vue'
import { useDeliveryFilters } from './usePipelineFilter'
import DeliveryFilters from './DeliveryFilters.vue'
import { onBeforeUnmount, watch } from 'vue'
import type { CDPipeline, DeliverySnapshot } from './CDPipelines.vue'
import { helmSummary, rolloutLabel } from './rollout'
import { pipelineName } from './stages'
import { CircleCheck, CircleX, RefreshCw, Rocket } from '@lucide/vue'
import type { Project } from './api'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { usePages, withSearch } from './usePages'
import { useRecordSearch } from './useSearchQuery'
import { useVisibleRefresh } from './useVisibleRefresh'

interface Deployment extends DeliverySnapshot {
  id: string
  release_id: string
  run_id?: string
  artifact_digest: string
  action: 'deploy' | 'rollback'
  status: 'succeeded' | 'failed'
  target: 'devops' | 'site' | 'production'
  image?: string
  detail: string
  created_by: string
  created_at: string
}

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project }>()
const { query, search } = useRecordSearch()
const { pipelineId, filter, scoped } = useDeliveryFilters()
const choices = usePages<CDPipeline>(() => '/projects/' + props.project.id + '/cd_pipelines')
const deliveryName = (row: Deployment) =>
  !row.cd_id || row.cd_id === 'default' ? label('默认发布|Default release') : row.cd_name
const { items, knownPages, error, loading, reset, load, poll, stale, pageNumber } =
  usePages<Deployment>(
    () => withSearch(scoped('/projects/' + props.project.id + '/deployments'), search.value),
    undefined,
    'records',
  )
function refresh() {
  void load()
  void choices.load('poll')
}
useVisibleRefresh(
  () => (pageNumber.value === 1 && !loading.value ? 30000 : 0),
  () => void poll(),
)
watch([pipelineId, filter, search], () => {
  reset()
  void load()
})
watch(
  () => props.project.id,
  () => {
    reset()
    choices.reset()
    void load()
    void choices.load()
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  reset()
  choices.reset()
})
</script>

<template>
  <div class="bar">
    <div>
      <h2>{{ label('部署记录|Deployments') }}</h2>
      <p>
        {{ label('预发布、生产发布与回退记录。|Staging, production and rollback results.') }}
      </p>
    </div>
    <div class="actions">
      <button :disabled="loading" @click="refresh"><RefreshCw />{{ label('刷新|Refresh') }}</button>
    </div>
  </div>
  <DeliveryFilters
    v-model:search="query"
    :placeholder="label('#部署号、状态、详情|#Deployment ID, status, details')"
    :project
    :lines="choices.items.value"
    :snapshots="items"
    v-model:pipeline="pipelineId"
    v-model:cd="filter"
  />
  <p v-if="choices.error.value" role="alert" class="error">
    {{ translateError(choices.error.value) }}
    <button @click="choices.load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-if="error" class="error" role="alert">
    <span v-if="stale">{{ t('workspace.stale') }}</span>
    {{ translateError(error) }}
    <button :disabled="loading" @click="stale ? poll() : load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-else-if="loading && !items.length" role="status">{{ t('runs.loading') }}</p>
  <section v-else-if="!items.length" class="card empty" role="status">
    <Rocket />
    <h2>
      {{
        search
          ? label('没有匹配的部署记录|No matching deployments')
          : label('暂无部署记录|No deployments reported')
      }}
    </h2>
    <button v-if="search" class="text" @click="query = ''">{{ t('projects.clear') }}</button>
    <p v-else>
      {{
        label(
          '审批通过后还需执行部署并上报结果。|Deploy after approval and report the outcome to see a record here.',
        )
      }}
    </p>
  </section>
  <section v-if="items.length" class="card records-list deployments">
    <div class="record labels">
      <span>{{ label('状态|Status') }}</span><span>{{ label('操作|Action') }}</span
      ><span>{{ label('发布 / 来源|Release / Source') }}</span>
      <span>{{ label('部署信息|Deployment details') }}</span><span>{{
        label('上报时间|Reported')
      }}</span>
    </div>
    <article
      class="record"
      v-for="item in items"
      :key="item.id"
      :aria-labelledby="'deployment-' + item.id"
    >
      <span class="badge" :class="item.status">
        <component :is="item.status === 'succeeded' ? CircleCheck : CircleX" />
        {{ item.status === 'succeeded' ? t('runs.succeeded') : t('runs.failed') }}
      </span>
      <strong :id="'deployment-' + item.id"
        >{{ label(item.action === 'deploy' ? '部署|Deploy' : '回退|Rollback') }} #{{
          item.id
        }}</strong
      >
      <span class="secondary"
        ><span class="mobile-label">{{ label('发布|Release') }} </span
        ><RecordLink :project release :record="item.release_id" /> /
        <template v-if="item.source === 'external'">{{ label('外部镜像|External OCI') }}</template>
        <template v-else
          ><span class="mobile-label">{{ label('构建|Build') }} </span
          ><RecordLink :project :record="item.run_id"
        /></template>
        <small><CellText :text="deliveryName(item)" /></small
      ></span>
      <CellText
        class="detail"
        :text="
          item.target === 'production'
            ? label('生产|Production') +
              ' · ' +
              rolloutLabel(item.rollout_strategy) +
              ' · ' +
              item.detail
            : item.detail
        "
        :detail="
          [
            item.target === 'production'
              ? label('生产|Production') + ' · ' + rolloutLabel(item.rollout_strategy)
              : item.target === 'devops'
                ? 'DevOps'
                : label('静态站点|Static site'),
            item.source === 'external'
              ? label('外部镜像许可|External permit') +
                ' #' +
                item.permit_id +
                ' · ' +
                item.permit_evidence
              : 'CI · ' +
                pipelineName(item.pipeline_id, item.pipeline_name) +
                ' · v' +
                (item.pipeline_version || '0'),
            'CD · ' + deliveryName(item) + ' · v' + (item.cd_version || '0'),
            item.environment_id && item.environment_name + ' · v' + item.environment_version,
            item.rollout_strategy === 'helm' && helmSummary(item.helm),
            item.image && label('批准的镜像|Approved image') + ' ' + item.image,
            item.detail,
            label('上报人|Reported by') + ' #' + item.created_by,
            label('申请制品摘要|Requested artifact digest') + ' ' + item.artifact_digest,
          ]
            .filter(Boolean)
            .join('\n')
        "
      />
      <time :datetime="item.created_at">{{
        new Date(item.created_at).toLocaleString(locale, { hour12: false })
      }}</time>
    </article>
  </section>
  <ListPager
    cursor
    :model-value="pageNumber"
    :pages="knownPages"
    @update:model-value="load"
    :disabled="loading"
  />
</template>

<style scoped>
.secondary small {
  display: block;
  margin-top: 3px;
}
.deployments {
  --columns: 112px 1fr 1fr 2fr 1.5fr;
}
@container (max-width:680px) {
  .detail {
    grid-column: 1/-1;
    grid-row: 3;
  }
  .record strong {
    justify-self: end;
  }
}
</style>
