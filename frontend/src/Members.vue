<script setup lang="ts">
import ListPager from './ListPager.vue'
import { useCursorPages } from './useCursorPages'
import { t, translateError, displayName } from './i18n'
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { UserPlus, RefreshCw } from '@lucide/vue'
import {
  ApiError,
  explain,
  page,
  mutation,
  roles as builtins,
  permits,
  type Role,
  type Project,
  type User,
  type Member,
} from './api'
import Modal from './Modal.vue'
import PersonPicker from './PersonPicker.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ project: Project; me: User }>()
const path = '/projects/' + props.project.id
const rows = ref<Member[]>([])
const history = useCursorPages('records')
const { pageNumber, knownPages, next } = history
const manage = computed(() => permits(props.project, 'members.manage'))
const custom = ref<Record<string, string>>({})
const roles = computed<Record<string, string>>(() => ({ ...builtins, ...custom.value }))
const last = computed(() => rows.value.filter((m) => m.roles.includes('maintainer')).length === 1)
const locked = (m: Member) =>
  last.value && !next.value && pageNumber.value === 1 && m.roles.includes('maintainer')
const mode = ref<'add' | 'edit' | 'remove'>()
const titles = { add: 'members.add', edit: 'members.edit', remove: 'members.remove' } as const
const notices = { add: 'members.added', edit: 'members.edited', remove: 'members.removed' } as const
const reviewList = ref(false)
const target = ref<Member>()
const principal = ref('')
const selected = ref<Role[]>([])
const grants = computed(() => selected.value.filter((role) => !target.value?.roles.includes(role)))
const revocations = computed(
  () => target.value?.roles.filter((role) => !selected.value.includes(role)) ?? [],
)
const ready = computed(() => {
  if (
    !manage.value ||
    !mode.value ||
    loading.value ||
    busy.value ||
    !principal.value ||
    principal.value === props.me.id
  )
    return false
  if (mode.value === 'remove') return !!target.value && !locked(target.value)
  return selected.value.length > 0 && (grants.value.length > 0 || revocations.value.length > 0)
})
function memberLabel(member: Member) {
  const name = displayName(member.display_name)
  const duplicate = rows.value.some(
    (m) => m.id !== member.id && displayName(m.display_name) === name,
  )
  return duplicate || next.value || pageNumber.value > 1
    ? name + ' · #' + member.principal_id
    : name
}
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const formError = ref('')
const notice = ref<keyof typeof notices>()
const submit = mutation()
const controller = new AbortController()
function navigate(target: number) {
  if (!history.jump(target)) return
  rows.value = []
  void load()
}
async function load() {
  if (controller.signal.aborted || loading.value) return
  loading.value = true
  reviewList.value = false
  error.value = ''
  try {
    let result
    do {
      result = await page<Member>(path + '/members', history.cursor.value, controller.signal)
    } while (!history.accept(result))
    if (
      manage.value ||
      result.items.some((member) => member.roles.some((code) => code.startsWith('custom_')))
    ) {
      const list = await page<{ code: string; name: string; builtin: boolean }>(
        path + '/roles',
        '',
        controller.signal,
      )
      custom.value = Object.fromEntries(
        list.items.filter((x) => !x.builtin).map((x) => [x.code, x.name]),
      )
    }
    rows.value = result.items
  } catch (err) {
    rows.value = []
    error.value = explain(err)
  } finally {
    loading.value = false
  }
}
function edit(action: NonNullable<typeof mode.value>, member?: Member) {
  formError.value = ''
  notice.value = undefined
  target.value = member
  mode.value = action
  principal.value = member?.principal_id || ''
  selected.value = member ? [...member.roles] : ['observer']
}
async function save() {
  if (!ready.value) return
  busy.value = true
  formError.value = ''
  const member = target.value
  try {
    if (!member)
      await submit(path + '/members', { principal_id: principal.value, roles: selected.value })
    else if (mode.value === 'remove')
      await submit(path + '/members/' + member.id, undefined, 'DELETE', member.version)
    else
      await submit(
        path + '/members/' + member.id,
        { roles: selected.value },
        'PATCH',
        member.version,
      )
    if (!member) history.reset()
    else if (mode.value === 'remove' && rows.value.length === 1 && pageNumber.value > 1)
      history.jump('previous')
    notice.value = mode.value
    mode.value = undefined
    await load()
  } catch (err) {
    if (err instanceof ApiError && [404, 409, 412].includes(err.status)) {
      mode.value = undefined
      await load()
      if (!error.value) {
        error.value = explain(err)
        reviewList.value = true
      }
    } else formError.value = explain(err)
  } finally {
    busy.value = false
  }
}
onMounted(load)
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <div class="bar">
    <h2>
      {{ t('members.title') }}
      <span v-if="!loading && (!error || reviewList)" class="count">{{
        knownPages > 1 ? t('workspace.pageCount', { count: rows.length }) : rows.length
      }}</span>
    </h2>
    <div class="actions">
      <button :aria-label="t('members.refresh')" :disabled="loading" @click="load">
        <RefreshCw />
      </button>
      <button v-if="manage" class="primary" :disabled="loading || busy" @click="edit('add')">
        <UserPlus />{{ t('members.add') }}
      </button>
    </div>
  </div>
  <p v-if="notice" role="status" class="success">{{ t(notices[notice]) }}</p>
  <p v-if="error" class="error" role="alert">
    {{ translateError(error) }} <span v-if="reviewList">{{ t('members.changed') }}</span>
    <button v-else @click="load">{{ t('shell.retry') }}</button>
  </p>
  <section v-if="!error || reviewList" class="card">
    <div v-if="loading" role="status" class="empty">{{ t('members.loading') }}</div>
    <div v-else-if="!rows.length" class="empty">{{ t('members.empty') }}</div>
    <template v-else>
      <div class="row heading">
        <span>{{ t('members.person') }}</span><span>{{ t('members.roles') }}</span
        ><span v-if="manage">{{ t('workspace.actions') }}</span>
      </div>
      <div v-for="m in rows" :key="m.id" class="row">
        <div class="person">
          <span class="avatar" aria-hidden="true">{{
            displayName(m.display_name).slice(0, 1)
          }}</span>{{ memberLabel(m)
          }}<small v-if="m.principal_id === me.id">{{ t('members.self') }}</small>
        </div>
        <div class="tags">
          <span v-for="r in m.roles" :key="r">{{ roles[r] }}</span>
        </div>
        <div class="actions" v-if="manage && m.principal_id !== me.id">
          <button
            class="text"
            :aria-label="t('members.editLabel', { name: memberLabel(m) })"
            @click="edit('edit', m)"
          >
            {{ t('members.edit') }}
          </button>
          <button
            class="text danger"
            :disabled="locked(m)"
            :title="locked(m) ? t('members.lastMaintainer') : undefined"
            :aria-label="t('members.removeLabel', { name: memberLabel(m) })"
            @click="edit('remove', m)"
          >
            {{ t('members.removeAction') }}
          </button>
        </div>
        <small v-else-if="manage">{{ t('members.selfHint') }}</small>
      </div>
    </template>
  </section>
  <ListPager
    cursor
    :model-value="pageNumber"
    :pages="knownPages"
    @update:model-value="navigate"
    :disabled="loading || busy"
  />
  <Modal v-if="mode" :title="t(titles[mode])" :error="formError" :busy @close="mode = undefined">
    <form @submit.prevent="save">
      <fieldset :disabled="busy">
        <PersonPicker
          v-if="!target"
          v-model="principal"
          :label="t('members.select')"
          :path="path + '/member_candidates'"
        />
        <p v-else-if="mode === 'remove'">
          {{ t('members.confirm', { name: memberLabel(target) }) }}
        </p>
        <strong v-else>{{ memberLabel(target) }}</strong>
        <fieldset v-if="mode !== 'remove'">
          <legend>{{ t('members.required') }}</legend>
          <small v-if="target && locked(target)">{{ t('members.lastMaintainer') }}</small>
          <div class="choices">
            <label v-for="(label, role) in roles" :key="role">
              <input
                type="checkbox"
                :value="role"
                v-model="selected"
                :disabled="role === 'maintainer' && !!target && locked(target)"
              />{{ label }}
            </label>
          </div>
          <div role="status" aria-atomic="true">
            <p v-if="!selected.length" class="danger">{{ t('members.needRole') }}</p>
            <p v-else-if="!grants.length && !revocations.length">{{ t('members.unchanged') }}</p>
            <template v-else>
              <p v-if="grants.length">
                {{ t('members.grant') }} · {{ grants.map((r) => roles[r]).join(', ') }}
              </p>
              <p v-if="revocations.length" class="danger">
                {{ t('members.revoke') }} · {{ revocations.map((r) => roles[r]).join(', ') }}
              </p>
              <p v-if="grants.includes('maintainer')">{{ t('members.maintainerWarning') }}</p>
            </template>
          </div>
          <small>{{ t('members.hint') }}</small>
        </fieldset>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="mode = undefined">
          {{ t('workspace.cancel') }}
        </button>
        <button :class="mode === 'remove' ? 'destructive' : 'primary'" :disabled="!ready">
          {{ mode === 'remove' ? t('members.confirmRemove') : t('workspace.save') }}
        </button>
      </div>
    </form>
  </Modal>
</template>
