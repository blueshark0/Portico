<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseModal from '../common/BaseModal.vue'
import { syncTime, type SyncPreview } from '../../services/configSync'

const props = defineProps<{
  preview: SyncPreview | null
  action: string
  busy: boolean
}>()

const emit = defineEmits<{
  close: []
  confirm: [options: { acceptConflict: boolean; restorePlugins: boolean; restoreClients: boolean }]
}>()

const { t, te } = useI18n()
const upload = computed(() => props.action === 'upload')
const restorePlugins = ref(false)
const restoreClients = ref(false)
const acceptConflict = ref(false)
const pluginGroups = ['plugins', 'skill', 'mcp', 'instructions']
const clientGroups = ['gateway', 'relay']
const actions = ['added', 'removed', 'changed', 'kept'] as const
const notices = ['commands', 'oauth', 'localSources', 'pluginConflicts'] as const
const hasPlugins = computed(() => props.preview?.changes.some(change => pluginGroups.includes(change.group)))
const hasClients = computed(() => props.preview?.changes.some(change =>
  clientGroups.includes(change.group) && change.added?.length,
))
const confirmLabel = computed(() => {
  if (props.busy) return upload.value ? 'components.general.sync.actions.uploading' : 'components.general.sync.actions.restoring'
  return upload.value ? 'settingsPage.preview.confirmUpload' : 'settingsPage.preview.confirmRestore'
})
const countLabel = (group: string) => {
  if (upload.value) return 'settingsPage.preview.uploadCount'
  if (pluginGroups.includes(group) && !restorePlugins.value) return 'settingsPage.preview.optionalCount'
  if (clientGroups.includes(group) && !restoreClients.value) return 'settingsPage.preview.optionalCount'
  return 'settingsPage.preview.restoreCount'
}

const itemLabel = (group: string, name: string) => {
  const key = 'settingsPage.preview.items.' + name
  return ['preferences', 'instructions', 'relay', 'gateway'].includes(group) && te(key) ? t(key) : name
}

const issueLabel = (issue: string) => {
  const [group, name] = issue.split('/')
  return t('settingsPage.preview.groups.' + group) + ' · ' + itemLabel(group, name)
}

watch(() => props.preview, () => {
  restorePlugins.value = false
  restoreClients.value = false
  acceptConflict.value = false
})
</script>

<template>
  <BaseModal
    :open="!!preview"
    :title="t('settingsPage.preview.' + action)"
    :subtitle="t(upload ? 'settingsPage.preview.uploadHint' : 'settingsPage.preview.restoreHint')"
    width="wide"
    @close="!busy && emit('close')"
  >
    <div v-if="preview" class="preview">
      <p v-if="preview.remote.exists" class="meta">
        {{ syncTime(preview.remote.updatedAt) }} · {{ preview.remote.deviceName }}
        · {{ preview.remote.appVersion }} · v{{ preview.remote.schemaVersion }}
      </p>
      <p v-else class="meta">{{ t('settingsPage.preview.first') }}</p>
      <p v-if="!preview.workspace" class="notice">{{ t('settingsPage.preview.legacy') }}</p>
      <div v-if="preview.clientIssues?.length" class="notice warning">
        <strong>{{ t('settingsPage.preview.clientIssues') }}</strong>
        <p v-for="issue in preview.clientIssues" :key="issue">{{ issueLabel(issue) }}</p>
      </div>
      <template v-if="!upload && preview.workspace">
        <template v-for="key in notices" :key="key">
          <div v-if="preview[key]?.length" :class="['notice', { warning: key === 'pluginConflicts' }]">
            <strong>{{ t('settingsPage.preview.' + key) }}</strong>
            <p>{{ preview[key].join(' · ') }}</p>
          </div>
        </template>
        <label v-if="hasPlugins" class="choice">
          <input v-model="restorePlugins" type="checkbox" :disabled="busy || !!preview.pluginConflicts?.length" />
          <span>{{ t('settingsPage.preview.restorePlugins') }}</span>
        </label>
        <label v-if="hasClients" class="choice">
          <input v-model="restoreClients" type="checkbox" :disabled="busy" />
          <span>{{ t('settingsPage.preview.restoreClients') }}</span>
        </label>
      </template>
      <div class="changes">
        <div v-for="change in preview.changes" :key="change.group" class="group">
          <div class="group-head">
            <strong>{{ t('settingsPage.preview.groups.' + change.group) }}</strong>
            <span>{{ t(countLabel(change.group), {
              before: change.before, after: change.after,
            }) }}</span>
          </div>
          <template v-for="kind in actions" :key="kind">
            <div v-if="change[kind]?.length" :class="['line', kind]">
              <span>{{ t('settingsPage.preview.' + kind) }}</span>
              <span>{{ change[kind].map(name => itemLabel(change.group, name)).join(' · ') }}</span>
            </div>
          </template>
        </div>
      </div>
      <label v-if="preview.conflict" class="choice notice warning">
        <input v-model="acceptConflict" type="checkbox" :disabled="busy" />
        <span>{{ t(upload ? 'settingsPage.preview.uploadConflict' : 'settingsPage.preview.restoreConflict') }}</span>
      </label>
    </div>
    <template #footer>
      <button type="button" class="cs-btn" :disabled="busy" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button
        type="button"
        class="cs-btn cs-btn--primary"
        :disabled="busy || !preview || (preview.conflict && !acceptConflict)"
        @click="emit('confirm', { acceptConflict, restorePlugins, restoreClients })"
      >
        {{ t(confirmLabel) }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.preview, .changes, .group {
  display: grid;
  gap: 12px;
  font-size: 12px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.preview p {
  margin: 0;
}

.meta, .line, .group-head span {
  color: var(--cs-text-secondary);
}

.changes {
  gap: 0;
  border: 1px solid var(--cs-border);
  border-radius: 10px;
}

.group {
  gap: 4px;
  padding: 9px 13px;
}

.group + .group {
  border-top: 1px solid var(--cs-border);
}

.group-head, .line, .choice {
  display: flex;
  gap: 10px;
  align-items: baseline;
}

.group-head {
  justify-content: space-between;
}

.line span:first-child, .choice input {
  flex-shrink: 0;
}

.choice input {
  margin: 0;
  align-self: flex-start;
  margin-top: 3px;
  accent-color: var(--cs-brand);
}

.notice {
  background: var(--cs-field);
  border-radius: 9px;
  padding: 10px 12px;
}

.warning {
  background: var(--cs-danger-tint);
}

.warning, .removed {
  color: var(--cs-danger);
}
</style>
