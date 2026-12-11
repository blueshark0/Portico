import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useProviderDirectory } from '../src/components/Providers/useProviderDirectory'
import type { DirectoryEntry } from '../src/components/Providers/useProviderDirectory'
import type { ProviderRecord, RouteProfile } from '../src/services/routing'
import type { TranslateFn } from '../src/types/i18n'
import { cloneWithActiveAPIKey } from '../src/components/Providers/providerAPIKeys'
import { useQuickSwitch } from '../src/composables/useQuickSwitch'

const api = vi.hoisted(() => ({ save: vi.fn() }))
vi.mock('../src/services/providers', () => ({ saveActiveProviderAPIKey: api.save }))
const toast = vi.hoisted(() => ({ showToast: vi.fn() }))
vi.mock('../src/utils/toast', () => toast)

const t = ((key: string) => key) as TranslateFn
const value: ProviderRecord = {
  id: 'p1',
  name: 'Example',
  apiUrl: 'https://example.com',
  apiKey: 'sk-first',
  apiKeys: [
    { id: 'first', value: 'sk-first', note: 'Development' },
    { id: 'second', value: 'sk-second', note: 'Team' },
  ],
  activeApiKeyId: 'first',
  officialSite: '', tint: '', accent: '', position: 1,
} as ProviderRecord
const profile: RouteProfile = { platform: 'claude', defaultProviderId: 'p1', providers: [value] } as RouteProfile
const entry: DirectoryEntry = { platform: 'claude', platformLabel: 'Claude Code', provider: value }

const directoryWithProfile = () => {
  const directory = useProviderDirectory(t)
  directory.profiles.claude = JSON.parse(JSON.stringify(profile)) as RouteProfile
  return directory
}

describe('provider immediate key switching', () => {
  beforeEach(() => api.save.mockReset())

  it('replaces profile state only after a successful save', async () => {
    const directory = directoryWithProfile()
    const saved = cloneWithActiveAPIKey(directory.profiles.claude!, 'p1', 'second')
    api.save.mockResolvedValue(saved)
    const revision = useQuickSwitch().profileRevision.value
    await expect(directory.setActiveAPIKey(entry, 'second')).resolves.toBe(true)
    expect(directory.profiles.claude).toEqual(saved)
    expect(directory.switchingKey.value).toBe('')
    expect(useQuickSwitch().profileRevision.value).toBe(revision + 1)
    // 与原型「反馈 / 已切换至…」一致：成功提示带「已应用」标签。
    expect(toast.showToast).toHaveBeenLastCalledWith('providersPage.messages.keyApplied', 'success', {
      tag: 'common.toast.applied',
    })
  })
})
