import { fetchRouteProfile, saveRouteProfile, type ProviderID } from './routing'
import { cloneWithActiveAPIKey } from '../components/Providers/providerAPIKeys'

export type { ProviderRecord } from './routing'

// 快切始终基于服务端最新完整 Profile，避免覆盖其他入口刚保存的默认供应商或高级配置。
export const saveActiveProviderAPIKey = async (
  platform: string,
  providerID: ProviderID,
  keyID: string,
) => {
  const latest = await fetchRouteProfile(platform)
  return saveRouteProfile(cloneWithActiveAPIKey(latest, providerID, keyID))
}
