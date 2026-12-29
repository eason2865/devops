<script setup lang="ts">
import { label } from './navigation'
import CellText from './CellText.vue'
import { usePages } from './usePages'
import { locale, t, displayName, translateError } from './i18n'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Pencil, ArrowUpRight, FolderKanban, Plus, Search } from '@lucide/vue'
import { ApiError, permits, explain, mutation, roleLabel, type Project, type User } from './api'
import PersonPicker from './PersonPicker.vue'
import Modal from './Modal.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ me: User; projects: Project[] }>()
const emit = defineEmits<{ refresh: [] }>()
type Entry = Pick<Project, 'id' | 'name' | 'slug'> & { maintainers?: string[] }
const query = ref('')
const currentPage = ref(0)
const directory = usePages<Entry>(
  () => '/admin/projects?' + new URLSearchParams({ q: query.value.trim() }),
)
const { loading, error: loadError } = directory
let debounce: number
function refreshDirectory() {
  window.clearTimeout(debounce)
  directory.reset()
  void directory.load()
}
watch(query, () => {
  currentPage.value = 0
  if (!props.me.is_admin) return
  window.clearTimeout(debounce)
  debounce = window.setTimeout(refreshDirectory, 250)
})
if (props.me.is_admin) refreshDirectory()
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
const filtered = computed<Entry[]>(() =>
  props.me.is_admin
    ? directory.items.value
    : matches.value.slice(currentPage.value * 20, currentPage.value * 20 + 20),
)
const previous = computed(() =>
  props.me.is_admin ? directory.previous.value : currentPage.value > 0,
)
const more = computed(() =>
  props.me.is_admin ? !!directory.next.value : (currentPage.value + 1) * 20 < matches.value.length,
)
function navigate(forward: boolean) {
  if (props.me.is_admin) void directory.load(forward ? 'next' : 'previous')
  else currentPage.value += forward ? 1 : -1
}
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
      {{ me.is_admin ? t('projects.all') : label('我的项目|My projects') }}
      <span v-if="!loading && !loadError" class="count">{{
        more || previous ? t('workspace.pageCount', { count: filtered.length }) : filtered.length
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
      <button v-if="me.is_admin" class="primary" @click="beginCreate">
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
    :class="{ directory: me.is_admin }"
  >
    <div class="record labels">
      <span>{{ t('projects.name') }}</span><span>{{ t('projects.slug') }}</span>
      <span v-if="me.is_admin">{{ label('维护者|Maintainers') }}</span>
      <span>{{ label('我的角色|My roles') }}</span><span>{{ t('workspace.actions') }}</span>
    </div>
    <div class="record" v-for="p in filtered" :key="p.id">
      <RouterLink class="project" :to="'/projects/' + p.id + '/home'"
        ><CellText :text="p.name" /><ArrowUpRight
      /></RouterLink>
      <code class="secondary"><CellText :text="p.slug" /></code>
      <CellText
        v-if="me.is_admin"
        class="secondary"
        :text="p.maintainers?.map(displayName).join(' · ') || '—'"
      />
      <CellText :text="roleNames(p.id)" /><button
        v-if="canEdit(p.id)"
        class="text"
        @click="editSettings(p.id)"
      >
        <Pencil />{{ label('编辑|Edit') }}</button
      ><span v-else>—</span>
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
  <div class="actions" v-if="more || previous">
    <button :disabled="!previous" @click="navigate(false)">
      {{ t('workspace.previous') }}</button><span class="page-index" aria-current="page">{{
      t('workspace.page', { n: me.is_admin ? directory.pageNumber.value : currentPage + 1 })
    }}</span
    ><button :disabled="!more" @click="navigate(true)">
      {{ t('workspace.next') }}
    </button>
  </div>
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
  --columns: 1.3fr 1fr 1fr auto;
}
.directory {
  --columns: 1.3fr 1fr 1fr 1fr auto;
}
.project {
  font-weight: 600;
}
@container (max-width:680px) {
  .record {
    grid-template-columns: 1.15fr 1fr;
  }
  .record > :nth-child(2) {
    text-align: right;
  }
  .projects:not(.directory) .record > :last-child {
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
