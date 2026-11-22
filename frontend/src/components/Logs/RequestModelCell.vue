<script setup lang="ts">
import { computed } from 'vue'
import { TriangleAlert } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { isModelMismatch } from './modelVersion'

const props = defineProps<{
  model: string
  provider: string
  responseModel?: string
}>()

const { t } = useI18n()
const targetModel = computed(() => props.model.trim())
const provider = computed(() => props.provider.trim())
const responseModel = computed(() => (props.responseModel ?? '').trim())
const mismatched = computed(() => isModelMismatch(targetModel.value, responseModel.value))
const targetLabel = computed(() => t('logsPage.model.target', { model: targetModel.value || '—' }))
const providerLabel = computed(() => t('logsPage.model.provider', { provider: provider.value || '—' }))
const upstreamLabel = computed(() => t('logsPage.model.upstream', { model: responseModel.value }))
const cellTitle = computed(() => [
  targetLabel.value,
  providerLabel.value,
  ...(mismatched.value ? [upstreamLabel.value] : []),
].join('\n'))
const ariaLabel = computed(() => mismatched.value
  ? t('logsPage.model.mismatch', {
    target: targetModel.value || '—',
    provider: provider.value || '—',
    upstream: responseModel.value,
  })
  : undefined)
</script>

<template>
  <span
    class="request-model-cell"
    :class="{ 'request-model-cell--mismatch': mismatched }"
    role="cell"
    :title="cellTitle"
    :aria-label="ariaLabel"
  >
    <span class="request-model-cell__target">{{ targetModel || '—' }}</span>
    <span class="request-model-cell__provider">{{ provider || '—' }}</span>
    <span v-if="mismatched" class="request-model-cell__warning">
      <TriangleAlert :size="10" :stroke-width="2" aria-hidden="true" />
      <span class="request-model-cell__upstream">{{ upstreamLabel }}</span>
    </span>
  </span>
</template>

<style scoped>
.request-model-cell {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  min-width: 0;
  height: 52px;
  line-height: 14px;
}

.request-model-cell__target,
.request-model-cell__provider,
.request-model-cell__upstream {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.request-model-cell__target {
  color: var(--cs-text);
  font-size: 12px;
  font-weight: 500;
  line-height: 16px;
}

.request-model-cell__provider {
  color: var(--cs-text-secondary);
  font-size: 11px;
  line-height: 16px;
}

.request-model-cell__warning {
  display: flex;
  align-items: center;
  align-self: flex-start;
  gap: 3px;
  min-width: 0;
  max-width: 100%;
  height: 16px;
  padding: 0 4px;
  border: 1px solid var(--cs-warning-tint-border);
  border-radius: 4px;
  background: var(--cs-warning-tint);
  color: var(--cs-warning);
  font-size: 9px;
  font-weight: 500;
  line-height: 12px;
}

.request-model-cell__warning svg {
  flex-shrink: 0;
}
</style>
