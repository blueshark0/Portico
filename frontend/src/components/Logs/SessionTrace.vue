<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { providerTabs } from '../../constants/platforms'
import { formatLocalDateTime } from '../../utils/dateTime'
import SessionTraceSide from './SessionTraceSide.vue'
import SessionTraceTimeline from './SessionTraceTimeline.vue'
import { useSessionTrace } from './useSessionTrace'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const {
  fullMetrics,
  latestRequest,
  load,
  loadFailed,
  loading,
  logs,
  oldestRequest,
  platform,
  range,
  referenceDay,
  scopeMetrics,
  scopedLogs,
  selectedRequest,
  selectedRequestId,
  sessionId,
  sourceRequest,
  status,
  visibleLogs,
} = useSessionTrace()

const platformLabel = computed(() => providerTabs.find((tab) => tab.id === platform.value)?.label ?? platform.value)
const fullTime = (value?: string) => value ? formatLocalDateTime(value).replaceAll('-', '/') : '—'
const shortDay = (day: string) => day ? day.slice(5).replace('-', '/') : '—'
const successRate = computed(() => scopeMetrics.value.requests > 0 ? scopeMetrics.value.successful / scopeMetrics.value.requests * 100 : null)
const failureRate = computed(() => scopeMetrics.value.requests > 0 ? scopeMetrics.value.failed / scopeMetrics.value.requests * 100 : null)
const cacheShare = computed(() => scopeMetrics.value.requests > 0 ? scopeMetrics.value.cacheHits / scopeMetrics.value.requests * 100 : null)
const percent = (value: number | null) => value === null ? '—' : `${value.toFixed(1)}%`

const metrics = computed(() => [
  {
    key: 'requests',
    label: t(range.value === 'day' ? 'sessionTrace.metrics.dayRequests' : 'sessionTrace.metrics.totalRequests'),
    value: scopeMetrics.value.requests.toLocaleString(),
    hint: t('sessionTrace.metrics.requestHint', { success: scopeMetrics.value.successful, failed: scopeMetrics.value.failed }),
    tone: '',
  },
  {
    key: 'success',
    label: t('sessionTrace.metrics.successRate'),
    value: percent(successRate.value),
    hint: t('sessionTrace.metrics.ratio', { part: scopeMetrics.value.successful, total: scopeMetrics.value.requests }),
    tone: 'success',
  },
  {
    key: 'failed',
    label: t('sessionTrace.metrics.failureRate'),
    value: percent(failureRate.value),
    hint: t('sessionTrace.metrics.ratio', { part: scopeMetrics.value.failed, total: scopeMetrics.value.requests }),
    tone: 'danger',
  },
  {
    key: 'cache',
    label: t('sessionTrace.metrics.cacheShare'),
    value: percent(cacheShare.value),
    hint: t('sessionTrace.metrics.cacheHint', { hits: scopeMetrics.value.cacheHits, total: scopeMetrics.value.requests }),
    tone: 'reasoning',
  },
])

const coverageStart = computed(() => shortDay(oldestRequest.value ? formatLocalDateTime(oldestRequest.value.created_at).slice(0, 10) : ''))
const coverageEnd = computed(() => shortDay(latestRequest.value ? formatLocalDateTime(latestRequest.value.created_at).slice(0, 10) : ''))
const rangeSummary = computed(() => {
  if (range.value === 'day') {
    return t('sessionTrace.range.daySummary', { date: shortDay(referenceDay.value), count: scopeMetrics.value.requests })
  }
  return t('sessionTrace.range.fullSummary', {
    count: fullMetrics.value.requests,
    start: coverageStart.value,
    end: coverageEnd.value,
  })
})
const timelineSubtitle = computed(() => range.value === 'day'
  ? t('sessionTrace.timeline.daySubtitle', { date: shortDay(referenceDay.value) })
  : t('sessionTrace.timeline.fullSubtitle', { start: coverageStart.value, end: coverageEnd.value }))

const isSessionsRoute = computed(() => route.meta.nav === 'sessions')
const backToParent = () => {
  if (isSessionsRoute.value) {
    void router.push({ path: '/sessions' })
    return
  }
  void router.push({ path: '/logs', query: { view: 'requests' } })
}
</script>

