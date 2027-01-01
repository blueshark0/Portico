<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import BaseModal from '../common/BaseModal.vue'
import { syncTime, type RemoteSnapshotMeta } from '../../services/configSync'

defineProps<{
  open: boolean
  local: boolean
  remotePath: string
  versions: RemoteSnapshotMeta[]
}>()

const emit = defineEmits<{
  close: []
  restore: [version: RemoteSnapshotMeta]
}>()

const { t } = useI18n()
</script>

<template>
  <BaseModal
    :open="open"
    :title="t(local ? 'settingsPage.versions.local' : 'settingsPage.versions.title')"
    :subtitle="local ? '~/.portico/sync-backups' : remotePath"
    @close="emit('close')"
  >
    <div class="versions">
      <div v-if="!versions.length" class="cs-empty">
        {{ t(local ? 'settingsPage.versions.localEmpty' : 'settingsPage.versions.empty') }}
      </div>
      <div v-for="(version, index) in versions" :key="version.id" class="version">
        <div>
          <div class="version-title">
            <time :datetime="version.updatedAt">{{ syncTime(version.updatedAt) }}</time>
            <span v-if="index === 0" class="cs-pill cs-pill--success">{{ t('settingsPage.versions.latest') }}</span>
          </div>
          <div class="version-meta" :title="version.id">
            {{ version.deviceName || t('settingsPage.versions.format', { version: version.schemaVersion }) }}
            <span v-if="version.appVersion"> · {{ version.appVersion }}</span>
            · {{ version.id.match(/[a-f0-9]{64}/)?.[0].slice(0, 8) }}
          </div>
        </div>
        <button type="button" class="cs-btn" @click="emit('restore', version)">
          {{ t('settingsPage.versions.restore') }}
        </button>
      </div>
    </div>
    <template #footer>
      <button type="button" class="cs-btn" @click="emit('close')">{{ t('common.close') }}</button>
    </template>
  </BaseModal>
</template>

<style scoped>
.versions {
  display: grid;
  gap: 10px;
}

.version, .version-title {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
}

.version {
  padding: 13px 14px;
  border: 1px solid var(--cs-border);
  border-radius: 9px;
  justify-content: space-between;
  overflow-wrap: anywhere;
}

.version-title {
  font-size: 13px;
  font-weight: 500;
}

.version-meta {
  margin-top: 6px;
  font-size: 11px;
  color: var(--cs-text-secondary);
}
</style>
