<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { TriangleAlert } from 'lucide-vue-next'
import type { AccountUsageRatioMetric } from '../../services/accountUsage'
import {
  accountUsageMetricLabel,
  clampUsedRatio,
  formatResetMeta,
  formatUsagePercent,
} from './accountUsageFormat'

const props = defineProps<{
  metric: AccountUsageRatioMetric
  now: number
}>()

const { t, locale } = useI18n()
const label = computed(() => accountUsageMetricLabel(props.metric, locale.value, t))
const usedRatio = computed(() => clampUsedRatio(props.metric.usedRatio))
const usedText = computed(() => formatUsagePercent(usedRatio.value, locale.value))
const remainingText = computed(() => formatUsagePercent(1 - usedRatio.value, locale.value))
const severity = computed(() => {
  if (usedRatio.value >= 0.95) return 'danger'
  if (usedRatio.value >= 0.8) return 'warning'
  return 'brand'
})
const statusText = computed(() => {
  if (usedRatio.value >= 1) return t('accountUsage.statusLimit')
  if (severity.value === 'danger') return t('accountUsage.statusNearLimit')
  if (severity.value === 'warning') return t('accountUsage.statusHigh')
  return ''
})
const resetMeta = computed(() => formatResetMeta(props.metric.resetAt, props.now, t))
const ariaValue = computed(() => Math.round(usedRatio.value * 10000) / 100)
</script>

<template>
  <div class="ratio-metric">
    <div class="ratio-metric-heading">
      <div class="ratio-metric-label">
        <span>{{ label }}</span>
        <span v-if="statusText" class="ratio-metric-status" :class="`is-${severity}`">
          <TriangleAlert :size="11" :stroke-width="2" aria-hidden="true" />
          {{ statusText }}
        </span>
      </div>
      <p class="ratio-metric-value">
        <span>{{ t('accountUsage.used') }}</span>
        <strong>{{ usedText }}</strong>
      </p>
    </div>
    <div
      class="ratio-meter"
      :class="`is-${severity}`"
      role="meter"
      :aria-label="t('accountUsage.meterLabel', { label })"
      :aria-valuenow="ariaValue"
      :aria-valuemin="0"
      :aria-valuemax="100"
      :aria-valuetext="`${usedText} / ${remainingText}`"
    >
      <div class="ratio-meter-fill" :style="{ width: `${usedRatio * 100}%` }" aria-hidden="true" />
    </div>
    <p class="ratio-metric-meta">
      {{ t('accountUsage.remaining', { value: remainingText }) }} · {{ resetMeta }}
    </p>
  </div>
</template>

<style scoped>
.ratio-metric {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.ratio-metric-heading,
.ratio-metric-label,
.ratio-metric-value,
.ratio-metric-status {
  display: flex;
  align-items: center;
}

.ratio-metric-heading {
  justify-content: space-between;
  gap: 12px;
}

.ratio-metric-label {
  gap: 6px;
  min-width: 0;
  color: var(--cs-text);
  font-size: 11px;
  font-weight: 500;
  line-height: 16px;
}

.ratio-metric-status {
  flex-shrink: 0;
  gap: 3px;
  border-radius: var(--cs-r-pill);
  padding: 2px 5px;
  font-size: 9px;
  font-weight: 400;
}

.ratio-metric-status.is-warning {
  background: var(--cs-warning-tint);
  color: var(--cs-warning);
}

.ratio-metric-status.is-danger {
  background: var(--cs-danger-tint);
  color: var(--cs-danger);
}

.ratio-metric-value {
  flex-shrink: 0;
  align-items: baseline;
  gap: 6px;
  margin: 0;
}

.ratio-metric-value span {
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.ratio-metric-value strong {
  color: var(--cs-text);
  font-family: Inter, sans-serif;
  font-size: 18px;
  font-weight: 500;
  line-height: 24px;
}

.ratio-meter {
  width: 100%;
  height: 6px;
  overflow: hidden;
  border-radius: var(--cs-r-pill);
  background: var(--cs-brand-tint);
}

.ratio-meter-fill {
  height: 100%;
  min-width: 0;
  border-radius: inherit;
  background: var(--cs-brand);
  transition: width 0.2s ease;
}

.ratio-meter.is-warning {
  background: var(--cs-warning-tint);
}

.ratio-meter.is-warning .ratio-meter-fill {
  background: var(--cs-warning);
}

.ratio-meter.is-danger {
  background: var(--cs-danger-tint);
}

.ratio-meter.is-danger .ratio-meter-fill {
  background: var(--cs-danger);
}

.ratio-metric-meta {
  margin: 0;
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 15px;
  overflow-wrap: anywhere;
}

@media (prefers-reduced-motion: reduce) {
  .ratio-meter-fill {
    transition: none;
  }
}
</style>
