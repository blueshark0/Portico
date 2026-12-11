<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseModal from '../common/BaseModal.vue'
import BaseInput from '../common/BaseInput.vue'
import ProviderAPIKeysEditor from './ProviderAPIKeysEditor.vue'
import { providerTabs } from '../../constants/platforms'
import type { ProviderForm } from './useProviderDirectory'
import type { ProviderID } from '../../services/routing'

const props = defineProps<{
  state: {
    open: boolean
    editing: boolean
    platform: string
    providerId: ProviderID
    form: ProviderForm
    errors: { name: string; apiUrl: string; officialSite: string; proxyUrl: string; apiKeys: string }
    saving: boolean
  }
}>()

const emit = defineEmits<{ (e: 'close'): void; (e: 'submit'): void }>()

const { t } = useI18n()

const title = computed(() =>
  props.state.editing ? t('providersPage.editor.titleEdit') : t('providersPage.editor.titleNew'),
)

</script>

<template>
  <BaseModal
    :open="state.open"
    :title="title"
    :subtitle="t('providersPage.editor.subtitle')"
    @close="emit('close')"
  >
    <div class="pedit">
      <div class="pedit-field">
        <label class="cs-label">{{ t('providersPage.editor.name') }}</label>
        <BaseInput
          v-model="state.form.name"
          :placeholder="t('providersPage.editor.namePlaceholder')"
          :aria-invalid="!!state.errors.name"
        />
        <p v-if="state.errors.name" class="cs-field-error">{{ state.errors.name }}</p>
      </div>

      <div v-if="!state.editing" class="pedit-field">
        <label class="cs-label">{{ t('providersPage.editor.platform') }}</label>
        <select v-model="state.platform" class="cs-select">
          <option v-for="tab in providerTabs" :key="tab.id" :value="tab.id">{{ tab.label }}</option>
        </select>
      </div>

      <div class="pedit-field">
        <label class="cs-label">{{ t('providersPage.editor.apiUrl') }}</label>
        <BaseInput
          v-model="state.form.apiUrl"
          class="cs-mono"
          placeholder="https://api.example.com"
          :aria-invalid="!!state.errors.apiUrl"
        />
        <p v-if="state.errors.apiUrl" class="cs-field-error">{{ state.errors.apiUrl }}</p>
      </div>

      <div class="pedit-field">
        <div class="pedit-label-row">
          <label class="cs-label">{{ t('providersPage.editor.officialSite') }}</label>
          <span class="pedit-hint">{{ t('providersPage.editor.officialSiteHint') }}</span>
        </div>
        <BaseInput
          v-model="state.form.officialSite"
          class="cs-mono"
          placeholder="https://"
          :aria-invalid="!!state.errors.officialSite"
        />
        <p v-if="state.errors.officialSite" class="cs-field-error">{{ state.errors.officialSite }}</p>
      </div>

      <ProviderAPIKeysEditor
        :form="state.form"
        :editing="state.editing"
        :error="state.errors.apiKeys"
      />
    </div>

    <template #footer>
      <button type="button" class="cs-btn" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="cs-btn cs-btn--primary" :disabled="state.saving" @click="emit('submit')">
        {{ state.saving ? t('common.saving') : t('providersPage.editor.save') }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.pedit {
  display: flex;
  flex-direction: column;
  gap: 18px;
  padding-bottom: 10px;
}

.pedit-field :deep(.cs-input) {
  font-family: var(--cs-font-mono);
}

.pedit-field :deep(.cs-input[aria-invalid='true']) {
  border-color: var(--cs-danger);
}

.pedit-label-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin: 0 0 8px;
}

.pedit-label-row .cs-label {
  margin: 0;
}

.pedit-hint {
  font-size: 10px;
  color: var(--cs-text-secondary);
  text-align: right;
}
</style>
