import { QueryAccountUsage } from '../../bindings/portico/internal/interfaces/wails/accountusagefacade'
import type {
  AccountUsageCounterMetric,
  AccountUsageRatioMetric,
  AccountUsageResult,
  AccountUsageSnapshot,
} from '../../bindings/portico/internal/routing/domain/models'
import type { ProviderID, ProviderRecord } from './routing'

export type {
  AccountUsageCounterMetric,
  AccountUsageRatioMetric,
  AccountUsageResult,
  AccountUsageSnapshot,
}

export type AccountUsageQuery = (
  platform: string,
  providerID: ProviderID,
) => Promise<AccountUsageResult>

export const queryAccountUsage: AccountUsageQuery = (platform, providerID) =>
  QueryAccountUsage(platform, providerID)

// 前端能力判断只负责展示；后端 adapter 会对同一规则做权威校验。
export const supportsAccountUsage = (
  provider: Pick<ProviderRecord, 'apiUrl' | 'archived'>,
): boolean => {
  if (provider.archived) return false
  try {
    const parsed = new URL(provider.apiUrl.trim())
    return parsed.protocol === 'https:' &&
      parsed.hostname === 'api.kimi.com' &&
      (!parsed.port || parsed.port === '443') &&
      !parsed.username &&
      !parsed.password
  } catch {
    return false
  }
}
