import { fetchRouteProfile, saveRouteProfile, type ProviderID } from './routing'
import { cloneWithActiveAPIKey } from '../components/Providers/providerAPIKeys'

export type { ProviderRecord } from './routing'

// 切换密钥要保存整份配置，先重新读取以免覆盖其他入口刚保存的改动。
export const saveActiveProviderAPIKey = async (
  platform: string,
  providerID: ProviderID,
  keyID: string,
) => {
  const latest = await fetchRouteProfile(platform)
  return saveRouteProfile(cloneWithActiveAPIKey(latest, providerID, keyID))
}
