import {
  DeleteCustomPrice,
  GetPricingInfo,
  ListCustomPrices,
  ListPricingAttentionModels,
  RefreshPricingTable,
  SaveCustomPrice,
  SearchPricingModels,
} from '../../bindings/portico/internal/interfaces/wails/pricingfacade'
import type {
  CustomPrice,
  DownloadedPricingTable,
  PricingAttentionModel,
  PricingCandidate,
  PricingRefreshResult,
  PricingTableInfo,
} from '../../bindings/portico/internal/observability/domain/models'

export type {
  CustomPrice,
  DownloadedPricingTable,
  PricingAttentionModel,
  PricingCandidate,
  PricingRefreshResult,
  PricingTableInfo,
}

// 计价种类：写入时冻结在每条请求日志上（pricing_kind）。空串是加列之前的旧记录。
export type PricingKind = 'exact' | 'estimated' | 'custom' | 'none' | ''

// 设置页列出近 30 天写入时未定价或估算的模型。
export const PRICING_ATTENTION_DAYS = 30

export const fetchPricingInfo = (): Promise<PricingTableInfo> => GetPricingInfo()

export const fetchCustomPrices = async (): Promise<CustomPrice[]> => (await ListCustomPrices()) ?? []

export const saveCustomPrice = (price: CustomPrice): Promise<CustomPrice> => SaveCustomPrice(price)

export const deleteCustomPrice = (model: string): Promise<void> => DeleteCustomPrice(model)

export const fetchPricingAttentionModels = async (days = PRICING_ATTENTION_DAYS): Promise<PricingAttentionModel[]> =>
  (await ListPricingAttentionModels(days)) ?? []

export const searchPricingModels = async (query: string, limit = 8): Promise<PricingCandidate[]> => {
  if (!query.trim()) return []
  return (await SearchPricingModels(query.trim(), limit)) ?? []
}

export const refreshPricingTable = (): Promise<PricingRefreshResult> => RefreshPricingTable()

// 自定义价格按模型名不区分大小写匹配，与后端一致。
export const findCustomPrice = (prices: readonly CustomPrice[], model: string): CustomPrice | undefined => {
  const key = model.trim().toLowerCase()
  return prices.find((price) => price.model.trim().toLowerCase() === key)
}
