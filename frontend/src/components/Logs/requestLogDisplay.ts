import type { RequestLog } from '../../services/logs'
import { formatUsdPrecise } from '../../utils/currency'

export const isSuccess = (log: RequestLog) => log.http_code >= 200 && log.http_code < 300
export const isFailure = (log: RequestLog) => log.http_code >= 400

export const formatCost = (log: RequestLog) => log.has_pricing ? formatUsdPrecise(log.total_cost) : '—'

export const formatDuration = (value: number) => {
  if (value > 0) {
    const precision = value >= 10 ? 1 : 2
    return `${value.toFixed(precision)} s`
  }
  return '—'
}
