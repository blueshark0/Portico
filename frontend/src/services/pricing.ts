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

// 计价来源随日志写入后固定，旧记录缺少此列时返回空串。
export type PricingKind = 'exact' | 'estimated' | 'custom' | 'none' | ''

// 设置页按写入时的计价来源查找未定价或估算的模型。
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

// 与后端一样，匹配模型名时忽略大小写。
export const findCustomPrice = (prices: readonly CustomPrice[], model: string): CustomPrice | undefined => {
  const key = model.trim().toLowerCase()
  return prices.find((price) => price.model.trim().toLowerCase() === key)
}
