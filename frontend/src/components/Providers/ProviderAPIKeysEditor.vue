<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseInput from '../common/BaseInput.vue'
import type { ProviderForm } from './useProviderDirectory'
import { createProviderAPIKey, providerAPIKeyTail, type ProviderAPIKeyDraft } from './providerAPIKeys'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'

const props = withDefaults(defineProps<{
  form: ProviderForm
  editing: boolean
  error?: string
}>(), { error: '' })

const { t } = useI18n()
const adding = ref(false)
const editingID = ref('')
const newKey = ref<ProviderAPIKeyDraft>(createProviderAPIKey())
const editValue = ref('')
const editNote = ref('')
const localError = ref('')

const resetTransient = () => {
  adding.value = false
  editingID.value = ''
  newKey.value = createProviderAPIKey()
  localError.value = ''
}
watch(() => props.form, resetTransient)

const isCurrent = (keyID: string) => props.editing
  ? keyID === props.form.persistedActiveApiKeyId
  : keyID === props.form.activeApiKeyId
const isPending = (keyID: string) => props.editing && keyID === props.form.activeApiKeyId &&
  keyID !== props.form.persistedActiveApiKeyId

const setCurrent = (keyID: string) => {
  props.form.activeApiKeyId = keyID
}

const copyKey = async (value: string) => {
  if (!value) return
  try {
    await navigator.clipboard.writeText(value)
    showToast(t('providersPage.messages.copied'))
  } catch (error) {
    showToast(getErrorMessage(error, t('providersPage.messages.copyFailed')), 'error')
  }
}

const startAdd = () => {
  editingID.value = ''
  newKey.value = createProviderAPIKey()
  localError.value = ''
  adding.value = true
}

const addKey = () => {
  if (!newKey.value.value.trim()) {
    localError.value = t('providersPage.form.errors.keyRequired')
    return
  }
  props.form.apiKeys.push({
    id: newKey.value.id,
    value: newKey.value.value.trim(),
    note: newKey.value.note?.trim() ?? '',
  })
  if (!props.form.activeApiKeyId) props.form.activeApiKeyId = newKey.value.id
  resetTransient()
}

const startEdit = (key: ProviderAPIKeyDraft) => {
  adding.value = false
  editingID.value = key.id
  editValue.value = key.value
  editNote.value = key.note ?? ''
  localError.value = ''
}

const saveEdit = () => {
  if (!editValue.value.trim()) {
    localError.value = t('providersPage.form.errors.keyRequired')
    return
  }
  const key = props.form.apiKeys.find((item) => item.id === editingID.value)
  if (!key) return
  key.value = editValue.value.trim()
  key.note = editNote.value.trim()
  editingID.value = ''
  localError.value = ''
}
</script>

