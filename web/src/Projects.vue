<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowUpRight, FolderKanban, Plus, Search } from '@lucide/vue'
import { explain, mutation, roles, type Project, type User } from './api'
import PersonPicker from './PersonPicker.vue'
import Modal from './Modal.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ me: User; projects: Project[]; more: boolean; previous: boolean }>()
const emit = defineEmits<{ refresh: []; page: [next: boolean] }>()
const query = ref('')
const filtered = computed(() =>
  props.projects.filter((p) =>
    (p.name + ' ' + p.slug).toLowerCase().includes(query.value.trim().toLowerCase()),
  ),
)
const open = ref(false)
const name = ref('')
const slug = ref('')
const maintainer = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const submit = mutation()
function beginCreate() {
  open.value = true
  error.value = notice.value = maintainer.value = ''
}
async function create() {
  if (!props.me.is_admin || busy.value || !maintainer.value || maintainer.value === props.me.id)
    return
  busy.value = true
  error.value = ''
  try {
    await submit('/projects', {
      name: name.value,
      slug: slug.value,
      maintainer_id: maintainer.value,
    })
    notice.value = '已创建「' + name.value + '」。' + '项目仅对加入的成员可见。'
    name.value = slug.value = maintainer.value = query.value = ''
    open.value = false
    emit('refresh')
  } catch (err) {
    error.value = explain(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="bar">
    <div>
      <h1>
        全部项目 <span class="count">{{ projects.length }}</span>
      </h1>
      <p>选择项目，查看构建或管理成员。</p>
    </div>
    <button v-if="me.is_admin" class="primary" @click="beginCreate"><Plus />新建项目</button>
  </div>
  <p v-if="notice" class="success" role="status">{{ notice }}</p>
  <label class="search" v-if="projects.length"
    ><Search /><input
      type="search"
      v-model="query"
      aria-label="搜索项目"
      placeholder="搜索本页项目名称或标识"
  /></label>
  <div v-if="filtered.length" class="grid">
    <RouterLink
      class="card project"
      v-for="p in filtered"
      :key="p.id"
      :to="'/projects/' + p.id + '/runs'"
    >
      <div class="intro">
        <span class="tile">{{ p.slug.slice(0, 2).toUpperCase() }}</span>
        <div>
          <h2>{{ p.name }}</h2>
          <small>{{ p.slug }}</small>
        </div>
        <ArrowUpRight class="push" />
      </div>
      <div class="tags">
        <span v-for="r in p.roles" :key="r">{{ roles[r] }}</span>
      </div>
    </RouterLink>
  </div>
  <section v-else class="card empty">
    <FolderKanban />
    <h2>{{ projects.length ? '未找到匹配项目' : '暂无可访问的项目' }}</h2>
    <p v-if="projects.length">请尝试其他名称或项目标识。</p>
    <p v-else>
      {{
        me.is_admin
          ? '新建项目并指定首位维护者，或联系维护者加入现有项目。'
          : '请联系项目维护者，将你的账号添加为项目成员。'
      }}
    </p>
  </section>
  <div class="actions" v-if="more || previous">
    <button :disabled="!previous" @click="emit('page', false)">上一页</button
    ><button :disabled="!more" @click="emit('page', true)">下一页</button>
  </div>
  <Modal v-if="open && me.is_admin" title="新建项目" :busy :error @close="open = false">
    <form @submit.prevent="create">
      <fieldset :disabled="busy">
        <label
          >项目名称<input required maxlength="100" v-model.trim="name" placeholder="例如 支付服务"
        /></label>
        <label
          >项目标识<input
            required
            maxlength="63"
            v-model.trim="slug"
            pattern="[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?"
            placeholder="payment-service"
            aria-describedby="slug-hint"
        /></label>
        <small id="slug-hint">限小写字母、数字和中间的连字符，最长 63 位。</small>
        <PersonPicker v-model="maintainer" label="首位维护者" :exclude="me.id" path="/principals" />
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="open = false">取消</button
        ><button class="primary" :disabled="busy || !name || !maintainer">创建项目</button>
      </div>
    </form>
  </Modal>
</template>
