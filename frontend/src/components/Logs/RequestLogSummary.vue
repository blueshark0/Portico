<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatUsdPrecise } from '../../utils/currency'
import type { LogStats } from '../../services/logs'

// 当前筛选条件下的八项汇总。
const props = defineProps<{
  stats: LogStats | null
  loading: boolean
}>()

const { t } = useI18n()

const summaryMetrics = computed(() => {
  const stats = props.stats
  const count = (value: number | undefined) => stats ? (value ?? 0).toLocaleString() : '—'
  return [
    {
      key: 'cost',
      label: t('logsPage.filteredSummary.cost'),
      value: stats ? formatUsdPrecise(stats.cost_total) : '—',
    },
    { key: 'requests', label: t('logsPage.filteredSummary.requests'), value: count(stats?.total_requests) },
    {
      key: 'total',
      label: t('logsPage.filteredSummary.totalTokens'),
      value: count(stats ? stats.input_tokens + stats.output_tokens : undefined),
    },
    { key: 'input', label: t('logsPage.filteredSummary.inputTokens'), value: count(stats?.input_tokens) },
    { key: 'output', label: t('logsPage.filteredSummary.outputTokens'), value: count(stats?.output_tokens) },
    { key: 'cacheRead', label: t('logsPage.filteredSummary.cacheRead'), value: count(stats?.cache_read_tokens) },
    { key: 'cacheCreate', label: t('logsPage.filteredSummary.cacheCreate'), value: count(stats?.cache_create_tokens) },
    { key: 'reasoning', label: t('logsPage.filteredSummary.reasoning'), value: count(stats?.reasoning_tokens) },
  ]
})
</script>

<template>
  <section
    class="logs-filter-summary"
    :class="{ 'logs-filter-summary--loading': loading }"
    aria-labelledby="filtered-summary-title"
  >
    <div class="logs-summary-scope">
      <h3 id="filtered-summary-title">{{ t('logsPage.filteredSummary.title') }}</h3>
      <p>{{ t('logsPage.filteredSummary.subtitle') }}</p>
    </div>
    <span class="logs-summary-divider" aria-hidden="true" />
    <div v-for="metric in summaryMetrics" :key="metric.key" class="logs-summary-metric">
      <p class="logs-summary-label">{{ metric.label }}</p>
      <p
        class="logs-summary-value cs-mono"
        :class="{ 'logs-summary-value--brand': metric.key === 'cost' }"
        :title="metric.value"
      >
        {{ metric.value }}
      </p>
    </div>
  </section>
</template>

<style scoped>
.logs-filter-summary {
  display: flex;
  align-items: center;
  flex-shrink: 0;
  gap: 15px;
  height: 56px;
  margin: 10px 17px 0;
  padding: 0 13px;
  overflow: hidden;
  border: 1px solid var(--cs-border);
  border-radius: 10px;
  background: var(--cs-field);
  transition: opacity 0.15s ease;
}

.logs-filter-summary--loading {
  opacity: 0.65;
}

.logs-summary-scope {
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  gap: 3px;
  width: 150px;
}

.logs-summary-scope h3,
.logs-summary-scope p,
.logs-summary-metric p {
  margin: 0;
}

.logs-summary-scope h3 {
  color: var(--cs-text);
  font-size: 12px;
  line-height: 16px;
}

.logs-summary-scope p {
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 14px;
  white-space: nowrap;
}

.logs-summary-divider {
  flex-shrink: 0;
  width: 1px;
  height: 29px;
  background: var(--cs-border);
}

.logs-summary-metric {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.logs-summary-label {
  overflow: hidden;
  color: var(--cs-text-secondary);
  font-size: 10px;
  font-weight: 500;
  line-height: 14px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.logs-summary-value {
  overflow: hidden;
  color: var(--cs-text);
  font-size: 15px;
  font-weight: 400;
  line-height: 19px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.logs-summary-value--brand {
  color: var(--cs-brand);
}

@media (max-width: 1300px) {
  .logs-filter-summary {
    gap: 10px;
  }

  .logs-summary-scope {
    width: 130px;
  }

  .logs-summary-value {
    font-size: 13px;
  }
}
</style>
