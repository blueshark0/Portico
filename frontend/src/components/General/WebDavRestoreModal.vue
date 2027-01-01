<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseModal from '../common/BaseModal.vue'
import BaseInput from '../common/BaseInput.vue'

const props = defineProps<{
  open: boolean
  busy: boolean
  local: boolean
  passphrase: string
  snapshotTime: string
  error: string
}>()

const emit = defineEmits<{
  close: []
  confirm: [passphrase: string]
}>()

const { t } = useI18n()
const input = ref('')

watch(() => props.open, (open) => {
  input.value = open ? props.passphrase : ''
})

const submit = () => {
  if (!props.busy && input.value.trim()) emit('confirm', input.value)
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="t(local ? 'settingsPage.restore.local' : 'settingsPage.restore.title')"
    :subtitle="snapshotTime || t('settingsPage.restore.latest')"
    @close="!busy && emit('close')"
  >
    <label class="cs-label">{{ t('settingsPage.restore.passphrase') }}</label>
    <BaseInput
      v-model="input"
      type="password"
      :disabled="busy"
      :placeholder="t('settingsPage.restore.passphrasePlaceholder')"
      @keydown.enter="submit"
    />
    <p class="cs-field-hint">{{ t('settingsPage.restore.passphraseHint') }}</p>
    <p v-if="error" role="alert" class="sync-error">{{ error }}</p>
    <template #footer>
      <button type="button" class="cs-btn" :disabled="busy" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="cs-btn cs-btn--primary" :disabled="busy || !input.trim()" @click="submit">
        {{ t(busy ? 'settingsPage.preview.loading' : 'settingsPage.restore.confirm') }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.sync-error {
  color: var(--cs-danger);
  font-size: 12px;
}
</style>
