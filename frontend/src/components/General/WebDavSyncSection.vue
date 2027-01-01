<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import WebDavVersionsModal from './WebDavVersionsModal.vue'
import WebDavRestoreModal from './WebDavRestoreModal.vue'
import WebDavPreviewModal from './WebDavPreviewModal.vue'
import {
  confirmSync,
  fetchSyncSettings,
  listSnapshots,
  previewSync,
  saveSyncSettings,
  syncTime,
  testConnection,
  type RemoteSnapshotMeta,
  type SyncPreview,
  type SyncRequest,
  type SyncSettings,
} from '../../services/configSync'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import { getCurrentTheme, setTheme, type ThemeMode } from '../../utils/ThemeManager'
import { i18n, setupI18n } from '../../utils/i18n'
import type { Locale } from '../../locales'

const emit = defineEmits<{
  restored: []
}>()

const { t, te } = useI18n()

const DEFAULT_SETTINGS: SyncSettings = {
  endpoint: '',
  username: '',
  appPassword: '',
  remotePath: '/Portico',
  syncPassphrase: '',
}

const form = reactive<SyncSettings>({ ...DEFAULT_SETTINGS })
const savedSnapshot = ref('')
const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const inspecting = ref(false)
const activeAction = ref<SyncRequest['action'] | null>(null)
const showPassphrase = ref(false)
const remoteMeta = ref<RemoteSnapshotMeta | null>(null)
const metaLoaded = ref(false)
const versionsOpen = ref(false)
const restoreOpen = ref(false)
const versions = ref<RemoteSnapshotMeta[]>([])
const localBackup = ref(false)
const selectedVersion = ref<RemoteSnapshotMeta | null>(null)
const pendingSync = ref<{ request: SyncRequest; preview: SyncPreview } | null>(null)
const restoreError = ref('')
const warnings = ref<string[]>([])

const busy = computed(
  () => loading.value || saving.value || testing.value || inspecting.value || activeAction.value !== null,
)
const restoring = computed(() => activeAction.value === 'restore' || activeAction.value === 'rollback')

const currentSnapshot = () =>
  JSON.stringify({
    endpoint: form.endpoint.trim().replace(/\/+$/, ''),
    username: form.username.trim(),
    appPassword: form.appPassword,
    remotePath: form.remotePath.trim() || '/Portico',
    syncPassphrase: form.syncPassphrase,
  })

const dirty = computed(() => currentSnapshot() !== savedSnapshot.value)
const hasConnectionFields = computed(
  () => form.endpoint.trim() !== '' && form.username.trim() !== '' && form.appPassword.trim() !== '',
)
const canUseRemote = computed(() => !busy.value && !dirty.value && hasConnectionFields.value)
const canSync = computed(() => canUseRemote.value && form.syncPassphrase.trim() !== '')

const setRemoteMeta = (meta: RemoteSnapshotMeta | null) => {
  remoteMeta.value = meta
  metaLoaded.value = true
}

const remoteSummary = computed(() => {
  if (!remoteMeta.value?.exists) {
    return t(metaLoaded.value ? 'components.general.sync.messages.remoteEmpty' : 'components.general.sync.meta.empty')
  }
  if (!remoteMeta.value.deviceName) return syncTime(remoteMeta.value.updatedAt)
  return t('components.general.sync.meta.summary', {
    updatedAt: syncTime(remoteMeta.value.updatedAt),
    deviceName: remoteMeta.value.deviceName || t('components.general.sync.meta.unknown'),
    appVersion: remoteMeta.value.appVersion || t('components.general.sync.meta.unknown'),
  })
})

const applyForm = (settings: SyncSettings) => {
  form.endpoint = settings.endpoint ?? ''
  form.username = settings.username ?? ''
  form.appPassword = settings.appPassword ?? ''
  form.remotePath = settings.remotePath ?? '/Portico'
  form.syncPassphrase = settings.syncPassphrase ?? ''
  savedSnapshot.value = currentSnapshot()
  remoteMeta.value = null
  metaLoaded.value = false
}

const loadSyncSettings = async () => {
  loading.value = true
  try {
    applyForm(await fetchSyncSettings())
  } catch (error) {
    showToast(getErrorMessage(error, t('components.general.sync.messages.loadFailed')), 'error')
  } finally {
    loading.value = false
  }
}

const persistSettings = async () => {
  saving.value = true
  try {
    applyForm(
      await saveSyncSettings({
        endpoint: form.endpoint,
        username: form.username,
        appPassword: form.appPassword,
        remotePath: form.remotePath,
        syncPassphrase: form.syncPassphrase,
      }),
    )
    showToast(t('components.general.sync.messages.saveSuccess'))
  } catch (error) {
    showToast(getErrorMessage(error, t('components.general.sync.messages.saveFailed')), 'error')
  } finally {
    saving.value = false
  }
}

const ensureSaved = () => {
  if (!dirty.value) return true
  showToast(t('components.general.sync.messages.saveBeforeAction'), 'error')
  return false
}

