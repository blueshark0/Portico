import { ref } from 'vue'
import {
  deleteCustomPrice,
  fetchCustomPrices,
  fetchPricingAttentionModels,
  fetchPricingInfo,
  refreshPricingTable,
  type CustomPrice,
  type PricingAttentionModel,
  type PricingRefreshResult,
  type PricingTableInfo,
} from '../../services/pricing'
import type { TranslateFn } from '../../types/i18n'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'

const REFRESH_ERROR_CODES = new Set(['in_progress', 'network', 'timeout', 'http_status', 'too_large', 'invalid', 'proxy', 'write_failed'])

// 更新失败按原因代码给出提示；detail 是后端附带的技术细节（HTTP 状态、代理错误等）。
export const refreshErrorMessage = (t: TranslateFn, result: Pick<PricingRefreshResult, 'code' | 'message'>) => {
  const code = REFRESH_ERROR_CODES.has(result.code) ? result.code : 'unknown'
  return t(`modelPricing.refreshErrors.${code}`, { detail: result.message || '—' })
}

// 设置页「模型价格」分组的状态：价格表来源、自定义价格、近 30 天待补价的模型。
export const useModelPricing = (t: TranslateFn) => {
  const info = ref<PricingTableInfo | null>(null)
  const customPrices = ref<CustomPrice[]>([])
  const attention = ref<PricingAttentionModel[]>([])
  const loading = ref(false)
  const refreshing = ref(false)
  const deleting = ref('')
  const confirmingDelete = ref('')

  const load = async () => {
    loading.value = true
    try {
      const [nextInfo, nextPrices, nextAttention] = await Promise.all([
        fetchPricingInfo(),
        fetchCustomPrices(),
        fetchPricingAttentionModels(),
      ])
      info.value = nextInfo
      customPrices.value = nextPrices
      attention.value = nextAttention
    } catch (error) {
      console.error(error)
      showToast(getErrorMessage(error, t('modelPricing.toast.loadFailed')), 'error')
    } finally {
      loading.value = false
    }
  }

  const refreshTable = async () => {
    if (refreshing.value) return
    refreshing.value = true
    try {
      const result = await refreshPricingTable()
      info.value = result.info
      if (result.ok) {
        showToast(t('modelPricing.toast.refreshed', { count: (result.info.downloaded?.entries ?? 0).toLocaleString() }))
      } else {
        showToast(refreshErrorMessage(t, result), 'error')
      }
    } catch (error) {
      console.error(error)
      showToast(getErrorMessage(error, t('modelPricing.refreshErrors.unknown')), 'error')
    } finally {
      refreshing.value = false
    }
  }

  // 删除要点两次：第一次只把「删除」变成「确认删除？」。
  const removeCustomPrice = async (model: string) => {
    if (deleting.value) return
    if (confirmingDelete.value !== model) {
      confirmingDelete.value = model
      return
    }
    deleting.value = model
    try {
      await deleteCustomPrice(model)
      showToast(t('modelPricing.toast.deleted', { model }))
      confirmingDelete.value = ''
      await load()
    } catch (error) {
      showToast(getErrorMessage(error, t('modelPricing.toast.deleteFailed')), 'error')
    } finally {
      deleting.value = ''
    }
  }

  return { info, customPrices, attention, loading, refreshing, deleting, confirmingDelete, load, refreshTable, removeCustomPrice }
}
