<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { providerTabs } from '../../constants/platforms'
import { formatLocalDate, formatLocalDateTime, formatLocalTime } from '../../utils/dateTime'
import { formatUsdPrecise } from '../../utils/currency'
import type { LogCostTier, RequestLog } from '../../services/logs'
import RequestModelCell from './RequestModelCell.vue'
import { getCostValueClass } from './costTier'
import { useLogsDashboard } from './useLogsDashboard'

const { t } = useI18n()
const router = useRouter()
const {
  filters,
  providerOptions,
  rangeOptions,
  httpStatusOptions,
  summaryStats,
  pagedLogs,
  loading,
  exporting,
  page,
  pageSize,
  pageSizeOptions,
  totalPages,
  totalLogs,
  applyFilters,
  manualRefresh,
  nextPage,
  prevPage,
  updatePageSize,
  exportCsv,
} = useLogsDashboard({ t })

const platformOptions = computed(() => [
  { value: '', label: t('logsPage.filters.allPlatforms') },
  ...providerTabs.map((tab) => ({ value: tab.id as string, label: tab.label })),
])
const costTierOptions = computed<Array<{ value: LogCostTier; label: string }>>(() => [
  { value: 'all', label: t('logsPage.filters.costTiers.all') },
  { value: 'low', label: t('logsPage.filters.costTiers.low') },
  { value: 'medium', label: t('logsPage.filters.costTiers.medium') },
  { value: 'high', label: t('logsPage.filters.costTiers.high') },
])

