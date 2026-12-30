import type { ProviderTab } from '../../constants/platforms'
import type { ProviderRecord } from '../../services/providers'
import { formatDateTime, parseDateTime } from '../../utils/dateTime'

export type DirectoryEntry = {
  platform: ProviderTab
  platformLabel: string
  provider: ProviderRecord
}

export type ProviderDirectoryView = 'active' | 'archived'

export const hostOf = (apiUrl: string) => {
  try {
    return new URL(apiUrl).host
  } catch {
    return apiUrl
  }
}

export const firstSupportedModel = (provider: ProviderRecord) => {
  const models = Object.keys(provider.supportedModels ?? {}).filter(
    (key) => provider.supportedModels?.[key] !== false,
  )
  return models[0] ?? ''
}

export const modelOf = (entry: DirectoryEntry) => firstSupportedModel(entry.provider)

export const entrySubtitle = (entry: DirectoryEntry) =>
  [entry.platformLabel, modelOf(entry) || hostOf(entry.provider.apiUrl)].filter(Boolean).join(' · ')

export const formatArchivedAt = (value: unknown, includeTime = false) => {
  const parsed = parseDateTime(value)
  if (!parsed) return ''
  const formatted = formatDateTime(parsed)
  return includeTime ? formatted.slice(0, 16) : formatted.slice(0, 10)
}

export const entryKey = (entry: DirectoryEntry) => `${entry.platform}:${entry.provider.id}`
