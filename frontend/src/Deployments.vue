<script setup lang="ts">
import CellText from './CellText.vue'
import { onBeforeUnmount, watch, ref } from 'vue'
import type { CDPipeline, DeliverySnapshot } from './CDPipelines.vue'
import { pipelineName } from './stages'
import { CircleCheck, CircleX, RefreshCw, Rocket } from '@lucide/vue'
import type { Project } from './api'
import { locale, t, translateError } from './i18n'
import { label } from './navigation'
import { usePages } from './usePages'

interface Deployment extends DeliverySnapshot {
  id: string
  release_id: string
  run_id: string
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
const filter = ref('')
const choices = usePages<CDPipeline>(() => '/projects/' + props.project.id + '/cd_pipelines')
const deliveryName = (row: Deployment) =>
  !row.cd_id || row.cd_id === 'default' ? label('默认发布|Default release') : row.cd_name
const { items, next, previous, error, loading, reset, load, pageNumber } = usePages<Deployment>(
  () =>
    '/projects/' +
    props.project.id +
    '/deployments' +
    (filter.value ? '?cd_id=' + encodeURIComponent(filter.value) : ''),
)
function refresh() {
  void load()
  void choices.load('poll')
}
function applyFilter() {
  reset()
  void load()
}
watch(
  () => props.project.id,
  () => {
    reset()
    choices.reset()
    filter.value = ''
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
      <select
        v-searchable
        v-if="choices.items.value.length || filter"
        class="cd-select"
        :aria-label="label('筛选 CD 流水线|Filter CD pipelines')"
        v-model="filter"
        name="cd_filter"
        @change="applyFilter"
      >
        <option value="">{{ label('全部 CD 流水线|All CD pipelines') }}</option>
        <option value="default">{{ label('默认发布|Default release') }}</option>
        <option v-for="line in choices.items.value" :key="line.id" :value="line.id">
          {{ line.name }}
        </option>
      </select>
      <button :disabled="loading" @click="refresh"><RefreshCw />{{ label('刷新|Refresh') }}</button>
    </div>
  </div>
  <p v-if="choices.error.value" role="alert" class="error">
    {{ translateError(choices.error.value) }}
    <button @click="choices.load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-if="error" class="error" role="alert">
    {{ translateError(error) }} <button @click="load()">{{ t('shell.retry') }}</button>
  </p>
  <p v-else-if="loading" role="status">{{ t('runs.loading') }}</p>
  <section v-else-if="!items.length" class="card empty" role="status">
    <Rocket />
    <h2>{{ label('暂无部署记录|No deployments reported') }}</h2>
    <p>
      {{
        label(
          '审批通过后还需执行部署并上报结果。|Deploy after approval and report the outcome to see a record here.',
        )
      }}
    </p>
  </section>
  <section v-else class="card records-list deployments">
    <div class="record labels">
      <span>{{ label('状态|Status') }}</span><span>{{ label('操作|Action') }}</span
      ><span>{{ label('发布 / 构建|Release / Build') }}</span>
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
        ><span class="mobile-label">{{ label('发布|Release') }} </span>#{{ item.release_id }} /
        <span class="mobile-label">{{ label('构建|Build') }} </span>#{{ item.run_id }}
        <small><CellText :text="deliveryName(item)" /></small
      ></span>
      <CellText
        class="detail"
        :text="
          item.target === 'production'
            ? label('生产|Production') + ' · ' + item.detail
            : item.detail
        "
        :detail="
          [
            item.target === 'production'
              ? label('生产|Production')
              : item.target === 'devops'
                ? 'DevOps'
                : label('静态站点|Static site'),
            'CI · ' +
              pipelineName(item.pipeline_id, item.pipeline_name) +
              ' · v' +
              (item.pipeline_version || '0'),
            'CD · ' + deliveryName(item) + ' · v' + (item.cd_version || '0'),
            item.environment_id && item.environment_name + ' · v' + item.environment_version,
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
  <div v-if="previous || next" class="actions">
    <button :disabled="!previous || loading" @click="load('previous')">
      {{ t('workspace.previous') }}
    </button>
    <span class="page-index" aria-current="page">{{ t('workspace.page', { n: pageNumber }) }}</span>
    <button :disabled="!next || loading" @click="load('next')">{{ t('workspace.next') }}</button>
  </div>
</template>

<style scoped>
.cd-select {
  max-width: min(240px, 100%);
  width: auto;
}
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
