<script setup lang="ts">
import { transientReadError, withSearch } from './usePages'
import { useCursorPages } from './useCursorPages'
import RunImages from './RunImages.vue'
import { archiveNotice, archiveRef } from './stages'
import { label } from './navigation'
import ListPager from './ListPager.vue'
import { useLocalPages } from './useLocalPages'
import CellText from './CellText.vue'
import { permits, type BuildOptions } from './api'
import PipelineFilter from './PipelineFilter.vue'
import { usePipelineFilter } from './usePipelineFilter'
import { useVisibleRefresh } from './useVisibleRefresh'
import GitSettings from './GitSettings.vue'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ArrowRight, Download, Package, RefreshCw } from '@lucide/vue'
import { explain, page, request, type Project, type Run } from './api'
import { locale, t, translateError } from './i18n'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; tool: string }>()

const revision = ref(0)
function refresh() {
  revision.value++
  void load()
}
const path = computed(() => '/projects/' + props.project.id)
const canDownload = computed(() => permits(props.project, 'artifact.download'))
const { pipelineId, scoped } = usePipelineFilter()
const options = ref<BuildOptions>()
const additional = computed(
  () => !!options.value?.sources.some((item) => item.extra_sources?.length),
)
const filters = [path, () => props.tool]
const templates = useLocalPages(() => options.value?.templates ?? [], filters)
const sources = useLocalPages(
  () =>
    (options.value?.sources ?? []).flatMap((item) => [
      { name: item.name, path: './', revision: item.ref },
      ...(item.extra_sources ?? []).map(({ alias, commit }) => ({
        name: alias,
        path: '.sources/' + alias + '/',
        revision: commit,
      })),
    ]),
  filters,
)
const artifacts = ref<Run[]>([])
const history = useCursorPages()
const query = ref('')
let timer: number | undefined
const loading = ref(false)
const error = ref('')
let controller: AbortController | undefined

function text(zh: string, en: string) {
  return locale.value === 'en' ? en : zh
}

const title = computed(() => {
  switch (props.tool) {
    case 'repositories':
      return text('仓库管理', 'Repositories')
    case 'templates':
      return text('构建模板', 'Build templates')
    case 'artifacts':
      return text('制品仓库', 'Artifacts')
    default:
      return ''
  }
})

