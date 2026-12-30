<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RefreshCw } from '@lucide/vue'
import { ApiError, explain, mutation, request } from './api'
import { t, translateError } from './i18n'
import { label } from './navigation'
import {
  type Repository,
  type RepositoryBinding,
  type Revision,
  type RuntimeSources,
  issue,
  refName,
} from './repositorySources'

type Row = {
  repository: Repository
  alias: string
  selected: string
  loading: boolean
  error: string
  retryRead: boolean
  probe: ReturnType<typeof mutation>
}

const props = defineProps<{ path: string; bindingId: string; sha: string }>()
const temporary = defineModel<boolean>('temporary', { required: true })
const emit = defineEmits<{ selection: [value?: RuntimeSources]; changed: [] }>()
const endpoint = props.path + '/repositories'
const abort = new AbortController()
const signal = abort.signal
const binding = ref<RepositoryBinding>()
const error = ref('')
const rows = ref<Row[]>([])
const loading = ref(false)
const timers = new Set<number>()

// A separate, optional read must never hold up a build of the saved snapshot.
async function loadBinding() {
  error.value = ''
  loading.value = true
  try {
    const directory = await request<{ items: Repository[]; binding?: RepositoryBinding }>(
      endpoint +
        '?summary=true' +
        (props.bindingId === 'default' ? '' : '&pipeline_id=' + props.bindingId),
      { signal },
    )
    const b = directory.binding
    if (!b) return
    if (b.archive_sha !== props.sha) {
      emit('changed')
      return
    }
    rows.value = [{ ...b, alias: '' }, ...(b.extra_sources ?? [])].map((source) => {
      const repository = directory.items.find((r) => r.id === source.repository_id)
      if (!repository) throw new ApiError(409, issue('repository_changed'))
      return {
        repository,
        alias: source.alias,
        selected: '',
        loading: false,
        error: '',
        retryRead: true,
        probe: mutation(),
      }
    })
    binding.value = b
  } catch (e) {
    if (!signal.aborted) error.value = explain(e)
  } finally {
    loading.value = false
  }
}

function choice(row: Row) {
  return row.repository.refs.find((v) => v.ref === row.selected)
}

const selection = computed<RuntimeSources | undefined>(() => {
  if (!temporary.value || !rows.value.length) return
  const selected = []
  for (const row of rows.value) {
    const value = choice(row)
    if (!value || row.loading || row.error || !row.repository.enabled) return
    selected.push({
      repository_id: row.repository.id,
      alias: row.alias,
      ref: value.ref,
      commit: value.commit,
    })
  }
  const [primary, ...extra_sources] = selected
  return {
    repository_id: primary.repository_id,
    ref: primary.ref,
    commit: primary.commit,
    extra_sources,
  }
})
watch(selection, (value) => emit('selection', value), { flush: 'sync' })

async function loadRefs(row: Row, previous?: Revision, refresh = false, remaining = 50) {
  const { id, version } = row.repository
  row.loading = true
  row.error = ''
  row.retryRead = true
  try {
    if (refresh) await row.probe(endpoint + '/' + id + '/probe', { version })
    const result = await request<{ items: Repository[] }>(endpoint + '?repository_id=' + id, {
      signal,
    })
    const repo = result.items[0]
    if (!repo || repo.id !== id) {
      row.error = issue('repository_changed')
    } else if (!repo.enabled) {
      row.error = label(
        '仓库已停用，请在仓库管理中启用。|This repository is disabled. Enable it in Repositories.',
      )
    } else if (repo.state === 'pending') {
      if (remaining > 0) {
        const timer = window.setTimeout(() => {
          timers.delete(timer)
          void loadRefs(row, previous, false, remaining - 1)
        }, 2000)
        timers.add(timer)
        return
      }
      row.error = issue('operation_timeout')
    } else {
      row.repository = repo
      row.retryRead = false
      // A moved branch must be confirmed explicitly, even when its name hasn't changed.
      row.selected =
        repo.refs.find((v) => v.ref === previous?.ref && v.commit === previous.commit)?.ref ?? ''
      if (!repo.refs.length) row.error = issue(repo.error || 'ref_changed')
    }
  } catch (e) {
    if (signal.aborted) return
    row.error =
      e instanceof ApiError && e.code === 'repository_changed' ? issue(e.code) : explain(e)
  }
  row.loading = false
}

