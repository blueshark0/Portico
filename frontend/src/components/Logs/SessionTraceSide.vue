<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatUsdPrecise } from '../../utils/currency'
import type { RequestLog } from '../../services/logs'
import type { SessionTraceMetrics, SessionTraceRange } from './useSessionTrace'

// 右侧栏：当前范围的用量汇总，以及选中请求的概要。
const props = defineProps<{
  range: SessionTraceRange
  metrics: SessionTraceMetrics
  request: RequestLog | null
}>()

const { t } = useI18n()

const duration = (value: number) => value > 0 ? `${value >= 10 ? value.toFixed(1) : value.toFixed(2)} s` : '—'
const usageItems = computed(() => [
  { key: 'input', label: t('sessionTrace.usage.input'), value: props.metrics.inputTokens },
  { key: 'output', label: t('sessionTrace.usage.output'), value: props.metrics.outputTokens },
  { key: 'cacheRead', label: t('sessionTrace.usage.cacheRead'), value: props.metrics.cacheReadTokens },
  { key: 'cacheCreate', label: t('sessionTrace.usage.cacheCreate'), value: props.metrics.cacheCreateTokens },
])
const selectedIsSuccess = computed(() => !!props.request && props.request.http_code >= 200 && props.request.http_code < 300)
</script>

<template>
  <aside class="trace-side">
    <section class="cs-card trace-usage" aria-labelledby="trace-usage-title">
      <h2 id="trace-usage-title">{{ t('sessionTrace.usage.title') }}</h2>
      <p class="trace-usage-scope">{{ t(range === 'day' ? 'sessionTrace.usage.day' : 'sessionTrace.usage.full') }}</p>
      <div class="trace-usage-grid">
        <div v-for="item in usageItems" :key="item.key">
          <p>{{ item.label }}</p>
          <strong class="cs-mono">{{ item.value.toLocaleString() }}</strong>
        </div>
      </div>
      <div class="trace-total-cost">
        <span>{{ t('sessionTrace.usage.totalCost') }}</span>
        <strong>{{ formatUsdPrecise(metrics.totalCost) }}</strong>
      </div>
    </section>

    <section v-if="request" class="cs-card trace-source" aria-labelledby="trace-source-title">
      <div class="trace-source-head">
        <h2 id="trace-source-title">{{ t('sessionTrace.source.title') }}</h2>
        <span class="cs-pill" :class="selectedIsSuccess ? 'cs-pill--success' : 'cs-pill--danger'">
          {{ t(selectedIsSuccess ? 'sessionTrace.source.success' : 'sessionTrace.source.failure', { code: request.http_code }) }}
        </span>
      </div>
      <p class="trace-source-id cs-mono">{{ t('sessionTrace.source.id', { id: request.id }) }}</p>
      <div class="trace-source-metrics">
        <div><p>{{ t('sessionTrace.source.cost') }}</p><strong>{{ request.has_pricing ? formatUsdPrecise(request.total_cost) : '—' }}</strong></div>
        <div><p>{{ t('sessionTrace.source.ttft') }}</p><strong class="trace-source-ttft">{{ duration(request.ttft_sec) }}</strong></div>
        <div><p>{{ t('sessionTrace.source.duration') }}</p><strong>{{ duration(request.duration_sec) }}</strong></div>
      </div>
      <p class="trace-source-note">{{ t('sessionTrace.source.note') }}</p>
    </section>
  </aside>
</template>

<style scoped>
.trace-side {
  display: flex;
  flex-direction: column;
  gap: 14px;
  height: 398px;
}

.trace-usage {
  height: 235px;
  flex-shrink: 0;
  padding: 12px 15px;
  border-radius: 12px;
}

.trace-usage h2 {
  margin: 0;
  color: var(--cs-text);
  font-size: 14px;
}

.trace-usage-scope {
  margin: 6px 0 0;
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.trace-usage-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px 20px;
  margin-top: 14px;
}

.trace-usage-grid p {
  margin: 0 0 4px;
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.trace-usage-grid strong {
  color: var(--cs-text);
  font-size: 14px;
  font-weight: 500;
}

.trace-total-cost {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 48px;
  margin-top: 12px;
  border-top: 1px solid var(--cs-border);
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.trace-total-cost strong {
  color: var(--cs-text);
  font-size: 20px;
}

.trace-source {
  height: 149px;
  flex-shrink: 0;
  padding: 11px 14px;
  border-radius: 12px;
}

.trace-source-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.trace-source-head h2 {
  margin: 0;
  color: var(--cs-text);
  font-size: 13px;
}

.trace-source-head .cs-pill {
  height: 23px;
  border-radius: 6px;
}

.trace-source-id {
  margin: 7px 0 0;
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.trace-source-metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  margin-top: 13px;
}

.trace-source-metrics p {
  margin: 0 0 6px;
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.trace-source-metrics strong {
  color: var(--cs-text);
  font-size: 13px;
  font-weight: 500;
}

.trace-source-metrics .trace-source-ttft {
  color: var(--cs-brand);
}

.trace-source-note {
  margin: 10px 0 0;
  color: var(--cs-text-secondary);
  font-size: 9px;
}

@media (max-width: 1100px) {
  .trace-side {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    height: auto;
  }

  .trace-usage,
  .trace-source {
    height: 235px;
  }
}

@media (max-width: 800px) {
  .trace-side {
    grid-template-columns: minmax(0, 1fr);
  }

  .trace-source {
    height: 170px;
  }
}
</style>
