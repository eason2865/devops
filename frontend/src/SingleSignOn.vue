<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { LogIn } from '@lucide/vue'
import { request } from './api'
import { label } from './navigation'

const enabled = ref(false)
const busy = ref(false)
const failed = ref(new URLSearchParams(location.search).get('signin') === 'failed')
onMounted(async () => {
  try {
    enabled.value = (await request<{ enabled: boolean }>('/auth/oidc')).enabled
  } catch {
    enabled.value = false
  }
})
async function signIn() {
  if (busy.value) return
  busy.value = true
  try {
    const { url } = await request<{ url: string }>('/auth/oidc', {
      method: 'POST',
      headers: { 'X-Requested-With': 'fetch' },
    })
    if (new URL(url).protocol !== 'https:') throw new Error('Invalid identity provider')
    location.assign(url)
  } catch {
    failed.value = true
    busy.value = false
  }
}
</script>
<template>
  <button v-if="enabled" class="sso" :disabled="busy" @click="signIn">
    <LogIn />{{ label('统一身份登录|Single sign-on') }}
  </button>
  <p v-if="failed" role="alert" class="error">
    {{
      label(
        '统一登录失败，请重试或联系管理员核对账号绑定。|Sign-in failed. Retry or check your account mapping with an administrator.',
      )
    }}
  </p>
</template>
<style scoped>
.sso {
  width: 100%;
  margin-top: 12px;
}
</style>
