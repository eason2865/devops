<script setup lang="ts">
import { computed, ref } from 'vue'
import { Search } from '@lucide/vue'
import Modal from './Modal.vue'
import { label } from './navigation'
import { atomicPaths, stageName, stageSets, maxTasks, type TemplateKind } from './stages'
import { categories, tasks, nextTask, placeTask, type Column, type Position } from './pipelineTasks'
const props = defineProps<{ kind: TemplateKind; columns: Column[]; target: Position }>()
defineEmits<{ choose: [key: string]; close: [] }>()
const category = ref<keyof typeof categories>('all')
const query = ref('')
const supported = computed(() => [...stageSets[props.kind], ...Object.keys(atomicPaths)])
const tabs = computed(() =>
  Object.entries(categories).filter(
    ([key]) => key === 'all' || supported.value.some((task) => tasks[task].category === key),
  ),
)
const atCapacity = computed(
  () => props.columns.flatMap((column) => column.branches.flat()).length >= maxTasks,
)
const choices = computed(() =>
  supported.value
    .filter(
      (key) =>
        (category.value === 'all' || category.value === tasks[key].category) &&
        [stageName(key), key, label(tasks[key].description)]
          .join(' ')
          .toLowerCase()
          .includes(query.value.trim().toLowerCase()),
    )
    .map((key) => {
      const id = nextTask(props.columns, key)
      const allowed = !!placeTask(props.kind, props.columns, id, props.target)
      let note = Object.hasOwn(atomicPaths, key)
        ? label('配置任务|Configure task')
        : id === key
          ? label('添加|Add')
          : label('添加副本 #|Add copy #') + id.split('.')[1]
      if (!allowed) {
        if (atCapacity.value) note = label('任务数已达上限|Task limit reached')
        else if (
          props.target.mode === 'parallel' &&
          props.columns[props.target.index].branches.length >= 3
        )
          note = label('此阶段已满|Stage full')
        else note = label('所有打包须先于浏览器测试|Bundle all copies before browser tests')
      }
      return { key, id, note, allowed }
    }),
)
</script>
<template>
  <Modal
    class="task-picker"
    :title="
      label(
        target.mode === 'parallel'
          ? '添加并行分支|Add parallel branch'
          : target.mode === 'serial'
            ? '添加串行任务|Add sequential task'
            : '添加任务|Add task',
      )
    "
    :busy="false"
    error=""
    @close="$emit('close')"
  >
    <label class="search"
      ><Search /><input
        type="search"
        autofocus
        v-model="query"
        :aria-label="label('搜索任务|Search tasks')"
        :placeholder="label('搜索任务|Search tasks')"
    /></label>
    <div class="categories" role="group" :aria-label="label('任务类型|Task category')">
      <button
        v-for="[key, text] in tabs"
        :key="key"
        type="button"
        class="text"
        :aria-pressed="category === key"
        @click="category = key as keyof typeof categories"
      >
        {{ label(text) }}
      </button>
    </div>
    <p class="hint">
      {{
        label(
          '每条流水线最多 24 个任务，每阶段最多 3 条并行分支。分支内任务依次执行。|Up to 24 tasks per pipeline and 3 parallel branches per stage. Tasks in a branch run in sequence.',
        )
      }}
    </p>
    <div class="task-choices">
      <button
        v-for="item in choices"
        :key="item.key"
        :data-task="item.key"
        :disabled="!item.allowed"
        @click="$emit('choose', item.id)"
      >
        <component :is="tasks[item.key].icon" />
        <span
          ><strong>{{ stageName(item.key) }}</strong
          ><small>{{ label(tasks[item.key].description) }}</small
          ><span class="action">{{ item.note }}</span></span
        >
      </button>
    </div>
    <p v-if="!choices.length" class="empty" role="status">
      {{ label('没有匹配的任务|No matching tasks') }}
    </p>
  </Modal>
</template>
<style scoped>
.task-picker {
  width: min(780px, 95vw);
  padding: clamp(14px, 3vw, 24px);
  max-height: 91dvh;
}
.search,
.search input {
  width: 100%;
}
.categories {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  border-bottom: 1px solid var(--line);
  margin-top: 14px;
}
.categories button {
  border-radius: 0;
  border-bottom: 2px solid transparent;
  padding: 8px;
  color: var(--muted);
  font-size: 13px;
}
.categories [aria-pressed='true'] {
  border-color: var(--accent);
  color: var(--link);
  font-weight: 600;
}
.hint {
  font-size: 12px;
  margin: 10px 0;
}
.task-choices {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(280px, 100%), 1fr));
  gap: 10px;
}
.task-choices button {
  align-items: flex-start;
  justify-content: flex-start;
  text-align: start;
  white-space: normal;
  overflow-wrap: anywhere;
  padding: 14px;
  gap: 12px;
  min-width: 0;
}
.task-choices button:hover:enabled {
  border-color: var(--accent);
}
.task-choices svg {
  width: 36px;
  height: 36px;
  padding: 8px;
  color: var(--link);
  background: var(--active);
  border-radius: 9px;
}
.task-choices small {
  display: block;
  margin: 4px 0;
  font-weight: 400;
  line-height: 1.5;
}
.action {
  font-size: 12px;
  color: var(--link);
}
@media (max-width: 420px) {
  .categories {
    gap: 3px;
  }
  .task-choices button {
    padding: 10px;
  }
}
</style>
