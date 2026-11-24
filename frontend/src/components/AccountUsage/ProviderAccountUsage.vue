<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DirectoryEntry } from '../Providers/useProviderDirectory'
import AccountUsageEntry from './AccountUsageEntry.vue'
import AccountUsageDialog from './AccountUsageDialog.vue'
import { useAccountUsage } from './useAccountUsage'
import {
  accountUsageSummaryLabel,
  clampUsedRatio,
  formatAccountUsageTime,
  formatUsageCount,
  formatUsagePercent,
} from './accountUsageFormat'
import type { AccountUsageCounterMetric } from '../../services/accountUsage'

const props = defineProps<{ entry: DirectoryEntry }>()
const { t, locale } = useI18n()
const usage = useAccountUsage(() => props.entry)
const now = ref(Date.now())
let clockTimer: number | undefined

onMounted(() => {
  clockTimer = window.setInterval(() => {
    now.value = Date.now()
  }, 60_000)
})
onBeforeUnmount(() => {
  if (clockTimer !== undefined) window.clearInterval(clockTimer)
})

const withUpdatedTime = (summary: string, fetchedAt: string) =>
  t('accountUsage.summaryUpdated', { summary, time: formatAccountUsageTime(fetchedAt) })

const summary = computed(() => {
  const current = usage.snapshot.value
  switch (usage.status.value) {
    case 'no-key':
      return t('accountUsage.noKey')
    case 'loading':
      return t('accountUsage.loadingSummary')
    case 'refreshing':
      return t('accountUsage.refreshingHeader')
    case 'error':
      return current
        ? t('accountUsage.staleSummary', { time: formatAccountUsageTime(current.fetchedAt) })
        : t('accountUsage.queryFailed')
    case 'empty':
      return current ? withUpdatedTime(t('accountUsage.empty'), current.fetchedAt) : t('accountUsage.empty')
    case 'success': {
      const selected = usage.summaryMetric.value
      if (!selected || !current) return t('accountUsage.empty')
      if (selected.kind === 'ratio') {
        const remaining = formatUsagePercent(1 - clampUsedRatio(selected.metric.usedRatio), locale.value)
        return withUpdatedTime(t('accountUsage.summaryRatio', {
          label: accountUsageSummaryLabel(selected.metric, locale.value, t),
          value: remaining,
        }), current.fetchedAt)
      }
      const counter = selected.metric as AccountUsageCounterMetric
      return withUpdatedTime(t('accountUsage.summaryCounter', {
        label: accountUsageSummaryLabel(counter, locale.value, t),
        remaining: formatUsageCount(counter.remaining, locale.value),
        limit: formatUsageCount(counter.limit, locale.value),
      }), current.fetchedAt)
    }
    default:
      return t('accountUsage.idleSummary', { provider: props.entry.provider.name })
  }
})
</script>

<template>
  <template v-if="usage.supported.value">
    <AccountUsageEntry
      :status="usage.status.value"
      :summary="summary"
      @action="usage.entryAction"
    />
    <AccountUsageDialog
      :open="usage.dialogOpen.value"
      :provider-name="entry.provider.name"
      :status="usage.status.value"
      :snapshot="usage.snapshot.value"
      :error-code="usage.errorCode.value"
      :now="now"
      @close="usage.closeDialog"
      @refresh="usage.query"
    />
  </template>
</template>
