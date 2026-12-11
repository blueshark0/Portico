<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { providerTabs } from '../../constants/platforms'
import type { LogCostTier, RequestLog } from '../../services/logs'
import { fetchCustomPrices, findCustomPrice, type CustomPrice } from '../../services/pricing'
import ModelPriceDialog from '../Pricing/ModelPriceDialog.vue'
import RequestLogSummary from './RequestLogSummary.vue'
import RequestLogTable from './RequestLogTable.vue'
import { pricingBadgeKind } from './pricingBadge'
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

// 选项按供应商标识区分：不同平台的同名供应商、改名前后的同一供应商都不会混淆。
const providerSelectOptions = computed(() =>
  providerOptions.value.map((option) => {
    const name = option.removed ? t('logsPage.filters.providerRemoved', { name: option.name }) : option.name
    const platformLabel = providerTabs.find((tab) => tab.id === option.platform)?.label ?? option.platform
    return { value: option.provider_id, label: filters.platform ? name : `${name} · ${platformLabel}` }
  }),
)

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

const pageStart = computed(() => totalLogs.value === 0 ? 0 : (page.value - 1) * pageSize.value + 1)
const pageEnd = computed(() => totalLogs.value === 0 ? 0 : Math.min(totalLogs.value, pageStart.value + pagedLogs.value.length - 1))

// 计价标记点开「设置模型价格」。价格只影响之后的新请求，已加载的日志不需要刷新。
const customPrices = ref<CustomPrice[]>([])
const customPriceModels = computed(() => new Set(customPrices.value.map((price) => price.model.trim().toLowerCase())))
const loadCustomPrices = async () => {
  try {
    customPrices.value = await fetchCustomPrices()
  } catch (error) {
    console.error(error)
  }
}
onMounted(() => void loadCustomPrices())

const priceDialog = reactive({ open: false, model: '', status: '', price: null as CustomPrice | null })
const openPriceDialog = (log: RequestLog) => {
  priceDialog.model = log.model
  priceDialog.status = pricingBadgeKind(log) ?? ''
  priceDialog.price = findCustomPrice(customPrices.value, log.model) ?? null
  priceDialog.open = true
}
const onPriceChanged = () => {
  priceDialog.open = false
  void loadCustomPrices()
}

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
          <select v-model="filters.providerId" class="cs-select" :aria-label="t('logsPage.filters.provider')" @change="applyFilters">
            <option value="">{{ t('logsPage.filters.allProviders') }}</option>
            <option v-for="option in providerSelectOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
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

      <RequestLogSummary :stats="summaryStats" :loading="loading" />

      <RequestLogTable
        :logs="pagedLogs"
        :loading="loading"
        :custom-price-models="customPriceModels"
        @trace="traceSession"
        @set-price="openPriceDialog"
      />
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
    <ModelPriceDialog
      :open="priceDialog.open"
      :model="priceDialog.model"
      :status="priceDialog.status"
      :price="priceDialog.price"
      @close="priceDialog.open = false"
      @saved="onPriceChanged"
      @deleted="onPriceChanged"
    />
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