<template>
  <section class="key-editor">
    <div class="key-editor-head">
      <div class="key-editor-heading">
        <h3>{{ t('providersPage.editor.apiKey') }}</h3>
        <span>{{ t('providersPage.keys.localSummary', { count: form.apiKeys.length }) }}</span>
      </div>
      <button type="button" class="cs-btn" @click="adding ? resetTransient() : startAdd()">
        {{ adding ? t('providersPage.keys.cancelAdd') : t('providersPage.keys.add') }}
      </button>
    </div>

    <div v-if="!editing" class="key-new-list">
      <div v-for="(key, index) in form.apiKeys" :key="key.id" class="key-new-row">
        <div class="key-input-grid">
          <label>
            <span class="cs-label">{{ t('providersPage.keys.value') }}</span>
            <BaseInput v-model="key.value" class="cs-mono" placeholder="sk-..." />
          </label>
          <label>
            <span class="cs-label">{{ t('providersPage.keys.note') }}</span>
            <BaseInput v-model="key.note" :placeholder="t('providersPage.keys.notePlaceholder')" />
          </label>
        </div>
        <div class="key-new-row-foot">
          <span v-if="isCurrent(key.id)" class="cs-pill cs-pill--success">
            {{ index === 0 && !form.persistedActiveApiKeyId ? t('providersPage.keys.default') : t('providersPage.keys.current') }}
          </span>
          <button v-else type="button" @click="setCurrent(key.id)">{{ t('providersPage.keys.setCurrent') }}</button>
          <button type="button" :disabled="!key.value" @click="copyKey(key.value)">{{ t('providersPage.detail.copy') }}</button>
        </div>
      </div>
    </div>

    <div v-else class="key-saved-list">
      <template v-for="key in form.apiKeys" :key="key.id">
        <div v-if="editingID !== key.id" class="key-saved-row" :class="{ current: isCurrent(key.id) }">
          <div class="key-saved-summary">
            <strong>{{ key.note?.trim() || t('providersPage.keys.tail', { tail: providerAPIKeyTail(key) }) }}</strong>
            <span class="cs-mono" :title="key.value">{{ key.value }}</span>
          </div>
          <span v-if="isCurrent(key.id)" class="cs-pill cs-pill--success">{{ t('providersPage.keys.current') }}</span>
          <span v-else-if="isPending(key.id)" class="cs-pill cs-pill--warning">{{ t('providersPage.keys.pending') }}</span>
          <button v-else type="button" @click="setCurrent(key.id)">{{ t('providersPage.keys.setCurrent') }}</button>
          <button type="button" @click="startEdit(key)">{{ t('providersPage.keys.edit') }}</button>
          <button type="button" :disabled="!key.value" @click="copyKey(key.value)">{{ t('providersPage.detail.copy') }}</button>
        </div>

        <div v-else class="key-inline-form">
          <h4>{{ t('providersPage.keys.editTitle') }}</h4>
          <div class="key-input-grid">
            <label>
              <span class="cs-label">{{ t('providersPage.keys.value') }}</span>
              <BaseInput v-model="editValue" class="cs-mono" />
            </label>
            <label>
              <span class="cs-label">{{ t('providersPage.keys.note') }}</span>
              <BaseInput v-model="editNote" :placeholder="t('providersPage.keys.notePlaceholder')" />
            </label>
          </div>
          <div class="key-inline-actions">
            <button type="button" @click="editingID = ''; localError = ''">{{ t('providersPage.keys.cancelEdit') }}</button>
            <button type="button" @click="saveEdit">{{ t('providersPage.keys.finishEdit') }}</button>
          </div>
        </div>
      </template>
    </div>

    <div v-if="adding" class="key-inline-form key-add-form">
      <div class="key-inline-form-head">
        <h4>{{ t('providersPage.keys.addTitle') }}</h4>
        <button type="button" @click="resetTransient">{{ t('providersPage.keys.cancelAdd') }}</button>
      </div>
      <div class="key-input-grid">
        <label>
          <span class="cs-label">{{ t('providersPage.keys.value') }}</span>
          <BaseInput v-model="newKey.value" class="cs-mono" placeholder="sk-..." />
        </label>
        <label>
          <span class="cs-label">{{ t('providersPage.keys.note') }}</span>
          <BaseInput v-model="newKey.note" :placeholder="t('providersPage.keys.notePlaceholder')" />
        </label>
      </div>
      <div class="key-inline-actions">
        <button type="button" @click="addKey">{{ t('providersPage.keys.addToList') }}</button>
      </div>
    </div>

    <p v-if="localError || error" class="cs-field-error">{{ localError || error }}</p>
    <p class="cs-field-hint">{{ t('providersPage.keys.saveHint') }}</p>
  </section>
</template>

<style scoped>
.key-editor {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.key-editor-head,
.key-editor-heading,
.key-inline-form-head,
.key-inline-actions,
.key-new-row-foot {
  display: flex;
  align-items: center;
}

.key-editor-head {
  justify-content: space-between;
  gap: 12px;
}

.key-editor-heading {
  gap: 9px;
}

.key-editor-heading h3,
.key-inline-form h4 {
  margin: 0;
  color: var(--cs-text);
  font-size: 14px;
}

.key-editor-heading span {
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.key-new-list,
.key-saved-list {
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.key-new-row {
  padding-bottom: 9px;
  border-bottom: 1px solid var(--cs-border);
}

.key-input-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.05fr) minmax(0, 0.95fr);
  gap: 12px;
}

.key-input-grid label {
  min-width: 0;
}

.key-new-row-foot {
  gap: 12px;
  min-height: 27px;
  margin-top: 5px;
}

.key-new-row-foot button,
.key-saved-row > button,
.key-inline-actions button,
.key-inline-form-head button {
  padding: 4px 0;
  border: 0;
  background: transparent;
  color: var(--cs-brand);
  font-family: inherit;
  font-size: 11px;
  cursor: pointer;
}

.key-new-row-foot button:disabled,
.key-saved-row > button:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.key-saved-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto auto;
  align-items: center;
  gap: 10px;
  min-height: 52px;
  padding: 7px 11px;
  border: 1px solid var(--cs-border);
  border-radius: 8px;
}

.key-saved-row.current {
  border-color: var(--cs-brand-tint-border);
  background: var(--cs-brand-tint);
}

.key-saved-summary {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 4px;
}

.key-saved-summary strong {
  overflow: hidden;
  color: var(--cs-text);
  font-size: 12px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.key-saved-summary span {
  overflow: hidden;
  color: var(--cs-text-secondary);
  font-size: 10px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.key-saved-row .cs-pill {
  font-size: 10px;
  white-space: nowrap;
}

.key-inline-form {
  display: flex;
  flex-direction: column;
  gap: 11px;
  padding: 11px;
  border: 1px solid var(--cs-brand-tint-border);
  border-radius: 8px;
  background: var(--cs-brand-tint);
}

.key-inline-form-head {
  justify-content: space-between;
}

.key-inline-form h4 {
  font-size: 12px;
}

.key-inline-actions {
  justify-content: flex-end;
  gap: 16px;
}

@media (max-width: 640px) {
  .key-input-grid {
    grid-template-columns: 1fr;
  }

  .key-saved-row {
    grid-template-columns: minmax(0, 1fr) auto auto;
  }

  .key-saved-summary {
    grid-column: 1 / -1;
  }
}
</style>
