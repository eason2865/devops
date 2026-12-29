<script setup lang="ts">
import { ChevronsUpDown, LogOut, KeyRound } from '@lucide/vue'
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { type User } from './api'
import { displayName, t } from './i18n'
import { label } from './navigation'

defineProps<{ me: User }>()
const emit = defineEmits<{ logout: []; navigate: [] }>()
const open = ref(false)
const root = ref<HTMLElement>()
const toggle = ref<HTMLButtonElement>()
function outside(e: Event) {
  if (!root.value?.contains(e.target as Node)) open.value = false
}
function dismiss(e: KeyboardEvent) {
  if (!open.value) return
  e.stopPropagation()
  open.value = false
  toggle.value?.focus()
}
onMounted(() => {
  document.addEventListener('pointerdown', outside)
  document.addEventListener('focusin', outside)
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', outside)
  document.removeEventListener('focusin', outside)
})
</script>

<template>
  <footer ref="root" @keydown.esc="dismiss">
    <button
      class="account"
      :title="displayName(me.display_name)"
      ref="toggle"
      :aria-expanded="open"
      aria-controls="account-options"
      :aria-label="displayName(me.display_name)"
      @click="open = !open"
    >
      <span class="avatar">{{ displayName(me.display_name).slice(0, 1) }}</span>
      <span class="identity-text">
        <strong>{{ displayName(me.display_name) }}</strong>
        <small>{{ me.is_admin ? t('shell.admin') : t('shell.user') }}</small>
      </span>
      <ChevronsUpDown />
    </button>
    <div v-show="open" id="account-options" @click="open = false">
      <RouterLink class="personal" to="/me/tokens" @click="emit('navigate')"
        ><KeyRound />{{ label('个人访问令牌|Personal access tokens') }}</RouterLink
      >
      <button @click="$emit('logout')"><LogOut />{{ t('shell.logout') }}</button>
    </div>
  </footer>
</template>

<style scoped>
footer {
  position: relative;
  padding: 9px;
}
footer button,
footer .personal {
  display: flex;
  align-items: center;
  color: var(--ink);
  font-size: 14px;
  border-radius: 8px;
  min-height: 40px;
  text-decoration: none;
  width: 100%;
  border: 0;
  background: none;
  justify-content: start;
  gap: 10px;
  padding: 8px 10px;
}
footer button:hover:enabled,
footer .personal:hover,
footer .personal.router-link-active,
.account[aria-expanded='true'] {
  background: var(--subtle);
}
.identity-text {
  flex: 1;
  text-align: left;
  min-width: 0;
}
strong {
  display: block;
  font-size: 13px;
  line-height: 1.3;
  white-space: normal;
  overflow-wrap: anywhere;
}
small {
  display: block;
  white-space: normal;
  font-size: 12px;
  font-weight: normal;
}
#account-options {
  position: absolute;
  bottom: calc(100% + 4px);
  left: 10px;
  width: max(216px, 100% - 20px);
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 10px;
  padding: 5px;
  box-shadow: 0 6px 22px #00172f24;
}
@media (min-width: 881px) {
  .compact .identity-text,
  .compact .account svg {
    display: none;
  }
  .compact .account {
    justify-content: center;
    padding: 6px 0;
  }
}
</style>
