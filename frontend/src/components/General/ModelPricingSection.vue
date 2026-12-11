<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import ModelPriceDialog from '../Pricing/ModelPriceDialog.vue'
import { CACHE_READ_FACTOR, CACHE_WRITE_FACTOR, roundPrice } from '../Pricing/modelPriceForm'
import { findCustomPrice, type CustomPrice, type PricingAttentionModel } from '../../services/pricing'
import { formatLocalDateTime } from '../../utils/dateTime'
import { useModelPricing } from './useModelPricing'

// 设置页「模型价格」：价格表来源与手动更新、自定义价格、近 30 天待补价的模型。
// 价格变化只影响之后写入的请求。
const { t } = useI18n()
const route = useRoute()
const {
  info,
  customPrices,
  attention,
  refreshing,
  deleting,
  confirmingDelete,
  load,
  refreshTable,
  removeCustomPrice,
} = useModelPricing(t)

const sectionRef = ref<HTMLElement | null>(null)

const downloaded = computed(() => info.value?.downloaded ?? null)
const stale = computed(() => Boolean(downloaded.value?.stale))

const sourceLabel = (url: string) => {
  if (url.includes('jsdelivr')) return 'jsDelivr'
  if (url.includes('github')) return 'GitHub'
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

const tableText = computed(() => {
  const data = info.value
  if (!data) return '—'
  const builtin = data.builtin_entries.toLocaleString()
  const table = data.downloaded
  if (!table) return t('modelPricing.section.builtin', { count: builtin })
  if (table.stale) return t('modelPricing.section.staleInfo', { count: builtin })
  return t('modelPricing.section.downloaded', {
    source: sourceLabel(table.source_url),
    time: formatLocalDateTime(table.fetched_at) || table.fetched_at,
    count: table.entries.toLocaleString(),
  })
})

const overrideHint = computed(() =>
  info.value && info.value.override_entries > 0
    ? t('modelPricing.section.override', { count: info.value.override_entries.toLocaleString() })
    : '',
)

const refreshLabel = computed(() => {
  if (refreshing.value) return t('modelPricing.section.refreshing')
  return stale.value ? t('modelPricing.section.refreshAgain') : t('modelPricing.section.refresh')
})

const money = (value: number) => `$${roundPrice(value)}`
const isZeroPlan = (price: CustomPrice) =>
  price.input_per_mtok === 0 && price.output_per_mtok === 0 && price.cache_read_per_mtok === 0 && price.cache_write_per_mtok === 0
const priceText = (price: CustomPrice) =>
  t('modelPricing.section.customPrices', {
    input: roundPrice(price.input_per_mtok),
    output: roundPrice(price.output_per_mtok),
    cacheRead: price.cache_read_per_mtok === null
      ? t('modelPricing.section.derived', { factor: CACHE_READ_FACTOR })
      : money(price.cache_read_per_mtok),
    cacheWrite: price.cache_write_per_mtok === null
      ? t('modelPricing.section.derived', { factor: CACHE_WRITE_FACTOR })
      : money(price.cache_write_per_mtok),
  })
const updatedAt = (price: CustomPrice) =>
  price.updated_at ? t('modelPricing.section.updatedAt', { time: formatLocalDateTime(price.updated_at) || price.updated_at }) : ''

// 这些记录写入时未定价或估算；现在的新请求已有价格（设了自定义价或价格表已收录）时提示已生效。
const hasPriceNow = (item: PricingAttentionModel) => item.current_kind === 'custom' || (item.current_kind !== 'none' && item.current_kind !== item.kind)
const attentionMeta = (item: PricingAttentionModel) =>
  t('modelPricing.section.requests', {
    count: item.requests.toLocaleString(),
    time: formatLocalDateTime(item.last_seen) || item.last_seen,
  })

const dialog = reactive({ open: false, model: '', status: '', editable: false, price: null as CustomPrice | null })
const openDialog = (model = '', status = '') => {
  const price = model ? findCustomPrice(customPrices.value, model) ?? null : null
  dialog.model = model
  dialog.status = status
  dialog.price = price
  dialog.editable = !model
  dialog.open = true
}
const onChanged = () => {
  dialog.open = false
  void load()
}

onMounted(async () => {
  await load()
  // 从用量总览的「设置价格」跳转过来时定位到本分组。
  if (route?.hash === '#model-pricing') sectionRef.value?.scrollIntoView({ block: 'start' })
})
</script>

<template>
  <section id="model-pricing" ref="sectionRef" class="settings-group mp">
    <h2 class="cs-card-title">{{ t('modelPricing.section.title') }}</h2>
    <p class="mp-sub">{{ t('modelPricing.section.subtitle') }}</p>

    <div class="mp-table" :class="{ 'mp-table--stale': stale }">
      <div class="mp-table-info">
        <span class="mp-label">{{ t('modelPricing.section.table') }}</span>
        <span class="mp-table-text">
          <span v-if="stale" class="cs-pill cs-pill--warning mp-pill">{{ t('modelPricing.section.stale') }}</span>
          <span>{{ tableText }}</span>
        </span>
        <span v-if="overrideHint" class="mp-hint">{{ overrideHint }}</span>
      </div>
      <button
        type="button"
        class="cs-btn mp-refresh"
        :class="{ 'cs-btn--primary': stale }"
        :disabled="refreshing"
        :aria-busy="refreshing"
        @click="refreshTable"
      >
        {{ refreshLabel }}
      </button>
    </div>

    <div class="mp-block">
      <div class="mp-block-head">
        <h3>{{ t('modelPricing.section.customTitle') }}</h3>
        <button type="button" class="mp-link" @click="openDialog()">{{ t('modelPricing.section.add') }}</button>
      </div>
      <p v-if="customPrices.length === 0" class="mp-empty">{{ t('modelPricing.section.customEmpty') }}</p>
      <ul v-else class="mp-list">
        <li v-for="price in customPrices" :key="price.model" class="mp-row">
          <span class="mp-model cs-mono" :title="price.model">{{ price.model }}</span>
          <span class="mp-detail">
            <span v-if="isZeroPlan(price)" class="cs-pill cs-pill--brand mp-pill">{{ t('modelPricing.section.zeroPlan') }}</span>
            <span v-else>{{ priceText(price) }}</span>
          </span>
          <span class="mp-meta">{{ updatedAt(price) }}</span>
          <span class="mp-actions">
            <button type="button" class="mp-link" @click="openDialog(price.model, 'custom')">{{ t('modelPricing.section.edit') }}</button>
            <button
              type="button"
              class="mp-link mp-link--danger"
              :disabled="deleting === price.model"
              @click="removeCustomPrice(price.model)"
            >
              {{ confirmingDelete === price.model ? t('modelPricing.section.confirmDelete') : t('modelPricing.section.delete') }}
            </button>
          </span>
        </li>
      </ul>
    </div>

    <div class="mp-block">
      <div class="mp-block-head">
        <h3>{{ t('modelPricing.section.attentionTitle') }}</h3>
        <span class="mp-hint">{{ t('modelPricing.section.attentionHint') }}</span>
      </div>
      <p v-if="attention.length === 0" class="mp-empty">{{ t('modelPricing.section.attentionEmpty') }}</p>
      <ul v-else class="mp-list">
        <li v-for="item in attention" :key="`${item.model}|${item.kind}`" class="mp-row">
          <span class="mp-model cs-mono" :title="item.model">{{ item.model }}</span>
          <span class="mp-detail">
            <span v-if="hasPriceNow(item)" class="cs-pill cs-pill--success mp-pill">{{ t('modelPricing.section.hasPrice') }}</span>
            <template v-else-if="item.kind === 'estimated'">
              <span class="cs-pill mp-pill mp-pill--info">{{ t('modelPricing.badge.estimated') }}</span>
              <span class="mp-hint">{{ t('modelPricing.section.estimatedFrom', { key: item.pricing_key }) }}</span>
            </template>
            <span v-else class="cs-pill cs-pill--warning mp-pill">{{ t('modelPricing.badge.none') }}</span>
          </span>
          <span class="mp-meta">{{ attentionMeta(item) }}</span>
          <span class="mp-actions">
            <button type="button" class="mp-link" @click="openDialog(item.model, item.current_kind === 'custom' ? 'custom' : item.kind)">
              {{ item.current_kind === 'custom' ? t('modelPricing.section.edit') : t('modelPricing.section.setPrice') }}
            </button>
          </span>
        </li>
      </ul>
    </div>

    <ModelPriceDialog
      :open="dialog.open"
      :model="dialog.model"
      :status="dialog.status"
      :price="dialog.price"
      :editable-model="dialog.editable"
      @close="dialog.open = false"
      @saved="onChanged"
      @deleted="onChanged"
    />
  </section>
</template>

<style scoped>
.mp {
  display: flex;
  flex-direction: column;
  gap: 14px;
  scroll-margin-top: 16px;
}

.mp-sub {
  margin: -8px 0 0;
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.mp-table {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 10px 14px;
  border-radius: 9px;
  background: var(--cs-field);
}

.mp-table-info {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.mp-label {
  font-size: 11px;
  font-weight: 500;
  color: var(--cs-text-secondary);
}

.mp-table-text {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11px;
  color: var(--cs-text);
}

.mp-refresh {
  flex-shrink: 0;
}

.mp-block {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding-top: 12px;
  border-top: 1px solid var(--cs-border);
}

.mp-block-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.mp-block-head h3 {
  margin: 0;
  font-size: 12px;
  font-weight: 500;
  color: var(--cs-text);
}

.mp-hint,
.mp-empty,
.mp-meta {
  margin: 0;
  font-size: 10px;
  color: var(--cs-text-secondary);
}

.mp-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.mp-row {
  display: grid;
  /* 每行各自是一个 grid：操作列固定宽度，各行的列才能对齐。 */
  grid-template-columns: minmax(140px, 1.1fr) minmax(0, 1.8fr) minmax(120px, 1fr) 96px;
  align-items: center;
  gap: 12px;
  min-height: 34px;
  padding: 0 12px;
  border-radius: 8px;
  font-size: 11px;
}

.mp-row:hover {
  background: var(--cs-row-hover);
}

.mp-model {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mp-detail {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  color: var(--cs-text-secondary);
}

.mp-pill {
  height: 20px;
  padding: 0 7px;
}

.mp-pill--info {
  background: var(--cs-info-tint);
  color: var(--cs-info-text);
}

.mp-actions {
  display: flex;
  gap: 14px;
  justify-content: flex-end;
}

.mp-link {
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--cs-brand);
  font-family: inherit;
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
}

.mp-link--danger {
  color: var(--cs-danger);
}

.mp-link:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
