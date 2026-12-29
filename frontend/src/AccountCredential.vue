<script setup lang="ts">
import { computed, ref, nextTick } from 'vue'
import { Copy } from '@lucide/vue'
import { explain, mutation, type Principal } from './api'
import { label } from './navigation'
import Modal from './Modal.vue'

const props = defineProps<{ user?: Principal }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const submit = mutation()
const busy = ref(false)
const name = ref('')
const error = ref('')
const result = ref<Principal & { login_token?: string }>()
const field = ref<HTMLInputElement>()
const copyHint = ref('')
const title = computed(() =>
  result.value
    ? label('登录令牌|Login token')
    : props.user
      ? label('重置登录令牌|Reset login token')
      : label('新建用户|Create user'),
)

async function issue() {
  if (busy.value || result.value || (!props.user && !name.value.trim())) return
  busy.value = true
  error.value = ''
  try {
    const path = props.user ? '/admin/users/' + props.user.id + '/reset_login' : '/admin/users'
    result.value = await submit<Principal & { login_token?: string }>(
      path,
      props.user ? undefined : { display_name: name.value.trim() },
    )
    emit('changed')
    await nextTick()
    field.value?.focus()
  } catch (e) {
    error.value = explain(e)
  } finally {
    busy.value = false
  }
}
async function copy() {
  const token = result.value?.login_token
  if (!token) return
  try {
    await navigator.clipboard.writeText(token)
    copyHint.value = '已复制|Copied'
  } catch {
    field.value?.select()
    copyHint.value = '请手动复制|Copy the selected token manually'
  }
}
</script>

<template>
  <Modal :title :busy :error @close="emit('close')">
    <template v-if="result">
      <strong>{{ result.display_name }} #{{ result.id }}</strong>
      <template v-if="result.login_token">
        <p>
          {{
            label(
              '令牌只显示这一次。请通过安全渠道交给用户，用于登录控制台。|This token is shown once. Share it securely with the user for console sign-in.',
            )
          }}
        </p>
        <input
          ref="field"
          :aria-label="title"
          readonly
          autocomplete="off"
          spellcheck="false"
          :value="result.login_token"
          @click="field?.select()"
        />
      </template>
      <p v-else role="alert">
        {{
          label(
            '上次操作已完成。令牌无法再次显示，请重置登录令牌。|The previous request succeeded. Reset the login token to obtain a new one.',
          )
        }}
      </p>
      <div class="actions">
        <span v-if="copyHint" role="status">{{ label(copyHint) }}</span>
        <button v-if="result.login_token" @click="copy"><Copy />{{ label('复制|Copy') }}</button>
        <button class="primary" @click="emit('close')">
          {{ label('完成|Done') }}
        </button>
      </div>
    </template>
    <form v-else @submit.prevent="issue">
      <template v-if="user">
        <strong>{{ user.display_name }} #{{ user.id }}</strong>
        <p>
          {{
            label(
              '旧登录令牌、所有会话和个人访问令牌将立即失效。|The previous login token, all sessions and personal access tokens will be revoked immediately.',
            )
          }}
        </p>
      </template>
      <template v-else>
        <label
          >{{ label('用户名|User name')
          }}<input
            v-model="name"
            name="display_name"
            maxlength="64"
            autofocus
            required
            :disabled="busy"
            autocomplete="off"
        /></label>
        <p>
          {{
            label(
              '新用户默认无项目权限。请在项目成员中分配角色。|New users have no project access. Assign roles in Project members.',
            )
          }}
        </p>
      </template>
      <div class="actions">
        <button type="button" :disabled="busy" @click="emit('close')">
          {{ label('取消|Cancel') }}
        </button>
        <button
          type="submit"
          :disabled="busy || (!user && !name.trim())"
          :class="user ? 'destructive' : 'primary'"
        >
          {{ title }}
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
strong {
  overflow-wrap: anywhere;
}
input[readonly] {
  width: 100%;
  font-family: monospace;
}
.actions {
  margin-top: 16px;
}
</style>