useVisibleRefresh(
  () =>
    props.tool === 'artifacts' && history.pageNumber.value === 1 && !loading.value ? 30000 : 0,
  () => void load(true),
)
async function load(background = false) {
  window.clearTimeout(timer)
  controller?.abort()
  const current = new AbortController()
  controller = current
  const { signal } = current
  options.value = undefined
  if (!background) artifacts.value = []
  if (!background) error.value = ''
  loading.value = true
  try {
    if (props.tool === 'artifacts') {
      const result = await page<Run>(
        withSearch(scoped(path.value + '/runs?view=artifacts'), query.value),
        history.cursor.value,
        signal,
      )
      if (signal.aborted) return
      if (background && document.querySelector('dialog[open]')) return
      error.value = ''
      if (!history.accept(result)) {
        await load()
        return
      }
      artifacts.value = result.items.filter(
        (run) => run.status === 'succeeded' && run.artifact_digest,
      )
    } else if (
      props.tool === 'templates' ||
      (props.tool === 'repositories' && permits(props.project, 'pipeline.view'))
    ) {
      const result = await request<BuildOptions>(path.value + '/build_options', { signal })
      if (!signal.aborted) options.value = result
    }
  } catch (err) {
    if (!signal.aborted) {
      if (!background || !transientReadError(err)) artifacts.value = []
      error.value = explain(err)
    }
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

function navigate(target: number) {
  if (!history.jump(target)) return
  void load()
}

watch(query, () => {
  controller?.abort()
  window.clearTimeout(timer)
  history.reset()
  artifacts.value = []
  error.value = ''
  loading.value = true
  timer = window.setTimeout(() => void load(), 220)
})
watch(
  [path, pipelineId, () => props.tool, () => props.project.roles.join()],
  () => {
    history.reset()
    void load()
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  window.clearTimeout(timer)
  controller?.abort()
})
</script>

<template>
  <div class="bar">
    <h2>{{ title }}</h2>
    <div class="actions">
      <button :disabled="loading" :aria-label="text('刷新', 'Refresh')" @click="refresh">
        <RefreshCw />
      </button>
      <RouterLink
        v-if="permits(project, 'pipeline.view')"
        class="run-link"
        :to="scoped(path + '/runs')"
      >
        {{ text('查看构建记录', 'View builds') }} <ArrowRight />
      </RouterLink>
    </div>
  </div>

  <PipelineFilter
    v-if="tool === 'artifacts'"
    :project
    v-model="pipelineId"
    v-model:search="query"
    :snapshots="artifacts"
  />
  <GitSettings
    v-if="tool === 'repositories'"
    :project
    :key="project.id + '-' + revision"
    :extra-sources="additional"
    @synced="load"
  />
  <div v-if="error" class="bar error" role="alert">
    <span v-if="artifacts.length">{{ t('workspace.stale') }}</span>
    {{ translateError(error) }}
    <button :disabled="loading" @click="load(!!artifacts.length)">{{ t('shell.retry') }}</button>
  </div>
  <p v-else-if="loading && !artifacts.length" role="status">{{ t('runs.loading') }}</p>

  <template v-if="tool === 'artifacts' && (artifacts.length || (!loading && !error))">
    <p class="hint">
      {{
        text(
          '按构建时间倒序显示成功生成的制品。',
          'Artifacts from successful builds, newest first.',
        )
      }}
    </p>
    <section v-if="artifacts.length" class="card records-list artifacts">
      <div class="record labels">
        <span>{{ text('构建', 'Build') }}</span><span>{{ t('runs.source') }}</span
        ><span>{{ t('runs.artifactDigest') }}</span> <span>{{ text('时间', 'Time') }}</span><span>{{
          t('workspace.actions')
        }}</span>
      </div>
      <article class="record artifact-heading" v-for="run in artifacts" :key="run.id">
        <div>
          <strong><Package /> #{{ run.id }}</strong>
          <small class="bundle-status">{{ run.pipeline_name }} · v{{ run.pipeline_version }}</small>
          <small v-if="run.template_ref === archiveRef" class="bundle-status">{{
            text('仅限 CI · 不可直接发布', 'CI only · No direct release')
          }}</small>
          <small
            v-if="run.template_ref === 'local-stack@1' && run.bundle_status"
            class="bundle-status"
          >
            {{
              run.bundle_status === 'purged'
                ? text('编译包已清理', 'Bundle removed')
                : run.bundle_status === 'pending'
                  ? text('编译包清理中', 'Removing bundle')
                  : text('编译包保留中', 'Bundle retained')
            }}
          </small>
        </div>
        <CellText :text="run.source_ref" :detail="run.template_ref + ' · ' + run.source_ref" />
        <code><CellText :text="run.artifact_digest" /></code>
        <time :datetime="run.created_at">{{
          new Date(run.created_at).toLocaleString(locale, { hour12: false })
        }}</time>
        <div class="artifact-actions">
          <RunImages v-if="run.template_ref !== archiveRef" :project="project.id" :run="run.id" />
          <a
            v-if="canDownload"
            :href="'/api' + path + '/artifacts/' + run.id + '/download'"
            download
            ><Download />{{ t('runs.download') }}</a
          >
        </div>
      </article>
    </section>
    <section v-else class="card empty" role="status">
      <Package />
      <h2>
        {{
          query.trim()
            ? text('没有匹配的制品', 'No matching artifacts')
            : text('暂无制品', 'No artifacts yet')
        }}
      </h2>
    </section>
  </template>

  <section
    v-else-if="
      tool === 'templates' && options && !options.templates.length && !options.sources.length
    "
    class="card empty"
    role="status"
  >
    <Package />
    <h2>{{ text('尚未配置流水线', 'Pipeline not configured') }}</h2>
    <p>{{ t('runs.noOptions') }}</p>
  </section>
  <template v-else-if="options">
    <section v-if="tool === 'templates'" class="card records-list templates">
      <div class="record labels">
        <span>{{ t('runs.template') }}</span><span>{{
          text('模板引用', 'Template reference')
        }}</span>
      </div>
      <div class="record" v-for="item in templates.pageRows.value" :key="item.ref">
        <CellText :text="item.name" /><code><CellText :text="item.ref" /></code>
      </div>
      <p v-if="templates.pageRows.value.some((item) => item.ref === archiveRef)" class="empty">
        {{ label(archiveNotice) }}
      </p>
      <p v-if="!options.templates.length" class="empty">
        {{ text('暂无可用模板', 'No templates available') }}
      </p>
    </section>
    <ListPager
      v-if="tool === 'templates'"
      v-model="templates.pageNumber.value"
      :pages="templates.pageCount.value"
    />
    <h3 v-if="tool === 'repositories'">{{ text('当前源码快照', 'Current source snapshot') }}</h3>
    <section v-if="tool === 'repositories'" class="card records-list sources">
      <div class="record labels">
        <span>{{ text('仓库', 'Repository') }}</span>
        <span>{{ text('工作目录', 'Workspace path') }}</span>
        <span>{{ text('提交版本', 'Commit') }}</span>
      </div>
      <div class="record" v-for="item in sources.pageRows.value" :key="item.path + item.revision">
        <CellText :text="item.name" />
        <code><CellText :text="item.path" /></code>
        <code><CellText :text="item.revision" /></code>
      </div>
      <div class="source-digest" v-if="options.sources[0]">
        <span>{{ t('runs.sourceDigest') }}</span>
        <code>{{ options.sources[0].sha }}</code>
      </div>
      <p v-if="!options.sources.length" class="empty">
        {{ text('暂无可用来源', 'No sources available') }}
      </p>
    </section>
    <ListPager
      v-if="tool === 'repositories'"
      v-model="sources.pageNumber.value"
      :pages="sources.pageCount.value"
    />
    <details v-if="tool === 'repositories'" class="card source-help">
      <summary>{{ text('通过操作机绑定本地仓库', 'Bind local repositories from the operator') }}</summary>
      <p>
        {{
          text(
            '在可信操作机执行绑定。每个附加仓库重复一次 --extra-source，最多 8 个。构建只使用绑定时已提交的代码。',
            'Run on the trusted operator machine. Repeat --extra-source for up to eight repositories. Builds use committed snapshots only.',
          )
        }}
      </p>
      <code
        >python3 scripts/runner.py bind {{ project.id }}
        {{
          options.templates[0]?.ref === archiveRef
            ? 'archive'
            : options.templates[0]?.ref === 'local-stack@1'
              ? 'stack'
              : 'site'
        }}
        --repository /srv/git/app --extra-source shared=/srv/git/shared</code
      >
      <p>
        {{
          text(
            '主仓库位于工作目录根部。上述示例将附加仓库放在 .sources/shared/。重新绑定时请列出所有要保留的附加仓库。',
            'The main repository stays at the root. The example adds .sources/shared/. Include every extra repository you want to keep when rebinding.',
          )
        }}
      </p>
    </details>
  </template>

  <ListPager
    v-if="tool === 'artifacts'"
    cursor
    :model-value="history.pageNumber.value"
    :pages="history.knownPages.value"
    @update:model-value="navigate"
    :disabled="loading"
  />
</template>

<style scoped>
.hint {
  margin: 0 0 16px;
}
.sources,
.source-help {
  margin-top: 16px;
}
.source-help,
.source-digest {
  padding: 14px 18px;
  overflow-wrap: anywhere;
}
.source-help h3,
.source-help p {
  margin: 0 0 8px;
}
.source-help p:last-child {
  margin: 8px 0 0;
}
.source-help p,
.source-digest span {
  color: var(--muted);
}
.source-digest {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  border-top: 1px solid var(--line);
}
.templates {
  --columns: 1fr 1fr;
  margin-top: 16px;
}
.sources {
  --columns: 1fr 1.3fr 1.3fr;
}
.bundle-status {
  display: block;
  margin-top: 4px;
  font-size: 12px;
}
.artifacts {
  --columns: 0.7fr 1.7fr 1.5fr 1.6fr auto;
}
.artifacts:has(a[download]) {
  --columns: 0.7fr 1.4fr 1.5fr 1.6fr auto;
}
.artifact-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
  flex-wrap: wrap;
}
.run-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.record code {
  max-width: 100%;
}
@container (max-width:680px) {
  .record {
    grid-template-columns: 1fr 1.2fr;
  }
  .record time {
    text-align: right;
  }
  .artifact-actions,
  .record a,
  .sources .record code:last-child {
    grid-column: 1/-1;
  }
}
</style>
