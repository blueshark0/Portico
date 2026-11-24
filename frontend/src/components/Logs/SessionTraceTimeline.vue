<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight } from 'lucide-vue-next'
import { formatLocalDateTime } from '../../utils/dateTime'
import { formatUsdPrecise } from '../../utils/currency'
import type { RequestLog } from '../../services/logs'
import type { SessionTraceStatus } from './useSessionTrace'

// 请求时间线：状态筛选与逐请求列表。选中项和筛选值由页面持有，这里通过 v-model 回写。
const props = defineProps<{
  logs: RequestLog[]
  scopedCount: number
  subtitle: string
  selectedId: number
  status: SessionTraceStatus
}>()
const emit = defineEmits<{
  (event: 'update:selectedId', id: number): void
  (event: 'update:status', status: SessionTraceStatus): void
}>()

const { t } = useI18n()

const statusFilter = computed({
  get: () => props.status,
  set: (value: SessionTraceStatus) => emit('update:status', value),
})
const selectedRequestId = computed({
  get: () => props.selectedId,
  set: (value: number) => emit('update:selectedId', value),
})

const timelineTime = (value: string) => formatLocalDateTime(value).slice(5).replace('-', '/')
const duration = (value: number) => value > 0 ? `${value >= 10 ? value.toFixed(1) : value.toFixed(2)} s` : '—'
const statusOptions = computed(() => [
  { value: 'all', label: t('sessionTrace.filters.all') },
  { value: 'success', label: t('sessionTrace.filters.success') },
  { value: 'failed', label: t('sessionTrace.filters.failed') },
])
</script>

<template>
  <section class="cs-card trace-timeline" aria-labelledby="trace-timeline-title">
    <div class="trace-timeline-head">
      <div>
        <h2 id="trace-timeline-title">{{ t('sessionTrace.timeline.title') }}</h2>
        <p>{{ subtitle }}</p>
      </div>
      <select v-model="statusFilter" class="cs-select trace-status-filter" :aria-label="t('sessionTrace.filters.label')">
        <option v-for="option in statusOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
      </select>
    </div>
    <div class="trace-table-head trace-timeline-row">
      <span>{{ t('sessionTrace.columns.time') }}</span>
      <span>{{ t('sessionTrace.columns.model') }}</span>
      <span>{{ t('sessionTrace.columns.status') }}</span>
      <span>{{ t('sessionTrace.columns.ttft') }}</span>
      <span>{{ t('sessionTrace.columns.duration') }}</span>
      <span>{{ t('sessionTrace.columns.cost') }}</span>
      <span />
    </div>
    <div class="trace-request-list">
      <button
        v-for="log in logs"
        :key="log.id"
        type="button"
        class="trace-timeline-row trace-request-row"
        :class="{ active: selectedRequestId === log.id }"
        @click="selectedRequestId = log.id"
      >
        <span class="trace-time cs-mono" :class="{ 'trace-time--failure': log.http_code >= 400 }">
          <span class="trace-timeline-dot" />
          {{ timelineTime(log.created_at) }}
        </span>
        <span class="trace-model" :title="log.model">{{ log.model || '—' }}</span>
        <span><span class="cs-pill trace-status" :class="log.http_code >= 200 && log.http_code < 300 ? 'cs-pill--success' : 'cs-pill--danger'">{{ log.http_code }}</span></span>
        <span class="cs-mono trace-ttft">{{ duration(log.ttft_sec) }}</span>
        <span class="cs-mono">{{ duration(log.duration_sec) }}</span>
        <span class="cs-mono trace-request-cost">{{ log.has_pricing ? formatUsdPrecise(log.total_cost) : '—' }}</span>
        <ChevronRight v-if="selectedRequestId === log.id" :size="17" :stroke-width="2" class="trace-row-chevron" />
        <span v-else />
      </button>
      <div v-if="logs.length === 0" class="cs-empty">{{ t('sessionTrace.timeline.empty') }}</div>
    </div>
    <p class="trace-timeline-footer">{{ t('sessionTrace.timeline.footer', { filtered: logs.length, total: scopedCount }) }}</p>
  </section>
</template>

<style scoped>
.trace-timeline {
  display: flex;
  flex-direction: column;
  height: 398px;
  overflow: hidden;
  border-radius: 12px;
}

.trace-timeline-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-shrink: 0;
  gap: 12px;
  height: 44px;
  margin: 14px 17px 0;
}

.trace-timeline-head h2 {
  margin: 0;
  color: var(--cs-text);
  font-size: 15px;
  line-height: 18px;
}

.trace-timeline-head p {
  margin: 6px 0 0;
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.trace-status-filter {
  width: 189px;
  min-height: 28px;
  height: 28px;
  padding-top: 4px;
  padding-bottom: 4px;
  font-size: 10px;
}

.trace-timeline-row {
  display: grid;
  grid-template-columns: 136px 105px 82px 96px 118px 126px 18px;
  column-gap: 12px;
  align-items: center;
  min-width: 781px;
  padding: 0 8px 0 20px;
  font-size: 10px;
}

.trace-table-head {
  flex-shrink: 0;
  height: 46px;
  margin: 0 17px;
  border-bottom: 1px solid var(--cs-border);
  color: var(--cs-text-secondary);
  font-weight: 500;
}

.trace-table-head span:first-child {
  padding-left: 9px;
}

.trace-request-list {
  flex: 1;
  min-height: 0;
  margin: 9px 13px 0;
  overflow: auto;
}

.trace-request-row {
  width: 100%;
  height: 34px;
  margin-bottom: 5px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: var(--cs-surface);
  color: var(--cs-text);
  font-family: var(--cs-font);
  text-align: left;
  cursor: pointer;
}

.trace-request-row:nth-child(odd):not(.active) {
  background: var(--cs-field);
}

.trace-request-row.active {
  border-color: var(--cs-brand-tint-border);
  background: var(--cs-brand-tint);
}

.trace-time {
  position: relative;
  white-space: nowrap;
}

.trace-timeline-dot {
  position: absolute;
  left: -12px;
  top: 50%;
  width: 8px;
  height: 8px;
  margin-top: -4px;
  border-radius: 4px;
  background: var(--cs-success);
}

.trace-request-row.active .trace-timeline-dot {
  background: var(--cs-brand);
}

.trace-time--failure .trace-timeline-dot {
  background: var(--cs-danger);
}

.trace-request-row.active .trace-time,
.trace-request-row.active .trace-request-cost {
  color: var(--cs-brand);
  font-weight: 500;
}

.trace-model {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.trace-status {
  width: 52px;
  height: 23px;
  padding: 0;
  border-radius: 6px;
}

.trace-ttft {
  color: var(--cs-text-secondary);
}

.trace-request-cost {
  font-variant-numeric: tabular-nums;
}

.trace-row-chevron {
  color: var(--cs-brand);
}

.trace-timeline-footer {
  display: flex;
  align-items: center;
  flex-shrink: 0;
  height: 43px;
  margin: 0 17px;
  color: var(--cs-text-secondary);
  font-size: 10px;
}
</style>
