import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useProviderDirectory } from '../src/components/Providers/useProviderDirectory'
import type { DirectoryEntry } from '../src/components/Providers/useProviderDirectory'
import type { ProviderRecord, RouteProfile } from '../src/services/routing'
import type { TranslateFn } from '../src/types/i18n'
import { useQuickSwitch } from '../src/composables/useQuickSwitch'

const api = vi.hoisted(() => ({
  setMapping: vi.fn(),
  saveKey: vi.fn(),
}))

vi.mock('../src/services/routing', () => ({
  fetchRouteProfile: vi.fn(),
  saveRouteProfile: vi.fn(),
  setActiveModelMappingScheme: api.setMapping,
}))
vi.mock('../src/services/providers', () => ({ saveActiveProviderAPIKey: api.saveKey }))
vi.mock('../src/utils/toast', () => ({ showToast: vi.fn() }))

const t = ((key: string) => key) as TranslateFn

const provider: ProviderRecord = {
  id: 'p1',
  name: 'Example',
  apiUrl: 'https://example.com',
  apiKey: 'sk-first',
  apiKeys: [
    { id: 'first', value: 'sk-first', note: 'Development' },
    { id: 'second', value: 'sk-second', note: 'Team' },
  ],
  activeApiKeyId: 'first',
  modelMappingSchemes: [
    { name: 'Daily', mapping: { 'claude-sonnet': 'claude-sonnet-4-5' } },
    { name: 'Review', mapping: { 'claude-sonnet': 'claude-opus' } },
  ],
  activeModelMappingScheme: 'Daily',
  modelMapping: { 'claude-sonnet': 'claude-sonnet-4-5' },
  officialSite: '',
  tint: '',
  accent: '',
  position: 1,
} as ProviderRecord

const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value)) as T

const directoryWithProfile = () => {
  const directory = useProviderDirectory(t)
  const profile = clone({ platform: 'claude', defaultProviderId: 'p1', providers: [provider] }) as RouteProfile
  directory.profiles.claude = profile
  const entry: DirectoryEntry = { platform: 'claude', platformLabel: 'Claude Code', provider: profile.providers[0] }
  return { directory, entry }
}

const profileWithMapping = (name: string) => {
  const saved = clone({ platform: 'claude', defaultProviderId: 'p1', providers: [provider] }) as RouteProfile
  saved.providers[0].activeModelMappingScheme = name
  const scheme = saved.providers[0].modelMappingSchemes?.find((item) => item.name === name)
  saved.providers[0].modelMapping = { ...(scheme?.mapping ?? {}) }
  return saved
}

describe('provider immediate mapping switching', () => {
  beforeEach(() => {
    api.setMapping.mockReset()
    api.saveKey.mockReset()
  })

  it('updates directory state only after the mapping service succeeds', async () => {
    const { directory, entry } = directoryWithProfile()
    const original = directory.profiles.claude
    const saved = profileWithMapping('Review')
    let resolveSave!: (value: RouteProfile) => void
    api.setMapping.mockReturnValue(new Promise<RouteProfile>((resolve) => { resolveSave = resolve }))
    const revision = useQuickSwitch().profileRevision.value

    const pending = directory.setActiveMappingScheme(entry, 'Review')
    expect(api.setMapping).toHaveBeenCalledWith('claude', 'p1', 'Review')
    expect(directory.profiles.claude).toBe(original)
    expect(directory.switchingMappingKey.value).toBe('claude:p1')

    resolveSave(saved)
    await expect(pending).resolves.toBe(true)
    expect(directory.profiles.claude).toEqual(saved)
    expect(directory.switchingMappingKey.value).toBe('')
    expect(useQuickSwitch().profileRevision.value).toBe(revision + 1)
  })

  it('keeps the saved profile and recovers busy state after a failure', async () => {
    const { directory, entry } = directoryWithProfile()
    const original = directory.profiles.claude
    api.setMapping.mockRejectedValue(new Error('network unavailable'))

    await expect(directory.setActiveMappingScheme(entry, 'Review')).resolves.toBe(false)
    expect(directory.profiles.claude).toBe(original)
    expect(directory.switchingMappingKey.value).toBe('')
  })

  it('does not request the already active scheme', async () => {
    const { directory, entry } = directoryWithProfile()
    await expect(directory.setActiveMappingScheme(entry, 'Daily')).resolves.toBe(true)
    expect(api.setMapping).not.toHaveBeenCalled()
  })

  it('can disable mapping without removing the saved schemes', async () => {
    const { directory, entry } = directoryWithProfile()
    const saved = profileWithMapping('')
    api.setMapping.mockResolvedValue(saved)

    await expect(directory.setActiveMappingScheme(entry, '')).resolves.toBe(true)
    expect(api.setMapping).toHaveBeenCalledWith('claude', 'p1', '')
    expect(directory.profiles.claude?.providers[0].activeModelMappingScheme).toBe('')
    expect(directory.profiles.claude?.providers[0].modelMappingSchemes).toHaveLength(2)
  })

  it('rejects mapping changes for archived providers', async () => {
    const { directory, entry } = directoryWithProfile()
    entry.provider.archived = true
    await expect(directory.setActiveMappingScheme(entry, 'Review')).resolves.toBe(false)
    expect(api.setMapping).not.toHaveBeenCalled()
  })

  it('makes key and mapping switching mutually exclusive', async () => {
    const { directory, entry } = directoryWithProfile()
    directory.switchingKey.value = 'claude:p1'
    await expect(directory.setActiveMappingScheme(entry, 'Review')).resolves.toBe(false)
    expect(api.setMapping).not.toHaveBeenCalled()

    directory.switchingKey.value = ''
    directory.switchingMappingKey.value = 'claude:p1'
    await expect(directory.setActiveAPIKey(entry, 'second')).resolves.toBe(false)
    expect(api.saveKey).not.toHaveBeenCalled()
    directory.switchingMappingKey.value = ''
  })
})
