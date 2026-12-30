<script setup lang="ts">
import { computed, watch } from 'vue'
import { t, translateError } from './i18n'
import { label } from './navigation'
import { useChoicePages } from './useChoicePages'
import { publisherLabel, type Publisher, type PublisherDraft } from './publishers'
import MemberMultiSelect from './MemberMultiSelect.vue'

const props = defineProps<{ projectId: string }>()
const draft = defineModel<PublisherDraft>({ required: true })
const selected = computed(() => new Set(draft.value.people.map((person) => person.id)))
const { items, remote, load, reset } = useChoicePages<Publisher>(
  () => '/projects/' + props.projectId + '/publishers',
)
watch(
  () => draft.value.restricted,
  (restricted) => {
    if (restricted) void load()
    else reset()
  },
  { immediate: true },
)
</script>

<template>
  <label class="toggle">
    <input type="checkbox" name="restrict_publishers" v-model="draft.restricted" />
    {{ label('限制发布人|Restrict publishers') }}
    <small v-if="!draft.restricted">{{ label('按项目权限|Project permissions') }}</small>
  </label>
  <div v-if="draft.restricted" class="publishers">
    <MemberMultiSelect
      v-model="draft.people"
      name="publisher"
      :title="label('指定发布人|Designated publishers')"
      :items
      :selected
      :remote
      :display="publisherLabel"
      chips="publisher-chips"
    />
    <small v-if="remote.error" role="alert" class="error">
      {{ translateError(remote.error) }}
      <button type="button" class="text" @click="load">{{ t('shell.retry') }}</button>
    </small>
    <small v-else-if="!remote.loading && !remote.query && !items.length" role="status">
      {{
        label(
          '暂无候选人，请先在项目中授予申请或部署权限。|Grant request or deployment permissions in this project first.',
        )
      }}
    </small>
    <small v-else-if="selected.size >= 20">
      {{
        label(
          '已达 20 人上限，请移除成员后再添加。|Remove a publisher before adding more. The limit is 20.',
        )
      }}
    </small>
    <small>{{
      label(
        '仅名单内成员可按项目权限申请或部署，管理员也需先加入项目。两项权限可由同一人承担。|Only listed members with project permissions can request or deploy. Administrators must join the project too. One person can do both.',
      )
    }}</small>
  </div>
</template>

<style scoped>
.toggle {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
}
.publishers {
  display: grid;
  gap: 8px;
  min-width: 0;
}
</style>
