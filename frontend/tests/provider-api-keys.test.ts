import { describe, expect, it } from 'vitest'
import type { ProviderRecord, RouteProfile } from '../src/services/routing'
import {
  activeProviderAPIKey,
  cloneWithActiveAPIKey,
  providerAPIKeys,
} from '../src/components/Providers/providerAPIKeys'
import {
  emptyProviderForm,
  formToProviderPatch,
  providerToForm,
} from '../src/components/Providers/useProviderDirectory'

const provider = (patch: Partial<ProviderRecord> = {}): ProviderRecord => ({
  id: 'p7',
  name: 'Example',
  apiUrl: 'https://example.com',
  apiKey: 'sk-old',
  officialSite: '',
  tint: '',
  accent: '',
  position: 1,
  ...patch,
}) as ProviderRecord

const profileOf = (value: ProviderRecord): RouteProfile => ({
  platform: 'claude',
  defaultProviderId: value.id,
  providers: [value],
} as RouteProfile)

describe('provider API key compatibility', () => {
  it('materializes a legacy key with a stable active ID', () => {
    const form = providerToForm(provider())
    expect(form.apiKeys).toEqual([{ id: 'legacy', value: 'sk-old', note: '' }])
    expect(form.activeApiKeyId).toBe('legacy')
    expect(form.persistedActiveApiKeyId).toBe('legacy')
    expect(formToProviderPatch(form).apiKey).toBe('sk-old')
  })

  it('does not resurrect the compatibility mirror for an explicitly empty collection', () => {
    const value = provider({ apiKeys: [], activeApiKeyId: '', apiKey: 'stale' })
    expect(providerAPIKeys(value)).toEqual([])
    expect(activeProviderAPIKey(value)).toBeNull()
  })

  it('selects the first key as the initial draft default', () => {
    const form = emptyProviderForm()
    expect(form.apiKeys).toHaveLength(1)
    expect(form.activeApiKeyId).toBe(form.apiKeys[0].id)
    expect(form.persistedActiveApiKeyId).toBe('')
  })
})

describe('active key drafts and immediate switching', () => {
  const multi = provider({
    apiKey: 'sk-first',
    apiKeys: [
      { id: 'first', value: 'sk-first', note: 'Development' },
      { id: 'second', value: 'sk-second', note: 'Team' },
    ],
    activeApiKeyId: 'first',
  })

  it('keeps saved and pending selection separate until form conversion', () => {
    const form = providerToForm(multi)
    form.activeApiKeyId = 'second'
    expect(form.persistedActiveApiKeyId).toBe('first')
    const patch = formToProviderPatch(form)
    expect(patch.activeApiKeyId).toBe('second')
    expect(patch.apiKey).toBe('sk-second')
    expect(patch.apiKeys.map((key) => key.id)).toEqual(['first', 'second'])
  })

  it('clones the complete profile and leaves the original selection untouched', () => {
    const original = profileOf(multi)
    const draft = cloneWithActiveAPIKey(original, multi.id, 'second')
    expect(draft).not.toBe(original)
    expect(draft.defaultProviderId).toBe(multi.id)
    expect(draft.providers[0].activeApiKeyId).toBe('second')
    expect(draft.providers[0].apiKey).toBe('sk-second')
    expect(original.providers[0].activeApiKeyId).toBe('first')
    expect(original.providers[0].apiKey).toBe('sk-first')
  })

  it('rejects a missing key instead of silently selecting another credential', () => {
    expect(() => cloneWithActiveAPIKey(profileOf(multi), multi.id, 'missing')).toThrow('API key not found')
  })
})
