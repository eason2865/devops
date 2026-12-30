<script setup lang="ts">
import { t, translateError } from './i18n'
import { ArrowRight, KeyRound } from '@lucide/vue'
import { ref } from 'vue'
import { ApiError, request, requestKey } from './api'

const emit = defineEmits<{ authenticated: [] }>()
const field = ref<HTMLInputElement>()
const busy = ref(false)
const error = ref('')

async function signIn() {
  const input = field.value
  if (busy.value || !input) return
  error.value = ''
  if (!input.value.trim()) {
    input.value = ''
    error.value = '请输入登录令牌。'
    return
  }
  busy.value = true
  try {
    // Clear before awaiting the network. No mutation cache or form state holds the token.
    const pending = request<void>('/auth/login', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Requested-With': 'fetch',
        'Idempotency-Key': requestKey(),
      },
      body: JSON.stringify({ token: input.value.trim() }),
      redirect: 'error',
    })
    input.value = ''
    await pending
    emit('authenticated')
  } catch (err) {
    error.value =
      err instanceof ApiError && [401, 403].includes(err.status)
        ? '令牌无效或已失效，请重新获取登录令牌。'
        : '登录失败，请稍后重试。'
  } finally {
    input.value = ''
    busy.value = false
  }
}
</script>

<template>
  <form autocomplete="off" @submit.prevent="signIn">
    <p id="token-help">
      {{ t('shell.loginHelp') }}
    </p>
    <label>
      {{ t('shell.token') }}
      <span class="token-field">
        <KeyRound aria-hidden="true" />
        <input
          ref="field"
          name="token"
          type="password"
          autocomplete="off"
          aria-describedby="token-help"
          required
          :disabled="busy"
        />
      </span>
    </label>
    <p v-if="error" role="alert" class="error">{{ translateError(error) }}</p>
    <button type="submit" class="primary" :disabled="busy">
      {{ busy ? t('shell.busy') : t('shell.login') }} <ArrowRight />
    </button>
  </form>
</template>
