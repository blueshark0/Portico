<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountUsageCounterMetric } from '../../services/accountUsage'
import {
  accountUsageMetricLabel,
  formatResetMeta,
  formatUsageCount,
} from './accountUsageFormat'

const props = defineProps<{
  metric: AccountUsageCounterMetric
  now: number
}>()

const { t, locale } = useI18n()
const label = computed(() => accountUsageMetricLabel(props.metric, locale.value, t))
const remaining = computed(() => formatUsageCount(props.metric.remaining, locale.value))
const limit = computed(() => formatUsageCount(props.metric.limit, locale.value))
const unit = computed(() => {
  if (props.metric.unit === 'requests') return t('accountUsage.units.requests')
  if (props.metric.unit === 'count') return t('accountUsage.units.count')
  return props.metric.unit
})
const resetMeta = computed(() => formatResetMeta(props.metric.resetAt, props.now, t))
</script>

<template>
  <div class="counter-metric">
    <div class="counter-metric-heading">
      <p class="counter-metric-label">{{ label }}</p>
      <p class="counter-metric-value">
        {{ t('accountUsage.counterRemaining', { remaining, limit }) }}
        <span v-if="unit">{{ unit }}</span>
      </p>
    </div>
    <p class="counter-metric-meta">{{ resetMeta }}</p>
  </div>
</template>

<style scoped>
.counter-metric {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.counter-metric-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.counter-metric-heading p {
  margin: 0;
}

.counter-metric-label {
  color: var(--cs-text);
  font-size: 11px;
  font-weight: 500;
  line-height: 16px;
}

.counter-metric-value {
  flex-shrink: 0;
  color: var(--cs-text);
  font-family: Inter, sans-serif;
  font-size: 14px;
  font-weight: 500;
  line-height: 20px;
}

.counter-metric-value span {
  margin-left: 3px;
}

.counter-metric-meta {
  margin: 0;
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 15px;
  overflow-wrap: anywhere;
}

@media (max-width: 560px) {
  .counter-metric-heading {
    align-items: flex-start;
    flex-direction: column;
    gap: 4px;
  }

  .counter-metric-value {
    flex-shrink: 1;
  }
}
</style>