watch(temporary, (enabled) => {
  if (!enabled || !binding.value) return
  const saved = [binding.value, ...(binding.value.extra_sources ?? [])]
  rows.value.forEach((row, index) => {
    if (!row.loading) void loadRefs(row, saved[index])
  })
})
onMounted(loadBinding)
onBeforeUnmount(() => {
  abort.abort()
  timers.forEach((timer) => window.clearTimeout(timer))
})
</script>

<template>
  <div class="runtime-sources" v-if="binding || loading || error">
    <small v-if="loading" role="status">{{
      label('正在检查可选分支…|Checking available branches…')
    }}</small>
    <div v-else-if="error" class="line">
      <small role="alert">{{ translateError(error) }}</small>
      <button type="button" class="text" @click="loadBinding">{{ t('shell.retry') }}</button>
    </div>
    <label v-else class="toggle">
      <input type="checkbox" name="temporary" v-model="temporary" />
      {{ label('临时选择分支或标签|Choose branches or tags for this run') }}
    </label>
    <template v-if="temporary">
      <small>{{
        label(
          '仅本次 CI 使用，保留已绑定的源码。制品不能发布。|CI only. This keeps the saved sources unchanged. Artifacts cannot be released.',
        )
      }}</small>
      <div class="revision" v-for="row in rows" :key="row.repository.id">
        <div class="line">
          <strong
            >{{ row.repository.name }} ·
            {{
              !row.alias
                ? label('主仓库|Primary')
                : row.alias === row.repository.name
                  ? label('附加仓库|Additional')
                  : row.alias
            }}</strong
          >
          <button
            type="button"
            class="text"
            :disabled="row.loading"
            :aria-label="
              (row.error && row.retryRead
                ? t('shell.retry')
                : label('探测分支和标签|Refresh remote refs')) +
              ' · ' +
              row.repository.name
            "
            @click="loadRefs(row, choice(row), !row.retryRead)"
          >
            <RefreshCw />{{
              row.error && row.retryRead ? t('shell.retry') : label('重新探测|Refresh refs')
            }}
          </button>
        </div>
        <small v-if="row.loading" role="status">{{
          label('正在获取分支和标签…|Loading branches and tags…')
        }}</small>
        <small v-else-if="row.error" role="alert" class="error">{{
          translateError(row.error)
        }}</small>
        <template v-else>
          <select
            v-searchable
            v-model="row.selected"
            :title="choice(row)?.commit"
            :aria-label="row.repository.name + ' · ' + label('分支或标签|Branch or tag')"
            required
          >
            <option value="" disabled>
              {{ label('请重新选择分支或标签|Select a branch or tag') }}
            </option>
            <option
              v-for="v in row.repository.refs"
              :key="v.ref"
              :value="v.ref"
              :data-search="v.commit"
            >
              {{ refName(v.ref) }} · {{ v.commit.slice(0, 10) }}
            </option>
          </select>
          <small v-if="!row.selected" role="status">{{
            label(
              '原引用已移动或不可用，请确认新的提交。|The previous ref moved or is unavailable. Confirm a new commit.',
            )
          }}</small>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.runtime-sources,
.revision {
  display: grid;
  gap: 6px;
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  overflow-wrap: anywhere;
}
.line,
.toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
}
.toggle {
  cursor: pointer;
  font-size: 14px;
}
.line button {
  margin-left: auto;
  font-size: 13px;
  padding: 0;
  min-height: 30px;
}
.line svg {
  width: 14px;
  height: 14px;
}
.revision {
  border-top: 1px solid var(--line);
  padding-top: 6px;
}
small:not(.error) {
  color: var(--muted);
}
select {
  text-overflow: ellipsis;
}
</style>
