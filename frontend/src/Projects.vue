<script setup lang="ts">
import ListPager from './ListPager.vue'
import { useLocalPages } from './useLocalPages'
import { label, destination } from './navigation'
import { useSearchQuery } from './useSearchQuery'
import CellText from './CellText.vue'
import { usePages } from './usePages'
import { locale, t, displayName, translateError } from './i18n'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  Pencil,
  ChevronRight,
  FolderKanban,
  Plus,
  Search,
  Workflow,
  Rocket,
  Activity,
} from '@lucide/vue'
import { ApiError, permits, explain, mutation, roleLabel, type Project, type User } from './api'
import PersonPicker from './PersonPicker.vue'
import Modal from './Modal.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ me: User; projects: Project[]; pick?: string; pickName?: string }>()
const emit = defineEmits<{ refresh: [] }>()
type Entry = Pick<Project, 'id' | 'name' | 'slug'> & { maintainers?: string[] }
const query = useSearchQuery()
const isDirectory = computed(() => props.me.is_admin && !props.pick)
function shortcuts(id: string) {
  const project = mine.value.get(id)
  if (!project || props.pick) return []
  return [
    {
      tool: 'pipelines',
      icon: Workflow,
      title: 'CI 流水线|CI pipelines',
      text: 'CI',
      grants: ['pipeline.view'],
    },
    {
      tool: 'cd_pipelines',
      icon: Rocket,
      title: 'CD 流水线|CD pipelines',
      text: 'CD',
      grants: ['release.create', 'release.view', 'deployments.view'],
    },
    {
      tool: 'services',
      icon: Activity,
      title: '服务状态|Service health',
      text: label('服务|Services'),
      grants: ['monitor.view'],
    },
  ].filter((item) => item.grants.some((grant) => permits(project, grant)))
}
const directory = usePages<Entry>(
  () => '/admin/projects?' + new URLSearchParams({ q: query.value.trim() }),
  undefined,
  'directory',
)
const { loading, error: loadError } = directory
let debounce: number
function refreshDirectory() {
  window.clearTimeout(debounce)
  directory.reset()
  void directory.load()
}
watch(query, () => {
  if (!isDirectory.value) return
  window.clearTimeout(debounce)
  directory.reset()
  loading.value = true
  debounce = window.setTimeout(refreshDirectory, 250)
})
if (isDirectory.value) refreshDirectory()
onBeforeUnmount(() => {
  window.clearTimeout(debounce)
  directory.reset()
})
const mine = computed(() => new Map(props.projects.map((p) => [p.id, p])))
const matches = computed(() =>
  props.projects.filter((p) =>
    (p.name + ' ' + p.slug).toLowerCase().includes(query.value.trim().toLowerCase()),
  ),
)
const { pageRows, pageNumber, pageCount } = useLocalPages(
  () => matches.value,
  [query],
  20,
  'projects',
)
const filtered = computed<Entry[]>(() =>
  isDirectory.value ? directory.items.value : pageRows.value,
)
const paged = computed(() => (isDirectory.value ? directory.knownPages.value : pageCount.value) > 1)
function roleNames(id: string) {
  if (props.me.is_admin) return t('shell.admin')
  const p = mine.value.get(id)
  return p ? p.roles.map((r) => roleLabel(r, p)).join(' · ') : '—'
}
const open = ref(false)
const name = ref('')
const slug = ref('')
const maintainer = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const slugPattern = '^[a-z0-9]([a-z0-9\\-]{0,61}[a-z0-9])?$'
const validSlug = computed(() => new RegExp(slugPattern).test(slug.value))
const ready = computed(
  () =>
    props.me.is_admin &&
    !busy.value &&
    !!name.value.trim() &&
    validSlug.value &&
    !!maintainer.value &&
    maintainer.value !== props.me.id,
)
const submit = mutation()
function beginCreate() {
  open.value = true
  error.value = notice.value = maintainer.value = name.value = slug.value = ''
}
async function create() {
  if (!ready.value) return
  busy.value = true
  error.value = ''
  try {
    await submit('/projects', {
      name: name.value,
      slug: slug.value,
      maintainer_id: maintainer.value,
    })
    notice.value = name.value
    name.value = slug.value = maintainer.value = query.value = ''
    open.value = false
    refreshDirectory()
    emit('refresh')
  } catch (err) {
    error.value = explain(err)
  } finally {
    busy.value = false
  }
}
const draft = ref<Pick<Project, 'name' | 'builds_paused' | 'settings_version'>>()
const changed = computed(
  () =>
    draft.value &&
    draft.value.name.trim() &&
    (draft.value.name.trim() !== selected.value?.name ||
      draft.value.builds_paused !== selected.value?.builds_paused),
)
const saving = ref(false)
const saveError = ref('')
const settingNotice = ref('')
const selected = ref<Project>()

