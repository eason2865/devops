import { ref, watchEffect } from 'vue'
import { workspaceMessages } from './workspaceMessages'
import { errorMessages } from './errorMessages'
import { shellMessages } from './shellMessages'

export type Locale = 'zh-CN' | 'en'
const storageKey = 'devops.locale'
export function resolveLocale(saved: string | null, browser: string): Locale {
  if (saved === 'zh-CN' || saved === 'en') return saved
  return /^zh(-|$)/i.test(browser) ? 'zh-CN' : 'en'
}

function initialLocale() {
  let saved = null
  try {
    saved = localStorage.getItem(storageKey)
  } catch {
    // Private browsing or disabled storage still allows in-memory switching.
  }
  return resolveLocale(saved, globalThis.navigator?.language ?? 'zh-CN')
}

export const locale = ref<Locale>(initialLocale())
export function setLocale(next: Locale) {
  locale.value = next
  try {
    localStorage.setItem(storageKey, next)
  } catch {
    // The current tab can continue without persistence.
  }
}

if (typeof document !== 'undefined') {
  watchEffect(
    () => {
      document.documentElement.lang = locale.value
    },
    { flush: 'sync' },
  )
  window.addEventListener('storage', (event) => {
    if (event.key === storageKey) locale.value = resolveLocale(event.newValue, navigator.language)
  })
}

const messages = { ...shellMessages, ...workspaceMessages }
export function t(key: keyof typeof messages, params: Record<string, string | number> = {}) {
  const text = messages[key][locale.value === 'en' ? 1 : 0]
  return text.replace(/\{(\w+)\}/g, (match, field) =>
    Object.hasOwn(params, field) ? String(params[field]) : match,
  )
}

export function translateError(message: string) {
  if (locale.value !== 'en') return message
  const request = /（请求编号 ([^）]+)）$/.exec(message)
  const body = request ? message.slice(0, request.index) : message
  const translated = Object.hasOwn(errorMessages, body) ? errorMessages[body] : body
  return translated + (request ? ' (Request ID: ' + request[1] + ')' : '')
}

// Display names are account data. Only role labels are translated.
export function displayName(name: string) {
  return name
}