const checkConnection = async () => {
  if (!ensureSaved()) return
  testing.value = true
  try {
    await testConnection()
    showToast(t('components.general.sync.messages.connectionSuccess'))
  } catch (error) {
    showToast(syncErrorMessage(error, 'connectionFailed'), 'error')
  } finally {
    testing.value = false
  }
}

const syncErrorMessage = (error: unknown, fallback: string) => {
  const text = getErrorMessage(error, t('components.general.sync.messages.' + fallback))
  const key = 'settingsPage.syncErrors.' + text.match(/sync_[a-z_]+/)?.[0]
  return te(key) ? t(key) : text
}

const openVersions = async (backups: boolean) => {
  if (busy.value || (!backups && !ensureSaved())) return
  inspecting.value = true
  localBackup.value = backups
  try {
    versions.value = await listSnapshots(backups)
    if (!backups) setRemoteMeta(versions.value[0] ?? null)
    versionsOpen.value = true
  } catch (error) {
    showToast(syncErrorMessage(error, 'inspectFailed'), 'error')
  } finally {
    inspecting.value = false
  }
}

const openRestore = (version: RemoteSnapshotMeta | null = null) => {
  if (!version) localBackup.value = false
  if (busy.value || (!localBackup.value && !ensureSaved())) return
  selectedVersion.value = version
  versionsOpen.value = false
  restoreOpen.value = true
  restoreError.value = ''
}

const requestPreview = async (upload: boolean, passphrase = '') => {
  if (busy.value || (upload && !ensureSaved())) return
  const restoreAction = localBackup.value ? 'rollback' : 'restore'
  activeAction.value = upload ? 'upload' : restoreAction
  restoreError.value = ''
  const request = {
    action: activeAction.value,
    version: upload ? '' : selectedVersion.value?.id ?? '',
    passphrase,
    ui: currentUIPreferences(),
  }
  try {
    const preview = await previewSync(request)
    if (upload || (!localBackup.value && !request.version)) setRemoteMeta(preview.remote)
    restoreOpen.value = false
    pendingSync.value = { request, preview }
  } catch (error) {
    const reason = syncErrorMessage(error, upload ? 'uploadFailed' : 'restoreFailed')
    if (upload) showToast(reason, 'error')
    else restoreError.value = reason
  } finally {
    activeAction.value = null
  }
}

const confirm = async (options: { restorePlugins: boolean; restoreClients: boolean; acceptConflict: boolean }) => {
  if (busy.value || !pendingSync.value) return
  const { request, preview } = pendingSync.value
  const upload = request.action === 'upload'
  activeAction.value = request.action
  try {
    const result = await confirmSync({
      token: preview.token,
      request: { ...request, ui: currentUIPreferences() },
      ...options,
    })
    warnings.value = result.warnings ?? []
    if (upload) {
      setRemoteMeta(result.version)
      showToast(t('components.general.sync.messages.uploadSuccess'))
    } else {
      try {
        setTheme(normalizeTheme(result.ui.theme))
        await setupI18n(normalizeLocale(result.ui.locale))
      } catch {
        warnings.value.push('appearance')
      }
      emit('restored')
      showToast(t('components.general.sync.messages.restoreSuccess'))
    }
  } catch (error) {
    showToast(syncErrorMessage(error, upload ? 'uploadFailed' : 'restoreFailed'), 'error')
  } finally {
    pendingSync.value = null
    activeAction.value = null
  }
}

const warningLabel = (code: string) => {
  const [key, client] = code.split('.')
  return t('settingsPage.syncWarnings.' + key, { client })
}

const currentUIPreferences = () => ({
  theme: normalizeTheme(getCurrentTheme()),
  locale: normalizeLocale(i18n.global.locale.value as string),
})

const normalizeTheme = (value: string): ThemeMode => {
  if (value === 'light' || value === 'dark' || value === 'systemdefault') {
    return value
  }
  return 'systemdefault'
}

const normalizeLocale = (value: string): Locale => (value === 'en' ? 'en' : 'zh')

onMounted(() => {
  void loadSyncSettings()
})
</script>

