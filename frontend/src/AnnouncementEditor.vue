<script setup lang="ts">
import { computed, ref, nextTick } from 'vue'
import { Bold, Italic, Heading, List, Code, Quote, Link2, Eye, Pencil } from '@lucide/vue'
import { label } from './navigation'
import Modal from './Modal.vue'
import AnnouncementBody from './AnnouncementBody.vue'

const props = defineProps<{
  admin: boolean
  projects: { id: string; name: string }[]
  busy: boolean
  error: string
}>()
const emit = defineEmits<{ close: []; publish: [scope: string, title: string, body: string] }>()
const scope = ref(props.admin ? '' : props.projects[0]?.id || '')
const title = ref('')
const body = ref('')
const input = ref<HTMLTextAreaElement>()
const preview = ref(false)
const tools = [
  { icon: Heading, name: '标题|Heading', before: '## ', after: '' },
  { icon: Bold, name: '粗体|Bold', before: '**', after: '**' },
  { icon: Italic, name: '斜体|Italic', before: '*', after: '*' },
  { icon: List, name: '列表|List', before: '- ', after: '' },
  { icon: Quote, name: '引用|Quote', before: '> ', after: '' },
  { icon: Code, name: '代码|Code', before: '`', after: '`' },
  { icon: Link2, name: '链接|Link', before: '[', after: '](https://)' },
]
const count = computed(() => [...body.value].length)
const valid = computed(
  () =>
    !!body.value.trim() &&
    !!title.value.trim() &&
    [...title.value].length <= 100 &&
    count.value <= 2000 &&
    (props.admin || !!scope.value),
)
async function format(tool: (typeof tools)[number]) {
  const el = input.value
  if (!el) return
  const { selectionStart: start, selectionEnd: end } = el
  const value = body.value.slice(start, end) || label(tool.name)
  let prefix = tool.before
  if (!tool.after && start && body.value[start - 1] !== '\n') prefix = '\n' + prefix
  const inside = tool.after ? value : value.replaceAll('\n', '\n' + tool.before)
  body.value = body.value.slice(0, start) + prefix + inside + tool.after + body.value.slice(end)
  await nextTick()
  el.focus()
  const pos = start + prefix.length
  if (tool.before === '[') {
    const url = pos + inside.length + 2
    el.setSelectionRange(url, url + 8)
  } else el.setSelectionRange(pos, pos + inside.length)
}
function submit() {
  if (valid.value && !props.busy)
    emit('publish', scope.value, title.value.trim(), body.value.trim())
}
</script>
<template>
  <Modal
    class="announcement-editor"
    :busy
    :error
    :title="label('发布公告|Publish announcement')"
    @close="emit('close')"
  >
    <form @submit.prevent="submit">
      <fieldset :disabled="busy">
        <label
          >{{ label('可见范围|Audience') }}
          <select v-searchable v-model="scope" name="scope">
            <option v-if="admin" value="">{{ label('全平台用户|All platform users') }}</option>
            <option v-for="p in projects" :key="p.id" :value="p.id">
              {{ p.name }} · #{{ p.id }}
            </option>
          </select>
        </label>
        <label
          >{{ label('标题|Title') }}<input name="title" v-model="title" required maxlength="100"
        /></label>
        <div class="editor">
          <div class="tools">
            <button
              v-for="tool in tools"
              :key="tool.before"
              type="button"
              class="icon"
              :title="label(tool.name)"
              :aria-label="label(tool.name)"
              :disabled="preview"
              @click="format(tool)"
            >
              <component :is="tool.icon" />
            </button>
            <button type="button" class="text" :aria-pressed="preview" @click="preview = !preview">
              <component :is="preview ? Pencil : Eye" />{{
                label(preview ? '编辑|Edit' : '预览|Preview')
              }}
            </button>
          </div>
          <AnnouncementBody
            v-if="preview"
            :body="body.trim() || label('暂无内容|No content yet')"
            format="markdown"
          />
          <textarea
            v-else
            ref="input"
            name="body"
            v-model="body"
            rows="7"
            required
            :aria-label="label('公告内容|Announcement')"
            :placeholder="
              label(
                '输入公告内容，选中文字应用格式|Write your announcement. Select text to format it.',
              )
            "
            @keydown.ctrl.b.prevent="format(tools[1])"
            @keydown.meta.b.prevent="format(tools[1])"
          />
        </div>
        <small :class="{ danger: count > 2000 }"
          >{{ label('支持工具栏中的 Markdown 格式|Supports Markdown shown in the toolbar') }} ·
          {{ count }} / 2000</small
        >
        <div class="actions">
          <button type="button" @click="emit('close')">{{ label('取消|Cancel') }}</button><button
            class="primary"
            :disabled="!valid"
          >
            {{ label('发布公告|Publish announcement') }}
          </button>
        </div>
      </fieldset>
    </form>
  </Modal>
</template>
<style scoped>
.announcement-editor {
  width: min(710px, 96vw);
  padding: clamp(14px, 3vw, 24px);
  max-height: 94dvh;
}
fieldset {
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
}
select,
input {
  min-width: 0;
  width: 100%;
}
.editor {
  border: 1px solid var(--line);
  border-radius: 8px;
  overflow: hidden;
}
.tools {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-wrap: wrap;
  padding: 4px;
  background: var(--subtle);
}
.tools button {
  min-width: 34px;
  min-height: 34px;
  padding: 6px;
}
.tools .text {
  margin-left: auto;
}
textarea,
.announcement-body {
  width: 100%;
  min-height: 145px;
  max-height: 45dvh;
  overflow: auto;
  margin: 0;
  padding: 12px;
}
textarea {
  display: block;
  font: inherit;
  line-height: 1.6;
  border: 0;
  background: var(--surface);
  color: var(--ink);
  resize: vertical;
  outline-offset: -2px;
}
.actions {
  flex-wrap: wrap;
}
@media (max-width: 600px) {
  textarea {
    font-size: 16px;
  }
  .actions button {
    font-size: 13px;
  }
}
</style>
