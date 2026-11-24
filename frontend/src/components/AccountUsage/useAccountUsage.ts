import {
  computed,
  onBeforeUnmount,
  ref,
  toValue,
  watch,
  type MaybeRefOrGetter,
} from 'vue'
import type { DirectoryEntry } from '../Providers/useProviderDirectory'
import { activeProviderAPIKey } from '../Providers/providerAPIKeys'
import {
  queryAccountUsage,
  supportsAccountUsage,
  type AccountUsageQuery,
  type AccountUsageRatioMetric,
  type AccountUsageCounterMetric,
  type AccountUsageSnapshot,
} from '../../services/accountUsage'

export type AccountUsageStatus =
  | 'idle'
  | 'loading'
  | 'refreshing'
  | 'success'
  | 'empty'
  | 'error'
  | 'no-key'

export const useAccountUsage = (
  entrySource: MaybeRefOrGetter<DirectoryEntry>,
  queryFn: AccountUsageQuery = queryAccountUsage,
) => {
  const entry = computed(() => toValue(entrySource))
  const activeKey = computed(() => activeProviderAPIKey(entry.value.provider))
  const identity = computed(() => JSON.stringify([
    entry.value.platform,
    entry.value.provider.id,
    entry.value.provider.apiUrl,
    activeKey.value?.id ?? '',
    activeKey.value?.value ?? '',
    entry.value.provider.archived ?? false,
  ]))
  const supported = computed(() => supportsAccountUsage(entry.value.provider))
  const hasKey = computed(() => Boolean(activeKey.value?.value?.trim()))

  const snapshot = ref<AccountUsageSnapshot | null>(null)
  const errorCode = ref('')
  const dialogOpen = ref(false)
  const pending = ref(false)
  let generation = 0
  let disposed = false

  const status = computed<AccountUsageStatus>(() => {
    if (!hasKey.value) return 'no-key'
    if (pending.value) return snapshot.value ? 'refreshing' : 'loading'
    if (errorCode.value) return 'error'
    if (!snapshot.value) return 'idle'
    return snapshot.value.ratios.length + snapshot.value.counters.length > 0 ? 'success' : 'empty'
  })

  const summaryMetric = computed<
    | { kind: 'ratio'; metric: AccountUsageRatioMetric }
    | { kind: 'counter'; metric: AccountUsageCounterMetric }
    | null
  >(() => {
    const current = snapshot.value
    if (!current) return null
    const summaryID = current.summaryMetricId
    const ratio = current.ratios.find((metric) => metric.id === summaryID) ?? current.ratios[0]
    if (ratio) return { kind: 'ratio', metric: ratio }
    const counter = current.counters.find((metric) => metric.id === summaryID) ?? current.counters[0]
    return counter ? { kind: 'counter', metric: counter } : null
  })

  const reset = () => {
    generation += 1
    snapshot.value = null
    errorCode.value = ''
    dialogOpen.value = false
    pending.value = false
  }

  watch(identity, reset, { flush: 'sync' })
  onBeforeUnmount(() => {
    disposed = true
    generation += 1
  })

  const query = async () => {
    if (pending.value || disposed || !supported.value || !hasKey.value) return
    const requestGeneration = ++generation
    const requestIdentity = identity.value
    pending.value = true
    errorCode.value = ''
    dialogOpen.value = true
    const isCurrent = () => !disposed &&
      requestGeneration === generation &&
      requestIdentity === identity.value

    try {
      const result = await queryFn(entry.value.platform, entry.value.provider.id)
      if (!isCurrent()) return
      if (result?.snapshot) {
        snapshot.value = {
          ...result.snapshot,
          ratios: Array.isArray(result.snapshot.ratios) ? result.snapshot.ratios : [],
          counters: Array.isArray(result.snapshot.counters) ? result.snapshot.counters : [],
        }
        errorCode.value = ''
      } else {
        errorCode.value = result?.errorCode || 'query_failed'
      }
    } catch {
      if (isCurrent()) errorCode.value = 'network'
    } finally {
      if (isCurrent()) pending.value = false
    }
  }

  const openDetails = () => {
    if (pending.value || !hasKey.value) return
    if (snapshot.value || errorCode.value) dialogOpen.value = true
  }

  const entryAction = () => {
    if (status.value === 'idle') return query()
    if (status.value === 'success' || status.value === 'empty' || status.value === 'error') {
      openDetails()
    }
  }

  const closeDialog = () => {
    dialogOpen.value = false
  }

  return {
    supported,
    hasKey,
    status,
    snapshot,
    errorCode,
    dialogOpen,
    pending,
    summaryMetric,
    query,
    openDetails,
    entryAction,
    closeDialog,
  }
}
