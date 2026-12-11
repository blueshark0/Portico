<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown, ExternalLink } from 'lucide-vue-next'
import type { DirectoryEntry } from './useProviderDirectory'
import ProviderAPIKeyMenu from './ProviderAPIKeyMenu.vue'
import { activeProviderAPIKey, providerAPIKeys } from './providerAPIKeys'
import { activeSchemeOf, schemesOf } from '../../utils/modelMapping'
import { getErrorMessage } from '../../utils/errors'
import { normalizeWebUrl, parseWebUrl } from '../../utils/externalUrl'
import { openExternal } from '../../utils/openExternal'
import { showToast } from '../../utils/toast'

const props = withDefaults(
  defineProps<{
    entry: DirectoryEntry
    title: string
    statusTone?: 'success' | 'warning' | 'danger' | 'brand' | 'muted'
    statusLabel?: string
    metaLabel?: string
    metaValue?: string
    note?: string
    feedback?: string
    keyBusy?: boolean
    mappingBusy?: boolean
    mappingDisabled?: boolean
  }>(),
  {
    statusTone: 'muted',
    statusLabel: '',
    metaLabel: '',
    metaValue: '',
    note: '',
    feedback: '',
    keyBusy: false,
    mappingBusy: false,
    mappingDisabled: false,
  },
)

const emit = defineEmits<{
  (event: 'select-key', keyID: string): void
  (event: 'manage-key'): void
  (event: 'select-mapping', name: string): void
  (event: 'manage-mapping'): void
}>()

const { t } = useI18n()
const keys = computed(() => providerAPIKeys(props.entry.provider))
const activeKey = computed(() => activeProviderAPIKey(props.entry.provider))
const mappingSchemes = computed(() => schemesOf(props.entry.provider))
const activeMappingName = computed(() => activeSchemeOf(props.entry.provider)?.name ?? '')

const selectMapping = (event: Event) => {
  const select = event.target as HTMLSelectElement
  const name = select.value
  // 受控展示已保存值；只有保存成功并回填 Provider 后才切换显示。
  select.value = activeMappingName.value
  if (props.mappingBusy || props.mappingDisabled || name === activeMappingName.value) return
  emit('select-mapping', name)
}

// 官网只显示主机部分，悬停看完整地址。不合法的旧值照样展示，点击时由 openExternal 再校验并提示。
const officialSite = computed(() => {
  const raw = props.entry.provider.officialSite?.trim() ?? ''
  if (!raw) return null
  const href = normalizeWebUrl(raw)
  const url = parseWebUrl(href)
  return { href: url?.href ?? href, host: url?.host ?? raw }
})

const openOfficialSite = async () => {
  if (!officialSite.value) return
  try {
    await openExternal(officialSite.value.href)
  } catch (error) {
    console.error(error)
    showToast(t('common.openLinkFailed'), 'error')
  }
}

const copyApiKey = async (value: string) => {
  try {
    await navigator.clipboard.writeText(value)
    showToast(t('providersPage.messages.copied'))
  } catch (error) {
    showToast(getErrorMessage(error, t('providersPage.messages.copyFailed')), 'error')
  }
}
</script>

