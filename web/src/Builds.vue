<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  Ban,
  CircleCheck,
  CircleX,
  Clock,
  Download,
  Hammer,
  Loader,
  Play,
  RefreshCw,
  RotateCcw,
} from '@lucide/vue'
import { ApiError, explain, mutation, page, request, type Project, type Run } from './api'
import Modal from './Modal.vue'

defineOptions({ inheritAttrs: false })
interface Option {
  ref: string
  name: string
}
interface BuildOptions {
  templates: Option[]
  sources: (Option & { sha: string })[]
}
const props = defineProps<{ project: Project }>()
const canStart = props.project.roles.includes('developer')
const canDownload = props.project.roles.some((r) =>
  ['developer', 'tester', 'publisher'].includes(r),
)
const path = '/projects/' + props.project.id
const rows = ref<Run[]>([])
const cursors = ref([''])
const next = ref('')
const error = ref('')
const loading = ref(false)
const busy = ref(false)
const open = ref(false)
const options = ref<BuildOptions>()
const template = ref('')
const source = ref('')
const formError = ref('')
const submit = mutation()
const submitAction = mutation()
type Action = 'cancel' | 'rerun'
const action = ref<{ id: string; kind: Action }>()
const reason = ref('')
const reasonLength = computed(() => [...reason.value.trim()].length)
const validReason = computed(() => reasonLength.value > 0 && reasonLength.value <= 500)
const actionError = ref('')
const allowed = computed(() => {
  const target = action.value
  if (!target) return false
  const run = rows.value.find((row) => row.id === target.id)
  return target.kind === 'cancel' ? run?.can_cancel : run?.can_rerun
})
const status = {
  pending: ['排队中', Clock],
  running: ['构建中', Loader],
  succeeded: ['成功', CircleCheck],
  failed: ['失败', CircleX],
  canceled: ['已取消', Ban],
} as const
const controller = new AbortController()
let timer: number
let loadVersion = 0
async function load(silent = false) {
  if (controller.signal.aborted) return
  const version = ++loadVersion
  clearTimeout(timer)
  loading.value = true
  if (!silent) error.value = ''
  try {
    const result = await page<Run>(path + '/runs', cursors.value.at(-1), controller.signal)
    if (version !== loadVersion) return
    rows.value = result.items
    next.value = result.next_cursor
    error.value = ''
  } catch (err) {
    if (version === loadVersion) error.value = explain(err)
  } finally {
    if (version === loadVersion) loading.value = false
    if (
      version === loadVersion &&
      !controller.signal.aborted &&
      rows.value.some((r) => ['pending', 'running'].includes(r.status))
    ) {
      timer = window.setTimeout(() => {
        if (!document.hidden) void load(true)
      }, 3000)
    }
  }
}
function navigate(forward: boolean) {
  if (forward) cursors.value.push(next.value)
  else cursors.value.pop()
  rows.value = []
  void load()
}
function resume() {
  if (!document.hidden && !loading.value) void load(true)
}
function confirmAction(id: string, kind: Action) {
  reason.value = ''
  actionError.value = ''
  action.value = { id, kind }
}
async function applyAction() {
  const target = action.value
  if (busy.value || !target || !allowed.value || !validReason.value) return
  busy.value = true
  actionError.value = ''
  try {
    await submitAction(path + '/runs/' + target.id + '/' + target.kind, {
      reason: reason.value.trim(),
    })
    if (target.kind === 'rerun') cursors.value = ['']
    action.value = undefined
    await load()
  } catch (err) {
    actionError.value = explain(err)
    if (err instanceof ApiError && [403, 404, 409].includes(err.status)) await load()
  } finally {
    busy.value = false
  }
}
async function choose() {
  open.value = true
  busy.value = true
  formError.value = ''
  options.value = undefined
  try {
    const result = await request<BuildOptions>(path + '/build_options', {
      signal: controller.signal,
    })
    options.value = result
    template.value = result.templates[0]?.ref ?? ''
    source.value = result.sources[0]?.ref ?? ''
    if (!template.value || !source.value) formError.value = '没有可用的构建模板或来源。'
  } catch (err) {
    formError.value = explain(err)
  } finally {
    busy.value = false
  }
}
async function run() {
  if (busy.value || !options.value) return
  busy.value = true
  try {
    await submit(path + '/runs', { template_ref: template.value, source_ref: source.value })
    cursors.value = ['']
    open.value = false
    await load()
  } catch (err) {
    formError.value = explain(err)
  } finally {
    busy.value = false
  }
}
onMounted(() => {
  void load()
  document.addEventListener('visibilitychange', resume)
})
onBeforeUnmount(() => {
  controller.abort()
  clearTimeout(timer)
  document.removeEventListener('visibilitychange', resume)
})
</script>
<template>
  <div class="bar">
    <div>
      <h2>持续集成</h2>
      <p>仅支持本地内置样例构建，生成并校验 ZIP 制品。</p>
    </div>
    <div class="actions">
      <button :disabled="loading" aria-label="刷新构建记录" @click="load()"><RefreshCw /></button>
      <button class="primary" v-if="canStart" :disabled="loading || busy" @click="choose">
        <Play />运行构建
      </button>
    </div>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <section class="card" v-if="rows.length">
    <details v-for="r in rows" :key="r.id">
      <summary>
        <span class="badge" :class="r.status"
          ><component :is="status[r.status][1]" />{{ status[r.status][0] }}</span
        >
        <strong>#{{ r.id }}</strong
        ><span
          >{{ r.source_ref }} <small v-if="r.rerun_of">重跑自 #{{ r.rerun_of }}</small></span
        >
        <time :datetime="r.created_at">{{
          new Date(r.created_at).toLocaleString('zh-CN', { hour12: false })
        }}</time>
      </summary>
      <dl>
        <dt>模板</dt>
        <dd>{{ r.template_ref }}</dd>
        <dt>源码摘要</dt>
        <dd>
          <code>{{ r.sha || '尚未生成' }}</code>
        </dd>
        <dt>制品摘要</dt>
        <dd>
          <code>{{ r.artifact_digest || '尚未生成' }}</code>
        </dd>
        <template v-if="r.reason"
          ><dt>原因</dt>
          <dd>{{ r.reason }}</dd></template
        >
        <template v-if="r.status === 'succeeded' && r.artifact_digest && canDownload">
          <dt>制品</dt>
          <dd>
            <a :href="'/api' + path + '/artifacts/' + r.id + '/download'" download
              ><Download />下载 ZIP</a
            >
          </dd>
        </template>
        <template v-if="r.can_rerun || r.can_cancel">
          <dt>操作</dt>
          <dd>
            <button v-if="r.can_rerun" :disabled="busy" @click="confirmAction(r.id, 'rerun')">
              <RotateCcw />重跑构建
            </button>
            <button
              v-if="r.can_cancel"
              class="danger"
              :disabled="busy"
              @click="confirmAction(r.id, 'cancel')"
            >
              <Ban />取消构建
            </button>
          </dd>
        </template>
      </dl>
    </details>
  </section>
  <section v-else-if="!error" class="card empty" role="status">
    <Hammer />
    <h2>{{ loading ? '正在加载…' : '暂无构建记录' }}</h2>
    <p v-if="!loading">
      {{ canStart ? '选择模板与样例来源，运行首次构建。' : '项目开发者可发起首次构建。' }}
    </p>
  </section>
  <div class="actions" v-if="next || cursors.length > 1">
    <button :disabled="loading || cursors.length === 1" @click="navigate(false)">上一页</button>
    <button :disabled="loading || !next" @click="navigate(true)">下一页</button>
  </div>
  <Modal
    v-if="action"
    :title="(action.kind === 'cancel' ? '取消构建 #' : '重跑构建 #') + action.id"
    :busy
    :error="actionError"
    @close="action = undefined"
  >
    <form @submit.prevent="applyAction">
      <fieldset :disabled="busy || !allowed">
        <p v-if="!allowed" role="status">
          构建状态或权限已变化，本次操作已不可用。请关闭后查看最新记录。
        </p>
        <p v-else-if="action.kind === 'cancel'">取消后将保留本次构建记录，无法继续此次执行。</p>
        <p v-else>沿用原构建的模板和来源，新建一条构建记录。</p>
        <label
          >操作理由<input
            type="text"
            name="reason"
            v-model="reason"
            required
            autofocus
            aria-describedby="reason-limit"
            :aria-invalid="reasonLength > 500"
        /></label>
        <small id="reason-limit" :class="{ danger: reasonLength > 500 }"
          >去除首尾空格后限 1–500 个字符，当前 {{ reasonLength }} 个。</small
        >
      </fieldset>
      <div class="actions">
        <button type="button" :disabled="busy" @click="action = undefined">返回</button>
        <button
          :class="action.kind === 'cancel' ? 'destructive' : 'primary'"
          :disabled="busy || !allowed || !validReason"
        >
          {{ action.kind === 'cancel' ? '确认取消' : '确认重跑' }}
        </button>
      </div>
    </form>
  </Modal>
  <Modal v-if="open" title="运行本地样例构建" :busy :error="formError" @close="open = false">
    <form @submit.prevent="run">
      <fieldset v-if="options" :disabled="busy">
        <label
          >模板<select required v-model="template">
            <option v-for="t in options.templates" :key="t.ref" :value="t.ref">{{ t.name }}</option>
          </select></label
        >
        <label
          >来源<select required v-model="source">
            <option v-for="s in options.sources" :key="s.ref" :value="s.ref">{{ s.name }}</option>
          </select></label
        >
        <small>源码摘要 {{ options.sources.find((s) => s.ref === source)?.sha }}</small>
      </fieldset>
      <p v-else-if="busy" role="status">正在加载可用模板…</p>
      <div class="actions">
        <button type="button" :disabled="busy" @click="open = false">取消</button>
        <button class="primary" :disabled="busy || !options || !template || !source">
          确认运行
        </button>
      </div>
    </form>
  </Modal>
</template>