<template>
  <div class="cs-page trace-page">
    <div class="cs-page-head">
      <div>
        <h1 class="cs-page-title">{{ t('sessionTrace.title') }}</h1>
        <p class="cs-page-sub">{{ t(isSessionsRoute ? 'sessionTrace.sessionsSubtitle' : 'sessionTrace.subtitle') }}</p>
      </div>
      <div class="cs-page-actions">
        <button type="button" class="cs-btn trace-back" @click="backToParent">{{ t(isSessionsRoute ? 'sessionTrace.backToSessions' : 'sessionTrace.back') }}</button>
      </div>
    </div>

    <div v-if="logs.length === 0" class="cs-card trace-state">
      <p>{{ loading ? t('sessionTrace.loading') : loadFailed ? t('sessionTrace.loadFailed') : t('sessionTrace.empty') }}</p>
      <button v-if="loadFailed" type="button" class="cs-btn" @click="load">{{ t('sessionTrace.retry') }}</button>
    </div>

    <template v-else>
      <section class="cs-card trace-identity" :aria-label="t('sessionTrace.title')">
        <div class="trace-identity-main">
          <div class="trace-identity-title">
            <span class="cs-pill cs-pill--success trace-recorded">{{ t('sessionTrace.recorded') }}</span>
            <h2 :title="sessionId">{{ platformLabel }} · {{ t('sessionTrace.sessionLabel') }} {{ sessionId }}</h2>
          </div>
          <p class="trace-identity-meta">
            {{ t('sessionTrace.identity', {
              start: fullTime(oldestRequest?.created_at),
              last: fullTime(latestRequest?.created_at),
              provider: latestRequest?.provider || '—',
              model: latestRequest?.model || '—',
            }) }}
          </p>
        </div>
        <div class="trace-full-summary">
          <div class="trace-full-line">
            <div>
              <p>{{ t('sessionTrace.fullLifecycle') }}</p>
              <strong>{{ t('sessionTrace.requestCount', { count: fullMetrics.requests }) }}</strong>
            </div>
            <span>{{ t('sessionTrace.fullOutcome', { success: fullMetrics.successful, failed: fullMetrics.failed }) }}</span>
          </div>
          <span v-if="sourceRequest" class="cs-pill cs-pill--brand trace-source-entry">
            {{ t('sessionTrace.enteredFrom', { time: fullTime(sourceRequest.created_at).slice(5) }) }}
          </span>
        </div>
      </section>

      <div class="cs-card trace-range-bar">
        <span class="trace-range-label">{{ t('sessionTrace.range.label') }}</span>
        <button type="button" class="trace-range-tab trace-range-tab--day" :class="{ active: range === 'day' }" :aria-pressed="range === 'day'" @click="range = 'day'; status = 'all'">
          {{ t('sessionTrace.range.day', { date: shortDay(referenceDay) }) }}
        </button>
        <button type="button" class="trace-range-tab trace-range-tab--full" :class="{ active: range === 'full' }" :aria-pressed="range === 'full'" @click="range = 'full'; status = 'all'">
          {{ t('sessionTrace.range.full') }}
        </button>
        <span class="trace-range-summary">{{ rangeSummary }}</span>
      </div>

      <div class="trace-metrics">
        <article v-for="metric in metrics" :key="metric.key" class="cs-card trace-metric">
          <p class="trace-metric-label">{{ metric.label }}</p>
          <p class="trace-metric-value" :class="`trace-metric-value--${metric.tone}`">{{ metric.value }}</p>
          <p class="trace-metric-hint">{{ metric.hint }}</p>
        </article>
      </div>

      <div class="trace-content">
        <SessionTraceTimeline
          v-model:selected-id="selectedRequestId"
          v-model:status="status"
          :logs="visibleLogs"
          :scoped-count="scopedLogs.length"
          :subtitle="timelineSubtitle"
        />

        <SessionTraceSide :range="range" :metrics="scopeMetrics" :request="selectedRequest" />
      </div>
      <p class="trace-note">{{ t('sessionTrace.note') }}</p>
    </template>
  </div>
</template>

<style scoped>
.trace-page {
  gap: 0;
  padding-right: 19px;
  padding-bottom: 20px;
}