<template>
  <div class="cs-card cs-card-pad prov-detail">
    <h2 class="cs-card-title">{{ title }}</h2>
    <p class="cs-section-sub">{{ entry.platformLabel }}</p>

    <p class="prov-detail-name">{{ entry.provider.name }}</p>
    <span v-if="statusLabel" class="cs-pill" :class="`cs-pill--${statusTone}`">{{ statusLabel }}</span>

    <p class="prov-detail-label">{{ t('providersPage.detail.baseUrl') }}</p>
    <p class="prov-detail-value cs-mono">{{ entry.provider.apiUrl }}</p>

    <template v-if="officialSite">
      <p class="prov-detail-label">{{ t('providersPage.detail.officialSite') }}</p>
      <button
        type="button"
        class="prov-detail-link"
        :title="officialSite.href"
        :aria-label="t('providersPage.detail.openOfficialSite', { host: officialSite.host })"
        @click="openOfficialSite"
      >
        <span class="cs-mono">{{ officialSite.host }}</span>
        <ExternalLink :size="12" :stroke-width="2" aria-hidden="true" />
      </button>
    </template>

    <hr class="cs-divider" />

    <div class="prov-detail-heading">
      <p class="prov-detail-label">{{ t('modelMapping.title') }}</p>
      <button
        v-if="!mappingDisabled"
        type="button"
        :disabled="mappingBusy"
        @click="emit('manage-mapping')"
      >
        {{ t('providersPage.detail.manageMapping') }}
      </button>
    </div>

    <div class="prov-mapping-select">
      <select
        class="cs-select"
        :value="activeMappingName"
        :disabled="mappingBusy || mappingDisabled || mappingSchemes.length === 0"
        :aria-label="t('modelMapping.title')"
        :aria-busy="mappingBusy"
        @change="selectMapping"
      >
        <option value="">{{ t('modelMapping.noMapping') }}</option>
        <option v-for="scheme in mappingSchemes" :key="scheme.name" :value="scheme.name">
          {{ scheme.name }}
        </option>
      </select>
      <ChevronDown :size="14" :stroke-width="2" aria-hidden="true" />
    </div>

    <div class="prov-detail-heading">
      <p class="prov-detail-label">{{ t('providersPage.detail.apiKey') }}</p>
      <span>{{ t('providersPage.keys.count', { count: keys.length }) }}</span>
      <button type="button" :disabled="keyBusy" @click="emit('manage-key')">
        {{ t('providersPage.keys.manage') }}
      </button>
    </div>

    <ProviderAPIKeyMenu
      :provider="entry.provider"
      :busy="keyBusy"
      @select="emit('select-key', $event)"
      @manage="emit('manage-key')"
    />

    <div class="prov-key-row">
      <span class="prov-key-value cs-mono" :title="activeKey?.value || ''">{{ activeKey?.value || '—' }}</span>
      <button
        type="button"
        class="cs-btn"
        :disabled="!activeKey?.value"
        @click="activeKey && copyApiKey(activeKey.value)"
      >
        {{ t('providersPage.detail.copy') }}
      </button>
    </div>

    <slot name="account-usage" />

    <template v-if="metaLabel || metaValue">
      <hr class="cs-divider" />
      <p class="prov-detail-label">{{ metaLabel }}</p>
      <p class="prov-detail-meta">{{ metaValue }}</p>
    </template>
    <hr v-else class="cs-divider" />

    <div class="prov-detail-actions">
      <slot name="actions" />
    </div>

    <p v-if="feedback" class="prov-detail-feedback">{{ feedback }}</p>
    <p v-if="note" class="prov-detail-note">{{ note }}</p>
    <slot name="footer" />
  </div>
</template>

<style scoped>
.prov-detail {
  display: flex;
  flex-direction: column;
  gap: 12px;
  position: sticky;
  top: 0;
}

.prov-detail-name {
  margin: 10px 0 0;
  font-size: 14px;
  font-weight: 500;
  color: var(--cs-text);
  overflow-wrap: anywhere;
}

.prov-detail .cs-pill {
  align-self: flex-start;
  min-width: 90px;
}

.prov-detail-label {
  margin: 6px 0 0;
  font-size: 10px;
  color: var(--cs-text-secondary);
}

.prov-detail-value {
  margin: 0;
  font-size: 11px;
  color: var(--cs-text);
  word-break: break-all;
  user-select: text;
}

.prov-detail-link {
  align-self: flex-start;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--cs-brand);
  font-size: 11px;
  cursor: pointer;
}

.prov-detail-link span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.prov-detail-link:hover span {
  text-decoration: underline;
}

.prov-detail-link svg {
  flex-shrink: 0;
}

.prov-detail-heading {
  display: flex;
  align-items: center;
  gap: 10px;
}

.prov-detail-heading .prov-detail-label {
  flex: 1;
  margin: 0;
  font-size: 11px;
  font-weight: 500;
}

.prov-detail-heading > span {
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.prov-detail-heading > button {
  flex-shrink: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--cs-brand);
  font-family: inherit;
  font-size: 11px;
  cursor: pointer;
}

.prov-detail-heading > button:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.prov-mapping-select {
  position: relative;
  min-width: 0;
}

.prov-mapping-select .cs-select {
  height: 37px;
  min-height: 37px;
  padding: 0 32px 0 10px;
  overflow: hidden;
  background-color: var(--cs-surface);
  background-image: none;
  font-size: 12px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.prov-mapping-select > svg {
  position: absolute;
  top: 50%;
  right: 10px;
  color: var(--cs-text-secondary);
  pointer-events: none;
  transform: translateY(-50%);
}

.prov-key-row {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 39px;
  background: var(--cs-field);
  border: 1px solid var(--cs-border);
  border-radius: var(--cs-r-field);
  padding: 2px 2px 2px 10px;
}

.prov-key-row .cs-btn {
  flex-shrink: 0;
  height: 33px;
  padding: 0 12px;
}

.prov-key-value {
  flex: 1;
  min-width: 0;
  font-size: 10px;
  color: var(--cs-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  user-select: text;
}

.prov-detail-meta {
  margin: 0;
  font-size: 12px;
  color: var(--cs-text);
  overflow-wrap: anywhere;
}

.prov-detail-actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 9px;
}

.prov-detail-actions :deep(.cs-btn) {
  width: 100%;
  min-width: 0;
  padding: 0 8px;
}

.prov-detail-feedback,
.prov-detail-note {
  margin: 4px 0 0;
  font-size: 10px;
  color: var(--cs-text-secondary);
  overflow-wrap: anywhere;
}

@media (max-width: 1100px) {
  .prov-detail {
    position: static;
  }
}
</style>
