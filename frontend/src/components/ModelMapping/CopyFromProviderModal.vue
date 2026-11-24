<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseInput from '../common/BaseInput.vue'
import BaseModal from '../common/BaseModal.vue'
import RuleTable from './RuleTable.vue'
import {
  copyModelMappingScheme,
  type ModelMappingScheme,
  type ProviderRecord,
  type RouteProfile,
} from '../../services/routing'
import { getErrorMessage } from '../../utils/errors'
import { schemeMapping, schemesOf } from '../../utils/modelMapping'
import { showToast } from '../../utils/toast'

type SourceOption = {
  key: string
  provider: ProviderRecord
  scheme: ModelMappingScheme
}

const props = defineProps<{
  open: boolean
  platform: string
  targetProvider: ProviderRecord | null
  providers: ProviderRecord[]
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'saved', profile: RouteProfile, name: string): void
}>()

const { t } = useI18n()
const selectedKey = ref('')
const name = ref('')
const generatedName = ref('')
const nameAdjusted = ref(false)
const nameError = ref('')
const rulesExpanded = ref(false)
const saving = ref(false)

const sourceGroups = computed(() =>
  props.providers
    .filter((provider) => provider.id !== props.targetProvider?.id && !provider.archived)
    .map((provider) => ({
      provider,
      options: schemesOf(provider).map((scheme) => ({
        key: `${provider.id}:${scheme.name}`,
        provider,
        scheme,
      })),
    }))
    .filter((group) => group.options.length > 0),
)
const sourceOptions = computed(() => sourceGroups.value.flatMap((group) => group.options))
const selected = computed<SourceOption | null>(() =>
  sourceOptions.value.find((option) => option.key === selectedKey.value) ?? null,
)
const canSave = computed(() => !!selected.value && !!props.targetProvider && !saving.value)

const availableCopyName = (sourceName: string) => {
  const existing = new Set(
    schemesOf(props.targetProvider).map((scheme) => scheme.name.toLocaleLowerCase()),
  )
  if (!existing.has(sourceName.toLocaleLowerCase())) {
    nameAdjusted.value = false
    return sourceName
  }

  nameAdjusted.value = true
  const base = t('modelMapping.copyName', { name: sourceName })
  if (!existing.has(base.toLocaleLowerCase())) return base
  let suffix = 2
  while (existing.has(`${base} ${suffix}`.toLocaleLowerCase())) suffix++
  return `${base} ${suffix}`
}

const selectSource = (option: SourceOption) => {
  if (saving.value) return
  selectedKey.value = option.key
  generatedName.value = availableCopyName(option.scheme.name)
  name.value = generatedName.value
  nameError.value = ''
}

const reset = () => {
  selectedKey.value = ''
  name.value = ''
  generatedName.value = ''
  nameAdjusted.value = false
  nameError.value = ''
  rulesExpanded.value = false
  saving.value = false
}

watch(
  () => [props.open, props.targetProvider?.id] as const,
  ([open]) => {
    if (open) reset()
  },
  { immediate: true },
)
watch(name, () => {
  nameError.value = ''
})

const requestClose = () => {
  if (!saving.value) emit('close')
}

