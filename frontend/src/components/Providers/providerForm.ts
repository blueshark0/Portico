import type { ModelMappingScheme } from '../../services/routing'
import type { ProviderRecord } from '../../services/providers'
import { normalizeWebUrl } from '../../utils/externalUrl'
import {
  activeProviderAPIKey,
  createProviderAPIKey,
  providerAPIKeys,
  type ProviderAPIKeyDraft,
} from './providerAPIKeys'

export type ProviderForm = {
  name: string
  apiUrl: string
  apiKey: string
  apiKeys: ProviderAPIKeyDraft[]
  activeApiKeyId: string
  persistedActiveApiKeyId: string
  officialSite: string
  supportedModels: Record<string, boolean>
  modelMapping: Record<string, string>
  modelMappingSchemes: ModelMappingScheme[]
  activeModelMappingScheme: string
  requestBodyReplacements: { path: string; matchValue?: string; value: string }[]
  proxyMode: string
  proxyUrl: string
  insecureSkipVerify: boolean
}

export const emptyProviderForm = (): ProviderForm => {
  const firstKey = createProviderAPIKey()
  return {
    name: '',
    apiUrl: '',
    apiKey: '',
    apiKeys: [firstKey],
    activeApiKeyId: firstKey.id,
    persistedActiveApiKeyId: '',
    officialSite: '',
    supportedModels: {},
    modelMapping: {},
    modelMappingSchemes: [],
    activeModelMappingScheme: '',
    requestBodyReplacements: [],
    proxyMode: '',
    proxyUrl: '',
    insecureSkipVerify: false,
  }
}

export const providerToForm = (provider: ProviderRecord): ProviderForm => {
  const keys = providerAPIKeys(provider).map((key) => ({ ...key }))
  const activeID = activeProviderAPIKey(provider)?.id ?? ''
  return {
    name: provider.name,
    apiUrl: provider.apiUrl,
    apiKey: provider.apiKey,
    apiKeys: keys,
    activeApiKeyId: activeID,
    persistedActiveApiKeyId: activeID,
    officialSite: provider.officialSite ?? '',
    supportedModels: Object.fromEntries(
      Object.entries(provider.supportedModels ?? {}).map(([key, value]) => [key, value ?? false]),
    ),
    modelMapping: Object.fromEntries(
      Object.entries(provider.modelMapping ?? {}).map(([key, value]) => [key, value ?? '']),
    ),
    modelMappingSchemes: (provider.modelMappingSchemes ?? []).map((scheme) => ({
      ...scheme,
      name: scheme.name,
      mapping: Object.fromEntries(
        Object.entries(scheme.mapping ?? {}).map(([key, value]) => [key, value ?? '']),
      ),
    })),
    activeModelMappingScheme: provider.activeModelMappingScheme ?? '',
    requestBodyReplacements: (provider.requestBodyReplacements ?? []).map((r) => ({
      path: r.path,
      matchValue: r.matchValue,
      value: r.value,
    })),
    proxyMode: provider.proxyMode ?? '',
    proxyUrl: provider.proxyUrl ?? '',
    insecureSkipVerify: provider.insecureSkipVerify ?? false,
  }
}

export const formToProviderPatch = (form: ProviderForm) => {
  const keys = form.apiKeys
    .map((key) => ({
      id: key.id.trim(),
      value: key.value.trim(),
      note: key.note?.trim() ?? '',
    }))
    .filter((key) => key.value || key.note)
  const active = keys.find((key) => key.id === form.activeApiKeyId) ?? keys[0]
  return {
    apiUrl: form.apiUrl.trim(),
    apiKey: active?.value ?? '',
    apiKeys: keys,
    activeApiKeyId: active?.id ?? '',
    // 保存高级配置也会提交官网地址，且不会触发供应商编辑器的地址校验。
    officialSite: normalizeWebUrl(form.officialSite),
    supportedModels: { ...(form.supportedModels ?? {}) },
    modelMapping: { ...(form.modelMapping ?? {}) },
    modelMappingSchemes: (form.modelMappingSchemes ?? []).map((scheme) => ({
      ...scheme,
      name: scheme.name,
      mapping: { ...(scheme.mapping ?? {}) },
    })),
    activeModelMappingScheme: form.activeModelMappingScheme ?? '',
    requestBodyReplacements: (form.requestBodyReplacements ?? [])
      .map((r) => ({
        path: r.path.trim(),
        matchValue: r.matchValue?.trim() || undefined,
        value: r.value.trim(),
      }))
      .filter((r) => r.path && r.value),
    proxyMode: form.proxyMode ?? '',
    proxyUrl: (form.proxyUrl ?? '').trim(),
    insecureSkipVerify: form.insecureSkipVerify ?? false,
  }
}