<template>
  <section class="sync">
    <div class="sync-head">
      <h2 class="cs-section-title">{{ t('components.general.title.sync') }}</h2>
      <span class="cs-pill cs-pill--success">{{ t('settingsPage.sync.encrypted') }}</span>
    </div>
    <p class="cs-section-sub">{{ t('components.general.sync.hint') }}</p>

    <div class="sync-grid">
      <div class="sync-field sync-field--full">
        <label class="cs-label">{{ t('components.general.sync.fields.endpoint') }}</label>
        <input
          v-model="form.endpoint"
          class="cs-input cs-mono"
          :disabled="busy"
          type="text"
          placeholder="https://dav.example.com/dav"
        />
      </div>
      <div class="sync-field">
        <label class="cs-label">{{ t('components.general.sync.fields.username') }}</label>
        <input v-model="form.username" class="cs-input" :disabled="busy" type="text" />
      </div>
      <div class="sync-field">
        <label class="cs-label">{{ t('components.general.sync.fields.remotePath') }}</label>
        <input v-model="form.remotePath" class="cs-input cs-mono" :disabled="busy" type="text" />
      </div>
      <div class="sync-field">
        <label class="cs-label">{{ t('components.general.sync.fields.appPassword') }}</label>
        <input
          v-model="form.appPassword"
          class="cs-input"
          :disabled="busy"
          :type="showPassphrase ? 'text' : 'password'"
        />
      </div>
      <div class="sync-field sync-field--secret">
        <label class="cs-label">{{ t('components.general.sync.fields.syncPassphrase') }}</label>
        <input
          v-model="form.syncPassphrase"
          class="cs-input"
          :disabled="busy"
          :type="showPassphrase ? 'text' : 'password'"
        />
        <button
          type="button"
          class="cs-btn sync-secret-toggle"
          :disabled="busy"
          @click="showPassphrase = !showPassphrase"
        >
          {{ showPassphrase ? t('components.general.sync.actions.hide') : t('components.general.sync.actions.show') }}
        </button>
      </div>
    </div>

    <div class="sync-actions">
      <button type="button" class="cs-btn cs-btn--primary" :disabled="busy" @click="persistSettings">
        {{ saving ? t('components.general.sync.actions.saving') : t('components.general.sync.actions.save') }}
      </button>
      <button type="button" class="cs-btn" :disabled="!canUseRemote" @click="checkConnection">
        {{ testing ? t('components.general.sync.actions.testing') : t('components.general.sync.actions.test') }}
      </button>
      <button type="button" class="cs-btn" :disabled="!canUseRemote" @click="openVersions(false)">
        {{ inspecting ? t('components.general.sync.actions.loadingMeta') : t('settingsPage.sync.viewVersions') }}
      </button>
      <button type="button" class="cs-btn" :disabled="!canSync" @click="requestPreview(true)">
        {{ activeAction === 'upload' ? t('settingsPage.preview.loading') : t('components.general.sync.actions.upload') }}
      </button>
      <button type="button" class="cs-btn" :disabled="!canSync" @click="openRestore()">
        {{ t('components.general.sync.actions.restore') }}
      </button>
      <button type="button" class="cs-btn" :disabled="busy" @click="openVersions(true)">
        {{ t('settingsPage.versions.local') }}
      </button>
    </div>

    <div class="sync-status">
      <p v-for="code in warnings" :key="code" role="alert" class="sync-warning">{{ warningLabel(code) }}</p>
      <span class="cs-pill" :class="metaLoaded && remoteMeta?.exists ? 'cs-pill--success' : 'cs-pill--warning'">
        {{ t(!metaLoaded ? 'settingsPage.sync.remoteUnknown' : remoteMeta?.exists ? 'settingsPage.sync.remoteFound' : 'settingsPage.sync.noCloud') }}
      </span>
      <span class="sync-status-meta">{{ remoteSummary }}</span>
      <p class="sync-status-scope">{{ t('settingsPage.sync.scope') }}</p>
    </div>

    <WebDavVersionsModal
      :open="versionsOpen"
      :local="localBackup"
      :remote-path="form.remotePath"
      :versions="versions"
      @close="versionsOpen = false"
      @restore="openRestore"
    />
    <WebDavRestoreModal
      :open="restoreOpen"
      :busy="restoring"
      :local="localBackup"
      :passphrase="form.syncPassphrase"
      :error="restoreError"
      :snapshot-time="selectedVersion ? syncTime(selectedVersion.updatedAt) : ''"
      @close="restoreOpen = false"
      @confirm="requestPreview(false, $event)"
    />
    <WebDavPreviewModal
      :preview="pendingSync?.preview ?? null"
      :action="pendingSync?.request.action ?? 'upload'"
      :busy="busy"
      @close="!busy && (pendingSync = null)"
      @confirm="confirm"
    />
  </section>
</template>

<style scoped>
.sync {
  border: 1px solid var(--cs-border);
  border-radius: 13px;
  padding: 16px 19px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.sync-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.sync-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 20px;
}

.sync-field--full {
  grid-column: 1 / -1;
}

.sync-field--secret {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: end;
  gap: 10px;
}

.sync-field--secret .cs-label {
  grid-column: 1 / -1;
  margin-bottom: -2px;
}

.sync-secret-toggle {
  height: 38px;
}

.sync-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.sync-status {
  background: var(--cs-field);
  border: 1px solid var(--cs-border);
  border-radius: 9px;
  padding: 13px 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.sync-status .cs-pill {
  align-self: flex-start;
}

.sync-warning {
  margin: 0;
  color: var(--cs-warning);
  font-size: 12px;
}

.sync-status-meta {
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.sync-status-scope {
  margin: 0;
  font-size: 11px;
  color: var(--cs-text-secondary);
}

@media (max-width: 960px) {
  .sync-grid {
    grid-template-columns: 1fr;
  }
}
</style>