const save = async () => {
  const source = selected.value
  const target = props.targetProvider
  if (!source || !target || saving.value) return

  const trimmedName = name.value.trim()
  if (!trimmedName) {
    nameError.value = t('modelMapping.nameRequired')
    return
  }
  const duplicate = schemesOf(target).some(
    (scheme) => scheme.name.toLocaleLowerCase() === trimmedName.toLocaleLowerCase(),
  )
  if (duplicate) {
    nameError.value = t('modelMapping.nameDuplicate')
    return
  }

  saving.value = true
  try {
    const saved = await copyModelMappingScheme(
      props.platform,
      source.provider.id,
      source.scheme.name,
      target.id,
      trimmedName,
    )
    emit('saved', saved, trimmedName)
    emit('close')
  } catch (error) {
    showToast(getErrorMessage(error, t('modelMapping.saveFailed')), 'error')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="t('modelMapping.copyDialogTitle')"
    :subtitle="t('modelMapping.copyDialogSubtitle', { name: targetProvider?.name ?? '' })"
    :width="752"
    modal-class="mapping-copy-modal"
    @close="requestClose"
  >
    <div class="mapping-copy-layout">
      <div class="mapping-copy-sources">
        <h3>{{ t('modelMapping.copySourceTitle') }}</h3>
        <p v-if="sourceGroups.length === 0" class="mapping-copy-empty">
          {{ t('modelMapping.copyEmptySources') }}
        </p>
        <section v-for="group in sourceGroups" :key="group.provider.id" class="mapping-copy-source-group">
          <h4>{{ group.provider.name }}</h4>
          <button
            v-for="option in group.options"
            :key="option.key"
            type="button"
            class="mapping-copy-source"
            :class="{ selected: option.key === selectedKey }"
            :aria-pressed="option.key === selectedKey"
            :disabled="saving"
            @click="selectSource(option)"
          >
            <span class="mapping-copy-source-name">{{ option.scheme.name }}</span>
            <span class="mapping-copy-source-count">
              {{ t('modelMapping.rulesCount', { count: Object.keys(option.scheme.mapping ?? {}).length }) }}
            </span>
          </button>
        </section>
      </div>

      <section class="mapping-copy-details">
        <template v-if="selected">
          <label class="mapping-copy-label" for="cross-provider-copy-name">
            {{ t('modelMapping.schemeName') }}
          </label>
          <BaseInput
            id="cross-provider-copy-name"
            v-model="name"
            :disabled="saving"
            :placeholder="t('modelMapping.namePlaceholder')"
          />
          <p
            v-if="nameAdjusted && name === generatedName"
            class="mapping-copy-name-hint"
          >
            {{ t('modelMapping.copyNameAdjusted') }}
          </p>
          <p v-if="nameError" class="cs-field-error" role="alert">{{ nameError }}</p>

          <button
            type="button"
            class="mapping-copy-rules-toggle"
            :aria-expanded="rulesExpanded"
            aria-controls="cross-provider-copy-rules"
            @click="rulesExpanded = !rulesExpanded"
          >
            {{ t(rulesExpanded ? 'modelMapping.copyCollapseRules' : 'modelMapping.copyExpandRules') }}
            <span aria-hidden="true">{{ rulesExpanded ? '▴' : '▾' }}</span>
          </button>
          <div v-if="rulesExpanded" id="cross-provider-copy-rules" class="mapping-copy-rules">
            <RuleTable :rules="schemeMapping(selected.scheme)" compact />
            <p>{{ t('modelMapping.unmatchedPassThrough') }}</p>
          </div>
        </template>
        <template v-else>
          <h3>{{ t('modelMapping.copyDetailsTitle') }}</h3>
          <p class="mapping-copy-select-hint">{{ t('modelMapping.copySelectHint') }}</p>
        </template>
      </section>
    </div>

    <template #footer>
      <div class="mapping-copy-footer">
        <p>{{ t('modelMapping.copySaveHint') }}</p>
        <div class="mapping-copy-footer-actions">
          <button type="button" class="cs-btn" :disabled="saving" @click="requestClose">
            {{ t('common.cancel') }}
          </button>
          <button type="button" class="cs-btn cs-btn--primary" :disabled="!canSave" @click="save">
            {{ saving ? t('common.saving') : t('modelMapping.saveScheme') }}
          </button>
        </div>
      </div>
    </template>
  </BaseModal>
</template>

<style scoped>
.mapping-copy-layout {
  display: grid;
  grid-template-columns: 244px minmax(0, 1fr);
  gap: 26px;
  min-height: 286px;
  padding: 4px 0 18px;
}

.mapping-copy-sources {
  max-height: 360px;
  padding: 1px;
  overflow-y: auto;
}

.mapping-copy-sources h3,
.mapping-copy-details h3 {
  margin: 0 0 10px;
  color: var(--cs-text);
  font-size: 14px;
  font-weight: 500;
  line-height: 17px;
}

.mapping-copy-source-group {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-bottom: 10px;
}

.mapping-copy-source-group h4 {
  margin: 7px 0 0;
  color: var(--cs-text-secondary);
  font-size: 12px;
  font-weight: 400;
  line-height: 14px;
  overflow-wrap: anywhere;
}

.mapping-copy-source {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  width: 100%;
  min-height: 44px;
  padding: 6px 12px;
  border: 1px solid var(--cs-border);
  border-radius: 8px;
  background: var(--cs-surface);
  color: var(--cs-text);
  font-family: inherit;
  text-align: left;
  cursor: pointer;
}

.mapping-copy-source:hover:not(:disabled) {
  border-color: var(--cs-brand);
}

.mapping-copy-source.selected {
  border-color: var(--cs-brand);
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
}

.mapping-copy-source:disabled {
  cursor: not-allowed;
}

.mapping-copy-source-name {
  min-width: 0;
  font-size: 14px;
  font-weight: 500;
  overflow-wrap: anywhere;
}

.mapping-copy-source-count {
  flex-shrink: 0;
  color: var(--cs-text-secondary);
  font-size: 12px;
  white-space: nowrap;
}

.mapping-copy-details {
  min-width: 0;
}

.mapping-copy-label {
  display: block;
  margin-bottom: 10px;
  color: var(--cs-text);
  font-size: 14px;
  font-weight: 500;
  line-height: 17px;
}

.mapping-copy-details :deep(.cs-input) {
  min-height: 40px;
  font-size: 14px;
}

.mapping-copy-name-hint,
.mapping-copy-select-hint,
.mapping-copy-empty {
  margin: 10px 0 0;
  color: var(--cs-text-secondary);
  font-size: 12px;
  line-height: 18px;
}

.mapping-copy-select-hint {
  font-size: 13px;
}

.mapping-copy-rules-toggle {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-top: 14px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--cs-brand);
  font-family: inherit;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
}

.mapping-copy-rules {
  max-height: 210px;
  margin-top: 10px;
  padding: 9px 12px;
  overflow-y: auto;
  border-radius: 8px;
  background: var(--cs-field);
}

.mapping-copy-rules p {
  margin: 6px 0 0;
  color: var(--cs-text-secondary);
  font-size: 12px;
  line-height: 18px;
}

.mapping-copy-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  width: 100%;
}

.mapping-copy-footer p {
  margin: 0;
  color: var(--cs-text-secondary);
  font-size: 13px;
  line-height: 18px;
}

.mapping-copy-footer-actions {
  display: flex;
  flex-shrink: 0;
  gap: 8px;
}

:global(.mapping-copy-modal .cs-modal-head) {
  padding: 24px 26px 16px;
}

:global(.mapping-copy-modal .cs-modal-title) {
  font-size: 22px;
  font-weight: 500;
}

:global(.mapping-copy-modal .cs-modal-sub) {
  margin-top: 4px;
  font-size: 14px;
}

:global(.mapping-copy-modal .cs-modal-body) {
  padding: 18px 26px 0;
}

:global(.mapping-copy-modal .cs-modal-foot) {
  margin: 0 26px;
  padding: 16px 0 24px;
  border-top: 1px solid var(--cs-border);
}

@media (max-width: 680px) {
  .mapping-copy-layout {
    grid-template-columns: 1fr;
    min-height: 0;
  }

  .mapping-copy-sources {
    max-height: 220px;
  }

  .mapping-copy-footer {
    align-items: flex-start;
    flex-direction: column;
  }

  .mapping-copy-footer-actions {
    align-self: flex-end;
  }
}
</style>
