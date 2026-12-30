import type { LogCostTier, RequestLog } from '../../services/logs'

export type CostTier = LogCostTier

// 费用档位由后端计算，前端只负责配色。
export const getCostValueClass = (log: Pick<RequestLog, 'cost_tier'>): string => {
  switch (log.cost_tier) {
    case 'low':
      return 'token-cost-low'
    case 'medium':
      return 'token-cost-medium'
    case 'high':
      return 'token-cost-high'
    default:
      return ''
  }
}
