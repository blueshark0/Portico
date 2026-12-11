import type { RequestLog } from '../../services/logs'
import type { TranslateFn } from '../../types/i18n'

export type PricingBadgeKind = 'none' | 'estimated' | 'custom'

type PricedLog = Pick<
  RequestLog,
  'has_pricing' | 'pricing_kind' | 'pricing_key' | 'input_tokens' | 'output_tokens' | 'cache_read_tokens' | 'cache_create_tokens'
>

const hasUsageTokens = (log: PricedLog) =>
  log.input_tokens + log.output_tokens + log.cache_read_tokens + log.cache_create_tokens > 0

// 计价标记按写入时冻结的计价来源显示：没有 token 的请求（多为失败请求）没有费用，不显示标记；
// 精确命中与加列之前的旧记录（pricing_kind 为空）也不显示。
export const pricingBadgeKind = (log: PricedLog): PricingBadgeKind | null => {
  if (!hasUsageTokens(log)) return null
  if (!log.has_pricing) return 'none'
  if (log.pricing_kind === 'estimated') return 'estimated'
  if (log.pricing_kind === 'custom') return 'custom'
  return null
}

// modelHasPrice：该模型现在已有自定义价格，旧的未定价记录提示「对之后的新请求生效」。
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
