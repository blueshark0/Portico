import { beforeEach, expect, it, vi } from 'vitest'
import { saveActiveProviderAPIKey } from '../src/services/providers'
import type { RouteProfile } from '../src/services/routing'

const api = vi.hoisted(() => ({ fetch: vi.fn(), save: vi.fn() }))
vi.mock('../src/services/routing', () => ({ fetchRouteProfile: api.fetch, saveRouteProfile: api.save }))

const latest = {
  platform: 'claude',
  defaultProviderId: 'p2',
  providers: [
    {
      id: 'p1', name: 'Target', apiUrl: 'https://example.com', apiKey: 'sk-first',
      apiKeys: [{ id: 'first', value: 'sk-first' }, { id: 'second', value: 'sk-second' }],
      activeApiKeyId: 'first', officialSite: '', tint: '', accent: '', position: 1,
    },
    {
      id: 'p2', name: 'Other', apiUrl: 'https://other.example.com', apiKey: '',
      officialSite: '', tint: '', accent: '', position: 2,
    },
  ],
} as RouteProfile

beforeEach(() => {
  api.fetch.mockReset().mockResolvedValue(JSON.parse(JSON.stringify(latest)))
  api.save.mockReset().mockImplementation(async (profile: RouteProfile) => profile)
})

it('reloads the latest complete profile before changing only the active key', async () => {
  const saved = await saveActiveProviderAPIKey('claude', 'p1', 'second')
  expect(api.fetch).toHaveBeenCalledExactlyOnceWith('claude')
  expect(api.save).toHaveBeenCalledOnce()
  expect(saved.defaultProviderId).toBe('p2')
  expect(saved.providers).toHaveLength(2)
  expect(saved.providers[0].activeApiKeyId).toBe('second')
  expect(saved.providers[0].apiKey).toBe('sk-second')
  expect(latest.providers[0].activeApiKeyId).toBe('first')
})
