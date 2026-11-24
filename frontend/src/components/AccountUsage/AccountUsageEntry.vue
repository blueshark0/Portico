<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountUsageStatus } from './useAccountUsage'

const props = defineProps<{
  status: AccountUsageStatus
  summary: string
}>()

const emit = defineEmits<{ (event: 'action'): void }>()
const { t } = useI18n()

const disabled = computed(() =>
  props.status === 'loading' || props.status === 'refreshing' || props.status === 'no-key',
)
const actionLabel = computed(() => {
  if (props.status === 'loading' || props.status === 'refreshing') return t('accountUsage.querying')
  if (props.status === 'idle' || props.status === 'no-key') return t('accountUsage.query')
  return t('accountUsage.viewDetails')
})
const primary = computed(() => props.status === 'idle')
</script>

<template>
  <section class="account-usage-entry" aria-live="polite">
    <hr class="cs-divider account-usage-entry-divider" />
    <div class="account-usage-entry-row">
      <div class="account-usage-entry-copy">
        <h3>{{ t('accountUsage.title') }}</h3>
        <p :title="summary">{{ summary }}</p>
      </div>
      <button
        type="button"
        class="cs-btn account-usage-entry-action"
        :class="{ 'cs-btn--primary': primary }"
        :disabled="disabled"
        @click="emit('action')"
      >
        {{ actionLabel }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.account-usage-entry {
  display: flex;
  flex-direction: column;
  gap: 12px;
  height: 53px;
  min-width: 0;
}

.account-usage-entry-divider {
  flex-shrink: 0;
  margin: 0;
}

.account-usage-entry-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: 40px;
  min-width: 0;
}

.account-usage-entry-copy {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.account-usage-entry-copy h3,
.account-usage-entry-copy p {
  margin: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.account-usage-entry-copy h3 {
  color: var(--cs-text);
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
}

.account-usage-entry-copy p {
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 15px;
}

.account-usage-entry-action {
  flex-shrink: 0;
  height: 34px;
  padding: 0 12px;
  font-size: 12px;
}
</style>
