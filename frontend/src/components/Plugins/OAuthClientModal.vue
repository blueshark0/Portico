<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { OAuthClient, type Resource } from '../../services/plugins'
import BaseModal from '../common/BaseModal.vue'

const props = defineProps<{ resource: Resource; authorized: boolean; busy: boolean; error: string }>()
const emit = defineEmits<{
  close: []
  save: [client: OAuthClient, secret: string, clear: boolean]
}>()
const { t } = useI18n()
const original = props.resource.oauthClient!
const client = ref(new OAuthClient(original))
const secret = ref('')
const clear = ref(false)
const keep = computed(() => original.hasSecret && client.value.clientId.trim() === original.clientId)
const invalid = computed(() => !(keep.value && clear.value) && !!secret.value.trim() && !client.value.clientId.trim())
const changed = computed(() =>
  client.value.name.trim() !== original.name || client.value.clientId.trim() !== original.clientId ||
  !!secret.value.trim() || (keep.value && clear.value),
)
function save() {
  if (props.busy || invalid.value || !changed.value) return
  emit('save', client.value, secret.value, keep.value && clear.value)
}
</script>

<template>
  <BaseModal
    open
    :title="t('plugins.oauthSettings')"
    :subtitle="[resource.title, resource.endpoint].filter(Boolean).join(' · ')"
    @close="!busy && emit('close')"
  >
    <form id="plugin-oauth-client" class="pg-stack" @submit.prevent="save">
      <label>
        {{ t('components.mcp.form.oauthClientName') }}
        <input v-model="client.name" class="cs-input" placeholder="Portico" maxlength="64" :disabled="busy" />
        <small class="pg-muted">{{ t('components.mcp.form.oauthClientNameHint') }}</small>
      </label>
      <label>
        {{ t('components.mcp.form.oauthClientId') }}
        <input v-model="client.clientId" class="cs-input" autocomplete="off" :disabled="busy" />
        <small class="pg-muted">{{ t('components.mcp.form.oauthClientIdHint') }}</small>
      </label>
      <label>
        {{ t('components.mcp.form.oauthClientSecret') }}
        <input
          v-model="secret"
          class="cs-input"
          type="password"
          autocomplete="new-password"
          :placeholder="keep ? t('plugins.oauthKeepSecret') : ''"
          :disabled="busy || (keep && clear)"
        />
      </label>
      <label v-if="keep">
        <input v-model="clear" type="checkbox" :disabled="busy" />
        {{ t('plugins.oauthClearSecret') }}
      </label>
      <p v-if="authorized && changed" class="pg-alert">{{ t('plugins.oauthRevokeHint') }}</p>
      <p v-if="invalid || error" class="pg-danger" role="alert">
        {{ invalid ? t('components.mcp.form.errors.oauthSecretWithoutId') : error }}
      </p>
    </form>
    <template #footer>
      <button class="cs-btn" :disabled="busy" @click="emit('close')">{{ t('plugins.cancel') }}</button>
      <button class="cs-btn cs-btn--primary" type="submit" form="plugin-oauth-client" :disabled="busy || invalid || !changed">
        {{ t('plugins.save') }}
      </button>
    </template>
  </BaseModal>
</template>
