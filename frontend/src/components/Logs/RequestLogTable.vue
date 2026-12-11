<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { providerTabs } from '../../constants/platforms'
import { formatLocalDate, formatLocalDateTime, formatLocalTime } from '../../utils/dateTime'
import { formatUsdPrecise } from '../../utils/currency'
import type { RequestLog } from '../../services/logs'
import RequestModelCell from './RequestModelCell.vue'
import { getCostValueClass } from './costTier'
import { pricingBadgeKind, pricingBadgeTitle } from './pricingBadge'

// 请求日志表格：表头与数据行。表头行和数据行共用同一套列定义，必须放在一起。
// 空态提示在滚动容器之外，由父组件渲染。
const props = withDefaults(defineProps<{
  logs: RequestLog[]
  loading: boolean
  // 已设置自定义价格的模型（小写），用于提示旧的未定价记录「对之后的新请求生效」。
  customPriceModels?: ReadonlySet<string>
}>(), { customPriceModels: () => new Set<string>() })
const emit = defineEmits<{
  (event: 'trace', log: RequestLog): void
  (event: 'set-price', log: RequestLog): void
}>()

const { t } = useI18n()

const platformLabel = (platform: string) => providerTabs.find((tab) => tab.id === platform)?.label ?? platform
const formatFullTime = (value: string) => formatLocalDateTime(value) || '—'
const pageDate = computed(() => {
  if (props.logs.length === 0) return ''
  const dates = props.logs.map((log) => formatLocalDate(log.created_at))
  const firstDate = dates[0]
  if (!firstDate || dates.some((date) => !date)) return ''
  return dates.every((date) => date === firstDate) ? firstDate : ''
})
const formatRowTime = (value: string) => pageDate.value ? (formatLocalTime(value) || '—') : formatFullTime(value)
const timeCellLabel = (log: RequestLog) => `${formatFullTime(log.created_at)} · ${platformLabel(log.platform)}`
const formatDuration = (value: number) => value > 0 ? `${value >= 10 ? value.toFixed(1) : value.toFixed(2)} s` : '—'
const formatCost = (log: RequestLog) => log.has_pricing ? formatUsdPrecise(log.total_cost) : '—'
const isSuccess = (log: RequestLog) => log.http_code >= 200 && log.http_code < 300
const badgeTitle = (log: RequestLog) => {
  const kind = pricingBadgeKind(log)
  return kind ? pricingBadgeTitle(t, kind, log, props.customPriceModels.has(log.model.trim().toLowerCase())) : ''
}

// 跳转由父组件负责，这里只上报被点击的请求。
const traceSession = (log: RequestLog) => emit('trace', log)
</script>

<template>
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
        v-for="(log, index) in logs"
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
        <span class="logs-cost-cell" role="cell">
          <span
            class="logs-cell-cost cs-mono"
            :class="log.has_pricing ? getCostValueClass(log) : 'logs-cell-muted'"
            :title="formatCost(log)"
          >{{ formatCost(log) }}</span>
          <button
            v-if="pricingBadgeKind(log)"
            type="button"
            class="logs-pricing-badge"
            :class="`logs-pricing-badge--${pricingBadgeKind(log)}`"
            :title="badgeTitle(log)"
            :aria-label="badgeTitle(log)"
            @click="emit('set-price', log)"
          >
            {{ t(`modelPricing.badge.${pricingBadgeKind(log)}`) }}
          </button>
        </span>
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
</template>

<style scoped>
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
    minmax(124px, 0.8fr)
    minmax(68px, 0.65fr)
    minmax(106px, 0.7fr);
  min-width: 984px;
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

.logs-cost-heading {
  justify-self: end;
  text-align: right;
  white-space: nowrap;
}

/* 金额右对齐，计价标记跟在金额右侧；金额过长时省略，标记不被挤掉。 */
.logs-cost-cell {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
  min-width: 0;
}

.logs-cell-cost {
  min-width: 0;
  overflow: hidden;
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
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

.logs-pricing-badge {
  flex-shrink: 0;
  height: 18px;
  padding: 0 6px;
  border: 0;
  border-radius: 5px;
  font-family: inherit;
  font-size: 10px;
  font-weight: 500;
  line-height: 18px;
  white-space: nowrap;
  cursor: pointer;
}

.logs-pricing-badge--none {
  background: var(--cs-warning-tint);
  color: var(--cs-warning);
}

.logs-pricing-badge--estimated {
  background: var(--cs-info-tint);
  color: var(--cs-info-text);
}

.logs-pricing-badge--custom {
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
}

.logs-pricing-badge:hover {
  filter: brightness(0.96);
}
</style>
