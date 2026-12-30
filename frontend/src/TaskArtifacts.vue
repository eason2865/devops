<script setup lang="ts">
import { computed } from 'vue'
import { X } from '@lucide/vue'
import type { TaskOptions } from './api'
import { label } from './navigation'
import { taskName } from './stages'
import { acceptsFiles, consumersOf, maxInputs, producesFile } from './taskArtifacts'

const props = defineProps<{
  task: string
  options: Record<string, TaskOptions>
  upstream?: string[]
  readonly?: boolean
  archiveOutput?: boolean
}>()
const inputs = defineModel<string[]>({ required: true })
const consumers = computed(() => consumersOf(props.task, props.options))
const available = computed(() => props.upstream?.filter((id) => !inputs.value.includes(id)) ?? [])
const editing = computed(() => !props.readonly && acceptsFiles(props.task))
const output = computed(
  () =>
    consumers.value.length || props.archiveOutput || (editing.value && producesFile(props.task)),
)
function add(event: Event) {
  const select = event.target as HTMLSelectElement
  const id = select.value
  select.value = ''
  if (editing.value && available.value.includes(id) && inputs.value.length < maxInputs)
    inputs.value = [...inputs.value, id]
}
</script>

<template>
  <section v-if="editing || inputs.length || output" class="task-artifacts">
    <template v-if="editing || inputs.length">
      <strong
        >{{ label('上游产物|Upstream files') }}
        <span v-if="editing"> · {{ inputs.length }}/{{ maxInputs }}</span>
      </strong>
      <select
        v-if="editing && available.length && inputs.length < maxInputs"
        name="task_input"
        v-searchable
        :aria-label="label('添加上游产物|Add upstream file')"
        @change="add"
      >
        <option disabled selected value="">
          {{ label('选择产出文件的任务|Select a producer') }}
        </option>
        <option v-for="id in available" :value="id" :key="id">
          {{ taskName(id, options) }} · {{ id }}
        </option>
      </select>
      <small v-if="editing && !inputs.length && !available.length">{{
        label(
          '在前序阶段或当前分支的上游添加脚本任务，即可选择它的输出文件。|Add a script in an earlier stage or earlier in this branch to use its output.',
        )
      }}</small>
      <small v-else-if="editing">{{
        label(
          '上游脚本须写入 $DEVOPS_ARTIFACT。每个下游任务收到独立副本。|Each upstream script must write $DEVOPS_ARTIFACT. Each consumer receives its own copy.',
        )
      }}</small>
      <ul v-if="inputs.length">
        <li v-for="(id, i) in inputs" :key="id">
          <div>
            {{ taskName(id, options) }}
            <code>$DEVOPS_INPUT_DIR/{{ id }}</code>
          </div>
          <button
            type="button"
            v-if="editing"
            class="icon remove-input"
            :aria-label="label('移除产物 |Remove input ') + id"
            @click="inputs = inputs.filter((_, n) => i !== n)"
          >
            <X />
          </button>
        </li>
      </ul>
    </template>
    <div v-if="output" class="output">
      <strong>{{ label('输出文件|Output file') }}</strong>
      <code>$DEVOPS_ARTIFACT</code>
      <small v-if="consumers.length">
        {{ label('下游任务|Used by') }} ·
        {{ consumers.map((id) => taskName(id, options) + ' (' + id + ')').join(' · ') }}
      </small>
      <small v-if="archiveOutput">{{
        label(
          '归档文件须非空且不超过 1 MiB。|The archived file must be nonempty and at most 1 MiB.',
        )
      }}</small>
      <small v-else-if="editing">{{
        label(
          '有下游引用时须写入一个非空文件，最大 8 MiB。|When used downstream, write a nonempty file of at most 8 MiB.',
        )
      }}</small>
    </div>
  </section>
</template>

<style scoped>
.task-artifacts {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 6px;
  font-size: 13px;
  overflow-wrap: anywhere;
}
select {
  width: 100%;
  min-width: 0;
  text-overflow: ellipsis;
}
ul {
  padding: 0;
  margin: 0;
}
li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 6px 8px;
  background: var(--subtle);
  border-radius: 6px;
}
li + li {
  margin-top: 5px;
}
.output {
  display: grid;
  gap: 3px;
}
small,
code {
  display: block;
  color: var(--muted);
  font-size: 12px;
  line-height: 1.5;
}
code {
  color: var(--link);
}
.remove-input {
  min-height: 28px;
  padding: 4px;
}
</style>
