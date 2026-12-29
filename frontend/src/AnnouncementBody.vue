<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ body: string; format?: 'plain' | 'markdown' }>()
interface Token {
  tag: 'span' | 'code' | 'strong' | 'em' | 'a'
  text: string
  href?: string
}
// A deliberately small syntax. Vue escapes all text, including raw HTML.
// Hrefs are canonical HTTP(S) URLs only, with no credentials or relative paths.
function safeURL(value: string) {
  if (!/^https?:\/\//i.test(value)) return
  try {
    const url = new URL(value)
    if (!url.username && !url.password) return url.href
  } catch {
    return
  }
}
function tokens(value: string) {
  const result: Token[] = []
  let start = 0
  for (const match of value.matchAll(
    /\*\*([^*]+)\*\*|\*([^*]+)\*|`([^`]+)`|\[([^\]]+)\]\(([^\s)]+)\)/g,
  )) {
    const [full, bold, italic, code, link, url] = match
    if (match.index > start) result.push({ tag: 'span', text: value.slice(start, match.index) })
    if (link) {
      const href = safeURL(url)
      result.push(href ? { tag: 'a', text: link, href } : { tag: 'span', text: full })
    } else
      result.push({ tag: bold ? 'strong' : italic ? 'em' : 'code', text: bold || italic || code })
    start = match.index + full.length
  }
  if (start < value.length) result.push({ tag: 'span', text: value.slice(start) })
  return result
}
const lines = computed(() =>
  props.body.split(/\r?\n/).map((line) => {
    const marker = line.match(/^(?:#{1,3}|-|>) /)?.[0] || ''
    const tag = marker.startsWith('#') ? 'h4' : marker === '> ' ? 'blockquote' : 'p'
    return { tag, list: marker === '- ', parts: tokens(line.slice(marker.length)) }
  }),
)
</script>
<template>
  <div class="announcement-body">
    <template v-if="format === 'markdown'">
      <component v-for="(line, i) in lines" :key="i" :is="line.tag" :class="{ bullet: line.list }">
        <component
          v-for="(part, j) in line.parts"
          :key="j"
          :is="part.tag"
          :href="part.href"
          :target="part.href ? '_blank' : undefined"
          :rel="part.href ? 'noopener noreferrer' : undefined"
          >{{ part.text }}</component
        >
      </component>
    </template>
    <template v-else>{{ body }}</template>
  </div>
</template>
<style scoped>
.announcement-body {
  color: var(--ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.75;
  margin: 16px 0;
}
p,
h4,
blockquote {
  margin: 0;
  min-height: 1em;
  color: inherit;
}
h4 {
  font-size: 16px;
  margin: 10px 0 4px;
}
blockquote {
  border-left: 3px solid var(--accent);
  padding-left: 12px;
  color: var(--muted);
}
.bullet {
  display: list-item;
  list-style: disc;
  margin-left: 1.4em;
}
code {
  padding: 2px 5px;
  background: var(--subtle);
  border-radius: 4px;
}
a {
  text-decoration: underline;
  text-underline-offset: 3px;
}
</style>