.trace-page .cs-page-head {
  margin-bottom: 17px;
}

.trace-page .cs-page-sub {
  margin-top: 4px;
  font-size: 12px;
  line-height: 17px;
}

.trace-page .cs-page-actions {
  padding-top: 4px;
}

.trace-back {
  width: 154px;
  height: 34px;
}

.trace-state {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  gap: 14px;
  min-height: 280px;
  color: var(--cs-text-secondary);
  font-size: 12px;
}

.trace-state p {
  margin: 0;
}

.trace-identity {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 24px;
  height: 104px;
  padding: 13px 15px;
  border-radius: 12px;
}

.trace-identity-main {
  min-width: 0;
}

.trace-identity-title {
  display: flex;
  align-items: center;
  gap: 12px;
  height: 23px;
}

.trace-recorded {
  width: 68px;
  height: 23px;
  flex-shrink: 0;
  padding: 0;
  border-radius: 6px;
}

.trace-identity-title h2 {
  overflow: hidden;
  margin: 0;
  color: var(--cs-text);
  font-size: 14px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trace-identity-meta {
  overflow: hidden;
  margin: 13px 0 0 2px;
  color: var(--cs-text-secondary);
  font-size: 11px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trace-full-summary {
  width: 450px;
  flex-shrink: 0;
}

.trace-full-line {
  display: flex;
  align-items: center;
  gap: 24px;
}

.trace-full-line p {
  margin: 0 0 2px;
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.trace-full-line strong {
  color: var(--cs-text);
  font-size: 20px;
}

.trace-full-line > span {
  margin-top: 19px;
  color: var(--cs-text-secondary);
  font-size: 11px;
  white-space: nowrap;
}

.trace-source-entry {
  width: 250px;
  height: 23px;
  margin-top: 11px;
  border-radius: 6px;
}

.trace-range-bar {
  display: flex;
  align-items: center;
  gap: 7px;
  height: 42px;
  margin-top: 10px;
  padding: 4px 13px;
  border-radius: 10px;
}

.trace-range-label {
  margin-right: 33px;
  color: var(--cs-text-secondary);
  font-size: 11px;
  font-weight: 500;
}

.trace-range-tab {
  height: 32px;
  padding: 0 12px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: var(--cs-surface);
  color: var(--cs-text-secondary);
  font: 500 11px var(--cs-font);
  cursor: pointer;
  white-space: nowrap;
}

.trace-range-tab--day {
  width: 190px;
}

.trace-range-tab--full {
  width: 140px;
}

.trace-range-tab.active {
  border-color: var(--cs-brand-tint-border);
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
}

.trace-range-summary {
  overflow: hidden;
  margin-left: auto;
  color: var(--cs-text-secondary);
  font-size: 11px;
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trace-metrics {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 20px;
  height: 93px;
  margin-top: 13px;
}

.trace-metric {
  position: relative;
  height: 93px;
  padding: 10px 13px;
  border-radius: 12px;
}

.trace-metric p {
  margin: 0;
}

.trace-metric-label {
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.trace-metric-value {
  margin-top: 4px !important;
  color: var(--cs-text);
  font-size: 24px;
  font-weight: 700;
  line-height: 32px;
}

.trace-metric-value--success {
  color: var(--cs-success);
}

.trace-metric-value--danger {
  color: var(--cs-danger);
}

.trace-metric-value--reasoning {
  color: var(--cs-metric-reasoning);
}

.trace-metric-hint {
  position: absolute;
  right: 14px;
  bottom: 12px;
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.trace-content {
  display: grid;
  grid-template-columns: minmax(0, 810px) minmax(320px, 400px);
  gap: 20px;
  height: 398px;
  margin-top: 15px;
}

.trace-note {
  margin: 20px 0 0;
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 14px;
}

@media (max-width: 1100px) {
  .trace-full-summary {
    width: 330px;
  }

  .trace-identity-meta {
    white-space: normal;
  }

  .trace-content {
    grid-template-columns: minmax(0, 1fr);
    height: auto;
  }
}

@media (max-width: 800px) {
  .trace-full-summary,
  .trace-range-summary {
    display: none;
  }

  .trace-metrics {
    height: auto;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