function editSettings(id: string) {
  const p = mine.value.get(id)
  if (!p || !permits(p, 'project.manage')) return
  selected.value = p
  settingNotice.value = saveError.value = ''
  const { name, builds_paused, settings_version } = selected.value!
  draft.value = { name, builds_paused, settings_version }
}
async function saveSettings() {
  if (!draft.value || !selected.value || !changed.value || saving.value) return
  saving.value = true
  saveError.value = ''
  try {
    await submit(
      '/projects/' + selected.value.id,
      { ...draft.value, name: draft.value.name.trim() },
      'PATCH',
    )
    draft.value = undefined
    settingNotice.value = 'saved'
    if (props.me.is_admin) void directory.load()
    emit('refresh')
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) {
      draft.value = undefined
      settingNotice.value = 'conflict'
      if (props.me.is_admin) void directory.load()
      emit('refresh')
    } else saveError.value = explain(e)
  } finally {
    saving.value = false
  }
}
function text(zh: string, en: string) {
  return locale.value === 'en' ? en : zh
}
function canEdit(id: string) {
  const p = mine.value.get(id)
  return !!p && permits(p, 'project.manage')
}
</script>

<template>
  <div class="bar">
    <h2>
      {{
        pick
          ? label('选择项目|Choose project') + ' · ' + pickName
          : me.is_admin
            ? t('projects.all')
            : label('我的项目|My projects')
      }}
      <span v-if="!loading && !loadError" class="count">{{
        paged ? t('workspace.pageCount', { count: filtered.length }) : filtered.length
      }}</span>
    </h2>
    <div class="actions">
      <label class="search"
        ><Search /><input
          type="search"
          v-model="query"
          maxlength="100"
          :aria-label="t('projects.search')"
          :placeholder="t('projects.search')"
          :title="t('projects.placeholder')"
      /></label>
      <button v-if="isDirectory" class="primary" @click="beginCreate">
        <Plus />{{ t('projects.new') }}
      </button>
    </div>
  </div>
  <p v-if="settingNotice === 'saved'" role="status" class="success">
    {{ text('项目设置已更新', 'Project settings updated') }}
  </p>
  <p v-if="settingNotice === 'conflict'" role="alert" class="error">
    {{
      text(
        '他人已更新项目设置。请核对最新内容后再编辑。',
        'Project settings changed. Review the latest values before editing.',
      )
    }}
  </p>
  <p v-if="notice" class="success" role="status">{{ t('projects.created', { name: notice }) }}</p>
  <p v-if="loadError" class="error" role="alert">
    {{ translateError(loadError) }}
    <button @click="refreshDirectory">{{ t('shell.retry') }}</button>
  </p>
  <p v-else-if="loading" role="status">{{ t('shell.loading') }}</p>
  <section
    v-else-if="filtered.length"
    class="card records-list projects"
    :class="{ directory: isDirectory }"
  >
    <div class="record labels">
      <span>{{ t('projects.name') }}</span>
      <span v-if="isDirectory">{{ label('维护者|Maintainers') }}</span>
      <span>{{ label('我的角色|My roles') }}</span>
      <span>{{ pick ? label('前往|Open') : t('workspace.actions') }}</span>
    </div>
    <div class="record" v-for="p in filtered" :key="p.id">
      <RouterLink class="project" :to="'/projects/' + p.id + '/' + (pick || 'home')">
        <span class="project-initial" aria-hidden="true">{{
          Array.from(p.name)[0]?.toUpperCase()
        }}</span>
        <span class="project-title">
          <CellText :text="p.name" />
          <code><CellText :text="p.slug" /></code>
        </span>
      </RouterLink>
      <CellText
        v-if="isDirectory"
        class="secondary"
        :text="p.maintainers?.map(displayName).join(' · ') || '—'"
      />
      <CellText class="secondary" :text="roleNames(p.id)" />
      <div class="project-shortcuts">
        <RouterLink v-if="pick" :to="'/projects/' + p.id + '/' + pick"
          >{{ pickName }}<ChevronRight
        /></RouterLink>
        <template v-else>
          <RouterLink
            v-for="link in shortcuts(p.id)"
            :key="link.tool"
            :to="destination(link.tool, mine.get(p.id))"
            :aria-label="p.name + ' · ' + label(link.title)"
            :title="label(link.title)"
          >
            <component :is="link.icon" />{{ link.text }}
          </RouterLink>
          <button v-if="canEdit(p.id)" class="text" @click="editSettings(p.id)">
            <Pencil />{{ label('编辑|Edit') }}
          </button>
          <RouterLink v-else-if="!shortcuts(p.id).length" :to="'/projects/' + p.id + '/home'"
            >{{ label('概览|Overview') }}<ChevronRight
          /></RouterLink>
        </template>
      </div>
    </div>
  </section>
  <section v-else class="card empty">
    <FolderKanban />
    <h2>{{ query ? t('projects.noResults') : t('projects.empty') }}</h2>
    <p v-if="query">
      {{ t('projects.retry') }}
      <button class="text" @click="query = ''">{{ t('projects.clear') }}</button>
    </p>
    <p v-else>
      {{ me.is_admin ? t('projects.adminHint') : t('projects.join') }}
    </p>
  </section>
  <ListPager
    v-if="isDirectory"
    cursor
    :model-value="directory.pageNumber.value"
    :pages="directory.knownPages.value"
    @update:model-value="directory.load"
    :disabled="loading"
  />
  <ListPager v-else v-model="pageNumber" :pages="pageCount" />
  <Modal v-if="open && me.is_admin" :title="t('projects.new')" :busy :error @close="open = false">
    <form @submit.prevent="create">
      <fieldset :disabled="busy">
        <label
          >{{ t('projects.name')
          }}<input
            required
            autofocus
            maxlength="100"
            v-model.trim="name"
            :placeholder="t('projects.example')"
        /></label>
        <label
          >{{ t('projects.slug')
          }}<input
            required
            maxlength="63"
            v-model.trim="slug"
            :pattern="slugPattern"
            autocapitalize="none"
            :spellcheck="false"
            :aria-invalid="!!slug && !validSlug"
            placeholder="payment-service"
            aria-describedby="slug-hint"
        /></label>
        <small id="slug-hint" aria-live="polite" :class="{ danger: slug && !validSlug }">{{
          t(slug && !validSlug ? 'projects.invalidSlug' : 'projects.slugHint')
        }}</small>
        <PersonPicker
          v-model="maintainer"
          :label="t('projects.maintainer')"
          :exclude="me.id"
          path="/principals"
        />
        <small>{{ t('projects.ownership') }}</small>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="open = false">
          {{ t('workspace.cancel') }}</button><button class="primary" :disabled="!ready">
          {{ t('projects.create') }}
        </button>
      </div>
    </form>
  </Modal>
  <Modal
    v-if="draft && selected && canEdit(selected.id)"
    :title="text('编辑项目设置', 'Edit project settings')"
    :busy="saving"
    :error="saveError"
    @close="draft = undefined"
  >
    <form @submit.prevent="saveSettings">
      <label
        >{{ t('projects.name')
        }}<input name="name" v-model="draft.name" required maxlength="100" :disabled="saving"
      /></label>
      <label class="pause"
        ><input
          name="builds_paused"
          type="checkbox"
          v-model="draft.builds_paused"
          :disabled="saving"
        />{{ text('暂停新构建和重跑', 'Pause new builds and reruns') }}</label
      >
      <p>
        {{
          text(
            '已排队或正在运行的构建将继续执行，仍可取消。发布和回退不受影响。',
            'Queued and running builds continue and can still be canceled. Releases and rollbacks are unaffected.',
          )
        }}
      </p>
      <div class="actions">
        <button type="button" :disabled="saving" @click="draft = undefined">
          {{ text('取消', 'Cancel') }}
        </button>
        <button type="submit" class="primary" :disabled="!changed || saving">
          {{ text('保存设置', 'Save settings') }}
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.pause {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 16px;
}
.pause input {
  width: 16px;
  height: 16px;
  flex: none;
}