const summaryMetrics = computed(() => {
  const stats = summaryStats.value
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

const platformLabel = (platform: string) => providerTabs.find((tab) => tab.id === platform)?.label ?? platform
const formatFullTime = (value: string) => formatLocalDateTime(value) || '—'
const pageDate = computed(() => {
  if (pagedLogs.value.length === 0) return ''
  const dates = pagedLogs.value.map((log) => formatLocalDate(log.created_at))
  const firstDate = dates[0]
  if (!firstDate || dates.some((date) => !date)) return ''
  return dates.every((date) => date === firstDate) ? firstDate : ''
})
const formatRowTime = (value: string) => pageDate.value ? (formatLocalTime(value) || '—') : formatFullTime(value)
const timeCellLabel = (log: RequestLog) => `${formatFullTime(log.created_at)} · ${platformLabel(log.platform)}`
const formatDuration = (value: number) => value > 0 ? `${value >= 10 ? value.toFixed(1) : value.toFixed(2)} s` : '—'
const formatCost = (log: RequestLog) => log.has_pricing ? formatUsdPrecise(log.total_cost) : '—'
const isSuccess = (log: RequestLog) => log.http_code >= 200 && log.http_code < 300
const pageStart = computed(() => totalLogs.value === 0 ? 0 : (page.value - 1) * pageSize.value + 1)
const pageEnd = computed(() => totalLogs.value === 0 ? 0 : Math.min(totalLogs.value, pageStart.value + pagedLogs.value.length - 1))

const traceSession = (log: RequestLog) => {
  if (!log.session_id) return
  void router.push({
    path: '/logs/session',
    query: {
      platform: log.platform,
      session: log.session_id,
      request: String(log.id),
    },
  })
}
</script>

<template>
  <div class="logs-request-view">
    <section class="cs-card logs-request-panel" aria-labelledby="request-log-title">
      <div class="logs-request-head">
        <div>
          <h2 id="request-log-title" class="logs-request-title">{{ t('logsPage.recent.title') }}</h2>
          <p>{{ t('logsPage.recent.subtitle') }}</p>
        </div>
        <div class="logs-request-actions">
          <span class="cs-pill cs-pill--brand">{{ t('logsPage.pager.total', { total: totalLogs.toLocaleString() }) }}</span>
          <button type="button" class="cs-btn logs-export" :disabled="totalLogs === 0 || exporting" @click="exportCsv">
            {{ exporting ? t('logsPage.actions.exporting') : t('logsPage.actions.export') }}
          </button>
        </div>
      </div>

      <div class="logs-request-filters">
        <div class="logs-filter-primary">
          <select v-model="filters.platform" class="cs-select" :aria-label="t('logsPage.filters.platform')" @change="applyFilters">
            <option v-for="option in platformOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
          </select>
          <select v-model="filters.provider" class="cs-select" :aria-label="t('logsPage.filters.provider')" @change="applyFilters">
            <option value="">{{ t('logsPage.filters.allProviders') }}</option>
            <option v-for="provider in providerOptions" :key="provider" :value="provider">{{ provider }}</option>
          </select>
          <select v-model="filters.httpStatus" class="cs-select" :aria-label="t('logsPage.filters.status')" @change="applyFilters">
            <option v-for="option in httpStatusOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
          </select>
          <select v-model="filters.rangeKey" class="cs-select" :aria-label="t('logsPage.filters.range')" @change="applyFilters">
            <option v-for="option in rangeOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
          </select>
          <select v-model.number="pageSize" class="cs-select" :aria-label="t('logsPage.filters.pageSize')" @change="updatePageSize">
            <option v-for="option in pageSizeOptions" :key="option.value" :value="option.value">
              {{ t('logsPage.filters.pageSizeOption', { count: option.value }) }}
            </option>
          </select>
          <span class="logs-filter-spacer" />
          <button type="button" class="cs-btn logs-refresh" :disabled="loading" @click="manualRefresh">
            {{ t('logsPage.actions.refresh') }}
          </button>
        </div>
        <div class="logs-cost-filter">
          <span class="logs-cost-label">{{ t('logsPage.filters.costTier') }}</span>
          <button
            v-for="option in costTierOptions"
            :key="option.value"
            type="button"
            class="logs-cost-option"
            :class="{ active: filters.costTier === option.value, 'logs-cost-option--all': option.value === 'all' }"
            :aria-pressed="filters.costTier === option.value"
            @click="filters.costTier = option.value; applyFilters()"
          >
            {{ option.label }}
          </button>
          <span class="logs-cost-hint">{{ t('logsPage.filters.costHint') }}</span>
        </div>
      </div>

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

      <div class="logs-table-scroll" :class="{ 'logs-table-scroll--loading': loading }">
        <div class="logs-rows" role="table" :aria-label="t('logsPage.recent.title')">
          <div class="logs-request-row logs-request-row--head" role="row">
            <span class="logs-time-heading" role="columnheader">
              <span>{{ t('logsPage.columns.time') }}</span>
              <span v-if="pageDate" class="logs-time-heading-date cs-mono">{{ pageDate }}</span>
            </span>
            <span role="columnheader">{{ t('logsPage.columns.model') }}</span>
            <span role="columnheader">{{ t('logsPage.columns.duration') }}</span>
            <span class="logs-token-heading" role="columnheader">
              {{ t('logsPage.columns.tokens') }}
              <span class="logs-token-info" tabindex="0" :aria-label="t('logsPage.recent.tokenHint')" :title="t('logsPage.recent.tokenHint')">i</span>
            </span>
            <span class="logs-cost-heading" role="columnheader">{{ t('logsPage.columns.cost') }}</span>
            <span role="columnheader">{{ t('logsPage.columns.status') }}</span>
            <span class="logs-session-heading" role="columnheader">{{ t('logsPage.columns.actions') }}</span>
          </div>

          <div
            v-for="(log, index) in pagedLogs"
            :key="log.id"
            :data-request-id="log.id"
            class="logs-request-row logs-request-row--data"
            :class="{ 'logs-request-row--alt': index % 2 === 0 }"
            role="row"
          >
            <span
              class="logs-cell-time"
              role="cell"
              :title="formatFullTime(log.created_at)"
              :aria-label="timeCellLabel(log)"
            >
              <span class="logs-cell-time-primary cs-mono">{{ formatRowTime(log.created_at) }}</span>
              <span class="logs-cell-time-secondary">{{ platformLabel(log.platform) }}</span>
            </span>
            <RequestModelCell
              :model="log.model"
              :provider="log.provider"
              :response-model="log.response_model"
            />
            <span class="logs-duration-cell" role="cell">
              <span class="logs-duration-line">
                <span class="logs-duration-label">{{ t('logsPage.columns.durationTotal') }}</span>
                <span class="logs-duration-value logs-duration-value--total cs-mono">{{ formatDuration(log.duration_sec) }}</span>
              </span>
              <span
                class="logs-duration-line logs-duration-line--ttft"
                :class="{ 'logs-cell-muted': !log.ttft_sec }"
                :title="t('logsPage.columns.ttftHint')"
              >
                <span class="logs-duration-label">{{ t('logsPage.columns.ttft') }}</span>
                <span class="logs-duration-value cs-mono">{{ formatDuration(log.ttft_sec) }}</span>
              </span>
            </span>
            <span class="logs-token-cell" role="cell">
              <span class="logs-token-pair logs-token-pair--input">
                <span class="logs-token-dot" aria-hidden="true" />
                <span class="logs-token-label">{{ t('logsPage.tokens.input') }}</span>
                <span class="logs-token-value cs-mono" :title="log.input_tokens.toLocaleString()">{{ log.input_tokens.toLocaleString() }}</span>
              </span>
              <span class="logs-token-pair logs-token-pair--output">
                <span class="logs-token-dot" aria-hidden="true" />
                <span class="logs-token-label">{{ t('logsPage.tokens.output') }}</span>
                <span class="logs-token-value cs-mono" :title="log.output_tokens.toLocaleString()">{{ log.output_tokens.toLocaleString() }}</span>
              </span>
              <span class="logs-token-pair logs-token-pair--cache-read">
                <span class="logs-token-dot" aria-hidden="true" />
                <span class="logs-token-label">{{ t('logsPage.tokens.cacheRead') }}</span>
                <span class="logs-token-value cs-mono" :title="log.cache_read_tokens.toLocaleString()">{{ log.cache_read_tokens.toLocaleString() }}</span>
              </span>
              <span class="logs-token-pair logs-token-pair--cache-write">
                <span class="logs-token-dot" aria-hidden="true" />
                <span class="logs-token-label">{{ t('logsPage.tokens.cacheWrite') }}</span>
                <span class="logs-token-value cs-mono" :title="log.cache_create_tokens.toLocaleString()">{{ log.cache_create_tokens.toLocaleString() }}</span>
              </span>
            </span>
            <span
              class="logs-cell-cost cs-mono"
              :class="log.has_pricing ? getCostValueClass(log) : 'logs-cell-muted'"
              role="cell"
              :title="formatCost(log)"
            >{{ formatCost(log) }}</span>
            <span
              class="logs-result"
              :class="isSuccess(log) ? 'logs-result--success' : 'logs-result--failure'"
              role="cell"
              :title="`HTTP ${log.http_code}`"
            >
              {{ isSuccess(log) ? t('logsPage.status.success') : t('logsPage.status.failure') }}
            </span>
            <span class="logs-session-cell" role="cell">
              <button
                type="button"
                class="cs-btn logs-trace-button"
                :disabled="!log.session_id"
                :title="log.session_id ? t('logsPage.actions.traceTitle') : t('logsPage.actions.traceUnavailable')"
                @click="traceSession(log)"
              >
                {{ t('logsPage.actions.trace') }} ↗
              </button>
            </span>
          </div>
        </div>
      </div>
      <div v-if="pagedLogs.length === 0" class="cs-empty logs-request-empty" role="status">
        {{ loading ? t('logsPage.loading') : t('logsPage.empty') }}
      </div>

      <div class="logs-request-pager">
        <span class="logs-pager-info">{{ t('logsPage.pager.range', { start: pageStart, end: pageEnd, total: totalLogs.toLocaleString() }) }}</span>
        <div class="logs-pager-controls">
          <button type="button" class="cs-btn" :disabled="page <= 1 || loading" @click="prevPage">
            {{ t('logsPage.pager.prev') }}
          </button>
          <span class="cs-pill cs-pill--brand logs-page-current">{{ t('logsPage.pager.current', { page, total: totalPages }) }}</span>
          <button type="button" class="cs-btn" :disabled="page >= totalPages || loading" @click="nextPage">
            {{ t('logsPage.pager.next') }}
          </button>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.logs-request-view {
  margin-top: 23px;
}

.logs-request-panel {
  display: flex;
  flex-direction: column;
  border-radius: 13px;
}

.logs-request-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-shrink: 0;
  gap: 12px;
  height: 55px;
  margin: 16px 17px 0;
}

.logs-request-title {
  margin: 1px 0 0;
  color: var(--cs-text);
  font-size: 16px;
  line-height: 20px;
}

.logs-request-head p {
  margin: 5px 0 0;
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.logs-request-actions {
  display: flex;
  align-items: center;
  gap: 18px;
  padding-top: 1px;
}

.logs-export {
  width: 116px;
  height: 34px;
}

.logs-request-filters {
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  gap: 6px;
  height: 90px;
  margin: 0 17px;
  padding: 9px;
  border-radius: 10px;
  background: var(--cs-field);
}

.logs-filter-primary {
  display: grid;
  grid-template-columns: 192px 196px 162px 178px 171px minmax(0, 1fr) 113px;
  gap: 10px;
  height: 36px;
}

.logs-filter-primary .cs-select {
  min-width: 0;
  min-height: 36px;
  height: 36px;
  background-color: var(--cs-surface);
}

.logs-refresh {
  width: 113px;
  height: 34px;
  align-self: center;
}

.logs-cost-filter {
  display: flex;
  align-items: center;
  gap: 7px;
  height: 30px;
  min-width: 0;
}

.logs-cost-label {
  margin: 0 33px 0 4px;
  color: var(--cs-text-secondary);
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
}

.logs-cost-option {
  width: 62px;
  height: 30px;
  padding: 0;
  border: 1px solid var(--cs-border);
  border-radius: 8px;
  background: var(--cs-surface);
  color: var(--cs-text);
  font: 500 11px var(--cs-font);
  cursor: pointer;
}

.logs-cost-option--all {
  width: 75px;
}

.logs-cost-option.active {
  border-color: var(--cs-brand-tint-border);
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
}

.logs-cost-hint {
  margin-left: 38px;
  color: var(--cs-text-secondary);
  font-size: 10px;
  white-space: nowrap;
}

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

.logs-table-scroll {
  max-height: clamp(160px, 55vh, 420px);
  min-width: 0;
  margin: 8px 17px 0;
  overflow: auto;
  transition: opacity 0.15s ease;
}

.logs-table-scroll--loading {
  opacity: 0.6;
}

.logs-rows {
  --logs-columns:
    minmax(150px, 0.85fr)
    minmax(154px, 1.3fr)
    minmax(108px, 0.82fr)
    minmax(190px, 1.13fr)
    minmax(100px, 0.7fr)
    minmax(68px, 0.65fr)
    minmax(106px, 0.7fr);
  min-width: 960px;
}

.logs-request-row {
  display: grid;
  grid-template-columns: var(--logs-columns);
  column-gap: 10px;
  align-items: center;
  padding-inline: 12px;
  color: var(--cs-text);
  font-size: 11px;
}

.logs-request-row > * {
  min-width: 0;
}

.logs-request-row--head {
  position: sticky;
  top: 0;
  z-index: 3;
  min-height: 36px;
  border-bottom: 1px solid var(--cs-border);
  border-radius: 7px 7px 0 0;
  background: var(--cs-field);
  color: var(--cs-text-secondary);
  font-size: 11px;
  font-weight: 500;
}

.logs-request-row--data {
  min-height: 64px;
  padding-block: 4px;
}

.logs-request-row--alt {
  background: var(--cs-field);
}

.logs-time-heading {
  display: flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}

.logs-time-heading-date {
  color: var(--cs-text-secondary);
  font-size: 10px;
  font-weight: 400;
}

.logs-cell-time {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
}

.logs-cell-time-primary {
  overflow: hidden;
  color: var(--cs-text);
  font-size: 12px;
  font-weight: 500;
  line-height: 16px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.logs-cell-time-secondary {
  overflow: hidden;
  color: var(--cs-text-secondary);
  font-size: 11px;
  line-height: 16px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.logs-duration-cell {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  width: 108px;
}

.logs-duration-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  line-height: 16px;
}

.logs-duration-label {
  color: inherit;
  font-size: 10px;
  font-weight: 500;
  white-space: nowrap;
}

.logs-duration-value {
  color: inherit;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.logs-duration-value--total {
  color: var(--cs-text);
  font-size: 13px;
  font-weight: 600;
}

.logs-duration-line--ttft {
  color: var(--cs-metric-reasoning);
}

.logs-duration-line--ttft.logs-cell-muted {
  color: var(--cs-text-secondary);
}

.logs-token-heading {
  display: flex;
  align-items: center;
  gap: 8px;
}

.logs-token-info {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 25px;
  height: 25px;
  border: 1px solid var(--cs-border);
  border-radius: 50%;
  background: var(--cs-surface);
  color: var(--cs-brand);
  font: 500 11px var(--cs-font-mono);
  outline: none;
}

.logs-token-info:focus-visible {
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--cs-brand) 15%, transparent);
}

.logs-token-cell {
  display: grid;
  grid-auto-rows: 14px;
  width: 190px;
}

.logs-token-pair {
  display: grid;
  grid-template-columns: 5px minmax(0, 1fr) max-content;
  align-items: center;
  gap: 6px;
  line-height: 14px;
  white-space: nowrap;
}

.logs-token-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}

.logs-token-label {
  overflow: hidden;
  color: inherit;
  font-size: 10px;
  font-weight: 500;
  text-overflow: ellipsis;
}

.logs-token-value {
  color: inherit;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.logs-token-pair--input {
  color: var(--cs-metric-input);
}

.logs-token-pair--output {
  color: var(--cs-metric-output);
}

.logs-token-pair--cache-read {
  color: var(--cs-metric-cache-read);
}

.logs-token-pair--cache-write {
  color: var(--cs-metric-cache-create);
}

.logs-cost-heading,
.logs-cell-cost {
  width: 100px;
  overflow: hidden;
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.logs-cell-cost {
  color: var(--cs-text);
  font-size: 12px;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.logs-cell-cost.token-cost-low {
  color: var(--cs-success);
}

.logs-cell-cost.token-cost-medium {
  color: var(--cs-warning);
}

.logs-cell-cost.token-cost-high {
  color: var(--cs-danger);
}

.logs-cell-muted {
  color: var(--cs-text-secondary);
}

.logs-result {
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
}

.logs-result--success {
  color: var(--cs-success);
}

.logs-result--failure {
  color: var(--cs-danger);
}

.logs-session-heading,
.logs-session-cell {
  justify-self: center;
}

.logs-trace-button {
  width: 106px;
  height: 29px;
  padding: 0;
  border-radius: 7px;
  color: var(--cs-brand);
  font-size: 10px;
}

.logs-request-empty {
  min-height: 104px;
  margin-inline: 17px;
}

.logs-request-pager {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: 8px 17px 12px;
  padding-top: 8px;
  border-top: 1px solid var(--cs-border);
}

.logs-pager-info {
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.logs-pager-controls {
  display: flex;
  align-items: center;
  flex-shrink: 0;
  gap: 8px;
  margin-left: auto;
}

.logs-pager-controls .cs-btn {
  height: 32px;
}

.logs-page-current {
  height: 22px;
  border-radius: 6px;
}

@media (max-width: 1300px) {
  .logs-filter-primary {
    grid-template-columns: repeat(5, minmax(100px, 1fr)) 113px;
  }

  .logs-filter-spacer {
    display: none;
  }

  .logs-cost-hint {
    display: none;
  }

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

@media (max-width: 980px) {
  .logs-request-filters {
    height: 132px;
  }

  .logs-filter-primary {
    grid-template-columns: repeat(3, minmax(0, 1fr));
    height: 78px;
    row-gap: 6px;
  }

  .logs-refresh {
    width: 100%;
  }

  .logs-cost-filter {
    margin-top: 6px;
  }

  .logs-request-actions .cs-pill {
    display: none;
  }
}
</style>
