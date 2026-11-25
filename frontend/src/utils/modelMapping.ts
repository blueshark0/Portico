import type { ModelMappingScheme, ProviderID, ProviderRecord, RouteProfile } from '../services/routing'

export const schemeMapping = (scheme?: ModelMappingScheme | null): Record<string, string> =>
  Object.fromEntries(
    Object.entries(scheme?.mapping ?? {}).map(([key, value]) => [key, value ?? '']),
  )

export const schemesOf = (provider?: ProviderRecord | null): ModelMappingScheme[] =>
  provider?.modelMappingSchemes ?? []

export const activeSchemeOf = (provider?: ProviderRecord | null): ModelMappingScheme | null => {
  const activeName = provider?.activeModelMappingScheme ?? ''
  return schemesOf(provider).find((scheme) => scheme.name === activeName) ?? null
}

export const activeMappingOf = (provider?: ProviderRecord | null): Record<string, string> =>
  schemeMapping(activeSchemeOf(provider))

// 方案来源按标识取来源供应商的当前名称：来源改名后这里随之更新；来源已删除
// （或旧数据没有标识）时回退到复制时记录的名称快照。
export const copiedFromProviderLabel = (
  profile: RouteProfile | null | undefined,
  scheme: ModelMappingScheme | null | undefined,
): string => {
  if (!scheme) return ''
  const source = scheme.copiedFromProviderId
    ? profile?.providers.find((provider) => provider.id === scheme.copiedFromProviderId)
    : undefined
  return source?.name ?? scheme.copiedFromProviderName ?? ''
}

export const mappingManagerPath = (platform: string, providerID: ProviderID) =>
  `/providers/${encodeURIComponent(platform)}/${encodeURIComponent(providerID)}/mapping`

export const mappingCreatePath = (platform: string, providerID: ProviderID, copyFrom = '') => {
  const query = copyFrom ? `?copy=${encodeURIComponent(copyFrom)}` : ''
  return `${mappingManagerPath(platform, providerID)}/new${query}`
}

export const mappingEditPath = (platform: string, providerID: ProviderID, name: string) =>
  `${mappingManagerPath(platform, providerID)}/edit?scheme=${encodeURIComponent(name)}`

export const firstMappingPair = (scheme: ModelMappingScheme) => {
  const entries = Object.entries(schemeMapping(scheme)).sort(([left], [right]) => left.localeCompare(right))
  return entries.find(([source, target]) => source !== target) ?? entries[0] ?? null
}