.projects {
  --columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(270px, 1.1fr);
}
.directory {
  --columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(0, 1fr) minmax(280px, 1.25fr);
}
.record .project {
  gap: 10px;
  color: var(--ink);
  font-weight: 650;
}
.project:hover {
  color: var(--link);
}
.project-initial {
  display: grid;
  place-items: center;
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  background: var(--active);
  color: var(--active-text);
  font-size: 16px;
}
.project-title {
  display: grid;
  min-width: 0;
  gap: 1px;
}
.project-title code {
  font-weight: 400;
  color: var(--muted);
  min-width: 0;
}
.project-shortcuts {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 14px;
  font-size: 13px;
}
.project-shortcuts a {
  min-height: 32px;
  font-weight: 550;
}
.project-shortcuts :deep(svg) {
  width: 15px;
  height: 15px;
}
.project-shortcuts button {
  font-size: inherit;
  padding: 3px 0;
}
@container (max-width: 740px) {
  .record.labels {
    display: none;
  }
  .record:not(.labels) {
    grid-template-columns: minmax(0, 1fr) minmax(72px, auto);
    gap: 4px 12px;
  }
  .record .project {
    grid-row: 1/3;
  }
  .record .secondary {
    justify-self: end;
    max-width: 100%;
    font-size: 12px;
  }
  .record .project-shortcuts {
    grid-column: 1/-1;
    justify-self: start;
  }
}
@media (max-width: 600px) {
  .bar .actions {
    width: 100%;
  }
  .search {
    min-width: 0;
    flex: 1;
  }
}
</style>
