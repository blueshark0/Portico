<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { TriangleAlert } from 'lucide-vue-next'
import BaseModal from '../common/BaseModal.vue'
import RatioMetricRow from './RatioMetricRow.vue'
import CounterMetricRow from './CounterMetricRow.vue'
import type { AccountUsageStatus } from './useAccountUsage'
import type { AccountUsageSnapshot } from '../../services/accountUsage'
import { accountUsageErrorMessage, formatAccountUsageTime } from './accountUsageFormat'

const props = defineProps<{
  open: boolean
  providerName: string
  status: AccountUsageStatus
  snapshot: AccountUsageSnapshot | null
  errorCode: string
  now: number
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'refresh'): void
}>()

const { t } = useI18n()
const pending = computed(() => props.status === 'loading' || props.status === 'refreshing')
const hasMetrics = computed(() => Boolean(
  props.snapshot && props.snapshot.ratios.length + props.snapshot.counters.length > 0,
))
const errorMessage = computed(() => accountUsageErrorMessage(props.errorCode, t))
const headerMeta = computed(() => {
  if (props.status === 'loading') return t('accountUsage.loadingHeader')
  if (props.status === 'refreshing') return t('accountUsage.refreshingHeader')
  if (props.status === 'error' && !props.snapshot) return t('accountUsage.firstErrorMeta')
  if (props.snapshot) {
    return t('accountUsage.sourceUpdated', {
      source: t('accountUsage.officialSource'),
      time: formatAccountUsageTime(props.snapshot.fetchedAt),
    })
  }
  return t('accountUsage.officialSource')
})
const footerNote = computed(() => {
  if (props.status === 'loading') return t('accountUsage.loadingFooter')
  if (props.status === 'refreshing') return t('accountUsage.refreshingFooter')
  return t('accountUsage.manualOnly')
})
const refreshLabel = computed(() => {
  if (props.status === 'loading') return t('accountUsage.querying')
  if (props.status === 'refreshing') return t('accountUsage.refreshing')
  if (props.status === 'error') return t('accountUsage.retry')
  return t('accountUsage.refresh')
})
</script>

<template>
  <BaseModal
    :open="open"
    :title="t('accountUsage.title')"
    :width="560"
    :divided="false"
    body-class="account-usage-modal-body"
    modal-class="account-usage-modal"
    @close="emit('close')"
  >
    <template #header>
      <div class="account-usage-dialog-header">
        <div class="account-usage-dialog-title-row">
          <h2>{{ t('accountUsage.title') }}</h2>
          <span>{{ t('accountUsage.providerBadge', { provider: providerName }) }}</span>
        </div>
        <p>{{ headerMeta }}</p>
      </div>
    </template>

    <div class="account-usage-dialog-content" :aria-busy="pending">
      <div
        v-if="status === 'error'"
        class="account-usage-notice is-warning"
        :class="{ 'is-danger': !snapshot }"
        role="alert"
      >
        <TriangleAlert :size="13" :stroke-width="2" aria-hidden="true" />
        <span>{{ snapshot ? t('accountUsage.staleError') : errorMessage }}</span>
      </div>

      <div v-if="status === 'loading'" class="account-usage-skeleton" aria-hidden="true">
        <div v-for="index in 3" :key="index" class="account-usage-skeleton-row">
          <span class="skeleton-label" />
          <span class="skeleton-meter" />
          <span class="skeleton-meta" />
        </div>
      </div>

      <template v-else-if="snapshot">
        <div
          v-if="hasMetrics"
          class="account-usage-metrics"
          :class="{ 'is-refreshing': status === 'refreshing' }"
        >
          <RatioMetricRow
            v-for="metric in snapshot.ratios"
            :key="metric.id"
            :metric="metric"
            :now="now"
          />
          <CounterMetricRow
            v-for="(metric, index) in snapshot.counters"
            :key="`${metric.id}:${index}`"
            :metric="metric"
            :now="now"
          />
        </div>
        <div v-else-if="status !== 'error'" class="account-usage-notice is-info" role="status">
          <span>{{ t('accountUsage.empty') }}</span>
        </div>
      </template>
    </div>

    <template #footer>
      <div class="account-usage-dialog-footer">
        <p>{{ footerNote }}</p>
        <div class="account-usage-dialog-actions">
          <button type="button" class="cs-btn" data-autofocus @click="emit('close')">
            {{ t('accountUsage.close') }}
          </button>
          <button
            type="button"
            class="cs-btn cs-btn--primary"
            :disabled="pending"
            @click="emit('refresh')"
          >
            {{ refreshLabel }}
          </button>
        </div>
      </div>
    </template>
  </BaseModal>
</template>

<style scoped>
.account-usage-dialog-header {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.account-usage-dialog-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.account-usage-dialog-title-row h2,
.account-usage-dialog-header p {
  margin: 0;
}

.account-usage-dialog-title-row h2 {
  flex-shrink: 0;
  color: var(--cs-text);
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
}

.account-usage-dialog-title-row > span {
  overflow: hidden;
  border-radius: var(--cs-r-pill);
  padding: 3px 6px;
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
  font-size: 10px;
  line-height: 15px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.account-usage-dialog-header p {
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 15px;
}

.account-usage-dialog-content,
.account-usage-metrics {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}

.account-usage-metrics.is-refreshing {
  opacity: 0.45;
}

.account-usage-notice {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 30px;
  border-radius: var(--cs-r-pill);
  padding: 7px 9px;
  font-size: 10px;
  line-height: 15px;
}

.account-usage-notice.is-warning {
  background: var(--cs-warning-tint);
  color: var(--cs-warning);
}

.account-usage-notice.is-danger {
  background: var(--cs-danger-tint);
  color: var(--cs-danger);
}

.account-usage-notice.is-info {
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
}

.account-usage-skeleton,
.account-usage-skeleton-row {
  display: flex;
  flex-direction: column;
}

.account-usage-skeleton {
  gap: 14px;
}

.account-usage-skeleton-row {
  gap: 6px;
}

.account-usage-skeleton-row span {
  display: block;
  border-radius: var(--cs-r-pill);
  background: var(--cs-field);
}

.skeleton-label {
  width: 120px;
  height: 12px;
}

.account-usage-skeleton-row:nth-child(2) .skeleton-label {
  width: 144px;
}

.account-usage-skeleton-row:nth-child(3) .skeleton-label {
  width: 168px;
}

.skeleton-meter {
  width: 100%;
  height: 6px;
  background: var(--cs-brand-tint) !important;
}

.skeleton-meta {
  width: 210px;
  height: 10px;
}

.account-usage-dialog-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  width: 100%;
}

.account-usage-dialog-footer > p {
  margin: 0;
  color: var(--cs-text-secondary);
  font-size: 10px;
  line-height: 15px;
}

.account-usage-dialog-actions {
  display: flex;
  flex-shrink: 0;
  gap: 9px;
}

:global(.account-usage-modal .account-usage-modal-body) {
  padding-top: 0;
  padding-bottom: 0;
}

:global(.account-usage-modal .cs-modal-head) {
  padding: 24px 32px 18px;
}

:global(.account-usage-modal .cs-modal-body) {
  padding-right: 32px;
  padding-left: 32px;
}

:global(.account-usage-modal .cs-modal-foot) {
  padding: 18px 32px 24px;
}

@media (max-width: 620px) {
  .account-usage-dialog-footer {
    align-items: flex-start;
    flex-direction: column;
  }

  .account-usage-dialog-actions {
    align-self: flex-end;
  }
}

@media (prefers-reduced-motion: reduce) {
  .account-usage-metrics {
    transition: none;
  }
}
</style>
