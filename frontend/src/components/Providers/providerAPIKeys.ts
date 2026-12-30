import type { ProviderID, ProviderRecord, RouteProfile } from '../../services/routing'

export type ProviderAPIKeyDraft = {
  id: string
  value: string
  note?: string
}

export const createProviderAPIKeyID = () => {
  if (typeof globalThis.crypto?.randomUUID === 'function') return globalThis.crypto.randomUUID()
  return `key-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

export const createProviderAPIKey = (value = '', note = ''): ProviderAPIKeyDraft => ({
  id: createProviderAPIKeyID(),
  value,
  note,
})

// 仅在缺少密钥列表时回退到旧版单密钥。显式空列表表示未配置密钥。
export const providerAPIKeys = (provider: ProviderRecord): ProviderAPIKeyDraft[] => {
  if (provider.apiKeys !== undefined) return provider.apiKeys
  return provider.apiKey ? [{ id: 'legacy', value: provider.apiKey, note: '' }] : []
}

export const activeProviderAPIKey = (provider: ProviderRecord): ProviderAPIKeyDraft | null => {
  const keys = providerAPIKeys(provider)
  if (keys.length === 0) return null
  return keys.find((key) => key.id === provider.activeApiKeyId) ?? keys[0]
}

export const providerAPIKeyTail = (key: ProviderAPIKeyDraft | null) => {
  const value = key?.value?.trim() ?? ''
  return value ? value.slice(-4) : ''
}

export const cloneWithActiveAPIKey = (
  profile: RouteProfile,
  providerID: ProviderID,
  keyID: string,
): RouteProfile => {
  const draft = JSON.parse(JSON.stringify(profile)) as RouteProfile
  const provider = draft.providers.find((item) => item.id === providerID)
  if (!provider) throw new Error('Provider not found')
  const keys = providerAPIKeys(provider).map((key) => ({ ...key }))
  const target = keys.find((key) => key.id === keyID)
  if (!target) throw new Error('API key not found')
  provider.apiKeys = keys
  provider.activeApiKeyId = target.id
  provider.apiKey = target.value
  return draft
}
