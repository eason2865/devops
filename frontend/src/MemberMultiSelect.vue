<script setup lang="ts">
import { X } from '@lucide/vue'
import type { Principal } from './api'
import type { RemoteOptions } from './useChoicePages'
import { label } from './navigation'

const props = defineProps<{
  name: string
  title: string
  remote: RemoteOptions
  items: Principal[]
  selected: Set<string>
  display: (person: Principal) => string
  chips: string
  hideTitle?: boolean
  placeholder?: string
}>()
const people = defineModel<Principal[]>({ required: true })

function add(event: Event) {
  const select = event.target as HTMLSelectElement
  const person = props.items.find((item) => item.id === select.value)
  select.value = ''
  if (!person || props.selected.has(person.id) || props.selected.size >= 20) return
  people.value = [...people.value, person]
  if (props.remote.query) props.remote.search('')
}
</script>

<template>
  <label>
    <span v-if="!hideTitle">{{ title }} · {{ selected.size }}/20</span>
    <select
      v-searchable="remote"
      :name
      :aria-label="title"
      :disabled="selected.size >= 20"
      @change="add"
    >
      <option value="" disabled selected>
        {{ placeholder || label('按名称或 #账号 ID 搜索添加|Search by name or #user ID') }}
      </option>
      <option
        v-for="person in items"
        :key="person.id"
        :value="person.id"
        :disabled="selected.has(person.id)"
      >
        {{ display(person) }}
      </option>
    </select>
  </label>
  <div v-if="people.length" class="members" :class="chips">
    <button
      v-for="person in people"
      :key="person.id"
      type="button"
      :aria-label="label('移除|Remove') + ' ' + display(person)"
      @click="people = people.filter((p) => p.id !== person.id)"
    >
      <span>{{ display(person) }}</span><X />
    </button>
  </div>
</template>

<style scoped>
.members {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 5px;
}
.members button {
  max-width: 100%;
  padding: 4px 8px;
  min-height: 30px;
  font-size: 13px;
  background: var(--subtle);
}
.members span {
  white-space: normal;
  overflow-wrap: anywhere;
}
.members svg {
  flex: none;
  width: 14px;
  height: 14px;
}
</style>
