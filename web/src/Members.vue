<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { UserPlus, RefreshCw } from '@lucide/vue'
import {
  ApiError,
  explain,
  page,
  mutation,
  roles,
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
const manage = computed(() => props.project.roles.includes('maintainer'))
const last = computed(() => rows.value.filter((m) => m.roles.includes('maintainer')).length === 1)
const locked = (m: Member) =>
  last.value && !next.value && cursors.value.length === 1 && m.roles.includes('maintainer')
const mode = ref<'添加成员' | '修改角色' | '移除成员'>()
const target = ref<Member>()
const principal = ref('')
const selected = ref<Role[]>([])
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const formError = ref('')
const notice = ref('')
const submit = mutation()
const controller = new AbortController()
const cursors = ref([''])
const next = ref('')
function navigate(forward: boolean) {
  if (forward) cursors.value.push(next.value)
  else cursors.value.pop()
  void load()
}
async function load() {
  loading.value = true
  error.value = ''
  try {
    const result = await page<Member>(path + '/members', cursors.value.at(-1), controller.signal)
    rows.value = result.items
    next.value = result.next_cursor
  } catch (err) {
    rows.value = []
    error.value = explain(err)
  } finally {
    loading.value = false
  }
}
function edit(action: NonNullable<typeof mode.value>, member?: Member) {
  formError.value = notice.value = ''
  target.value = member
  mode.value = action
  principal.value = member?.principal_id || ''
  selected.value = member ? [...member.roles] : ['observer']
}
async function save() {
  if (busy.value || !principal.value || !selected.value.length) return
  busy.value = true
  formError.value = ''
  const member = target.value
  try {
    if (!member)
      await submit(path + '/members', { principal_id: principal.value, roles: selected.value })
    else if (mode.value === '移除成员')
      await submit(path + '/members/' + member.id, undefined, 'DELETE', member.version)
    else
      await submit(
        path + '/members/' + member.id,
        { roles: selected.value },
        'PATCH',
        member.version,
      )
    cursors.value = ['']
    notice.value = mode.value + '成功'
    mode.value = undefined
    await load()
  } catch (err) {
    if (err instanceof ApiError && [404, 409, 412].includes(err.status)) {
      mode.value = undefined
      await load()
      error.value = explain(err) + ' 请核对最新成员列表。'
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
      成员列表 <span class="count">{{ rows.length }}</span>
    </h2>
    <div class="actions">
      <button aria-label="刷新成员" :disabled="loading" @click="load"><RefreshCw /></button>
      <button v-if="manage" class="primary" @click="edit('添加成员')"><UserPlus />添加成员</button>
    </div>
  </div>
  <p v-if="notice" role="status" class="success">{{ notice }}</p>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <section class="card">
    <div v-if="loading" role="status" class="empty">正在加载成员…</div>
    <div v-else-if="!rows.length" class="empty">暂无成员</div>
    <template v-else>
      <div class="row heading">
        <span>成员</span><span>项目角色</span><span v-if="manage">操作</span>
      </div>
      <div v-for="m in rows" :key="m.id" class="row">
        <div class="person">
          <span class="avatar">{{ m.display_name.slice(0, 1) }}</span
          >{{ m.display_name }}<small v-if="m.principal_id === me.id">我</small>
        </div>
        <div class="tags">
          <span v-for="r in m.roles" :key="r">{{ roles[r] }}</span>
        </div>
        <div class="actions" v-if="manage && m.principal_id !== me.id">
          <button
            class="text"
            :aria-label="'修改' + m.display_name + '的角色'"
            @click="edit('修改角色', m)"
          >
            修改角色
          </button>
          <button
            class="text danger"
            :disabled="locked(m)"
            :aria-label="'移除' + m.display_name"
            @click="edit('移除成员', m)"
          >
            移除
          </button>
        </div>
        <small v-else-if="manage">不能修改本人权限</small>
      </div>
    </template>
  </section>
  <div class="actions" v-if="next || cursors.length > 1">
    <button :disabled="loading || cursors.length === 1" @click="navigate(false)">上一页</button
    ><button :disabled="loading || !next" @click="navigate(true)">下一页</button>
  </div>
  <Modal v-if="mode" :title="mode" :error="formError" :busy @close="mode = undefined">
    <form @submit.prevent="save">
      <fieldset :disabled="busy">
        <PersonPicker
          v-if="!target"
          v-model="principal"
          label="选择成员"
          :path="path + '/member_candidates'"
        />
        <p v-else-if="mode === '移除成员'">
          移除「{{ target.display_name }}」将撤销其全部项目访问权限。确定继续吗？
        </p>
        <strong v-else>{{ target.display_name }}</strong>
        <fieldset v-if="mode !== '移除成员'">
          <legend>项目角色（至少一个）</legend>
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
          <small>取消勾选并保存将撤销对应角色。所有成员均有基础查看权限。</small>
        </fieldset>
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="mode = undefined">取消</button>
        <button
          :class="mode === '移除成员' ? 'destructive' : 'primary'"
          :disabled="busy || !principal || !selected.length"
        >
          {{ mode === '移除成员' ? '确认移除' : '保存' }}
        </button>
      </div>
    </form>
  </Modal>
</template>
