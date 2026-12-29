import type { RequestLog } from '../../services/logs'
import type { TranslateFn } from '../../types/i18n'

export type PricingBadgeKind = 'none' | 'estimated' | 'custom'

type PricedLog = Pick<
  RequestLog,
  'has_pricing' | 'pricing_kind' | 'pricing_key' | 'input_tokens' | 'output_tokens' | 'cache_read_tokens' | 'cache_create_tokens'
>

const hasUsageTokens = (log: PricedLog) =>
  log.input_tokens + log.output_tokens + log.cache_read_tokens + log.cache_create_tokens > 0

// 有用量的未定价请求仍需标记。已计价的旧记录可能没有计价来源。
export const pricingBadgeKind = (log: PricedLog): PricingBadgeKind | null => {
  if (!hasUsageTokens(log)) return null
  if (!log.has_pricing) return 'none'
  if (log.pricing_kind === 'estimated') return 'estimated'
  if (log.pricing_kind === 'custom') return 'custom'
  return null
}

// 后补的自定义价格只影响提示，历史费用按写入时的价格保留。
export const pricingBadgeTitle = (t: TranslateFn, kind: PricingBadgeKind, log: PricedLog, modelHasPrice: boolean) => {
  switch (kind) {
    case 'none':
      return modelHasPrice ? t('modelPricing.badge.noneHasPriceTitle') : t('modelPricing.badge.noneTitle')
    case 'estimated':
      return t('modelPricing.badge.estimatedTitle', { key: log.pricing_key })
    case 'custom':
      return t('modelPricing.badge.customTitle')
  }
}
