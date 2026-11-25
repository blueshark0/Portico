import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import CopyFromProviderModal from '../src/components/ModelMapping/CopyFromProviderModal.vue'
import { formToProviderPatch, providerToForm } from '../src/components/Providers/providerForm'
import type { ModelMappingScheme, ProviderRecord, RouteProfile } from '../src/services/routing'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  copy: vi.fn(),
  toast: vi.fn(),
}))

vi.mock('../src/services/routing', () => ({
  copyModelMappingScheme: api.copy,
}))
vi.mock('../src/utils/toast', () => ({ showToast: api.toast }))

let wrapper: VueWrapper | undefined

const provider = (
  position: number,
  name: string,
  schemes: ModelMappingScheme[] = [],
  archived = false,
): ProviderRecord => ({
  id: `p${position}`,
  name,
  apiUrl: 'https://example.com',
  apiKey: '',
  officialSite: '',
  tint: '',
  accent: '',
  position,
  modelMappingSchemes: schemes,
  archived,
})

const target = provider(1, 'Target', [
  { name: 'Deep', mapping: { 'claude-*': 'target/*' } },
])
const source = provider(2, 'Backup', [
  {
    name: 'Deep',
    mapping: {
      'claude-sonnet-4-5': 'backup/opus',
      'claude-haiku-4-5': 'backup/sonnet',
    },
  },
  { name: 'Low latency', mapping: { 'claude-opus-4-1': 'backup/haiku' } },
])

const mountModal = (providers: ProviderRecord[] = [target, source]) => {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  return mount(CopyFromProviderModal, {
    props: {
      open: true,
      platform: 'claude',
      targetProvider: target,
      providers,
    },
    global: {
      plugins: [i18n],
      stubs: { teleport: true },
    },
  })
}

const saveButton = () => wrapper!.find('.mapping-copy-footer-actions .cs-btn--primary')

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  api.copy.mockReset()
  api.toast.mockReset()
  document.body.innerHTML = ''
})

describe('cross-provider model mapping copy', () => {
  it('suggests a unique name, previews rules and saves the selected source', async () => {
    const saved = { platform: 'claude', providers: [target, source] } as RouteProfile
    api.copy.mockResolvedValue(saved)
    wrapper = mountModal()

    expect(saveButton().attributes('disabled')).toBeDefined()
    const sources = wrapper.findAll('button.mapping-copy-source')
    expect(sources).toHaveLength(2)
    await sources[0].trigger('click')

    const input = wrapper.find<HTMLInputElement>('#cross-provider-copy-name')
    expect(input.element.value).toBe('Deep (Copy)')
    expect(wrapper.text()).toContain('so "Copy" was added')

    await wrapper.find('.mapping-copy-rules-toggle').trigger('click')
    expect(wrapper.text()).toContain('claude-sonnet-4-5')
    expect(wrapper.text()).toContain('backup/opus')

    await wrapper.find('#cross-provider-copy-name').setValue('Review copy')
    await saveButton().trigger('click')
    await flushPromises()

    expect(api.copy).toHaveBeenCalledWith('claude', 'p2', 'Deep', 'p1', 'Review copy')
    expect(wrapper.emitted('saved')).toEqual([[saved, 'Review copy']])
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('keeps a non-conflicting source name and rejects a manual duplicate', async () => {
    wrapper = mountModal()
    const sources = wrapper.findAll('button.mapping-copy-source')
    await sources[1].trigger('click')

    const input = wrapper.find<HTMLInputElement>('#cross-provider-copy-name')
    expect(input.element.value).toBe('Low latency')
    expect(wrapper.text()).not.toContain('so "Copy" was added')

    await input.setValue('deep')
    await saveButton().trigger('click')
    expect(api.copy).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Scheme names must be unique for this provider')
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('excludes archived providers and shows an empty state when no source exists', () => {
    const archived = provider(3, 'Archived', [
      { name: 'Hidden', mapping: { 'claude-*': 'hidden/*' } },
    ], true)
    wrapper = mountModal([target, archived])

    expect(wrapper.findAll('button.mapping-copy-source')).toHaveLength(0)
    expect(wrapper.text()).toContain('No mapping schemes are available from other providers.')
    expect(saveButton().attributes('disabled')).toBeDefined()
  })

  it('recovers the save state and keeps the dialog open after a failure', async () => {
    api.copy.mockRejectedValue(new Error('disk unavailable'))
    wrapper = mountModal()
    await wrapper.findAll('button.mapping-copy-source')[0].trigger('click')
    await saveButton().trigger('click')
    await flushPromises()

    expect(api.toast).toHaveBeenCalledWith('disk unavailable', 'error')
    expect(wrapper.emitted('saved')).toBeUndefined()
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(saveButton().attributes('disabled')).toBeUndefined()
  })

  it('retains provenance when the provider advanced form is saved', () => {
    const copied = provider(1, 'Target', [{
      name: 'Deep copy',
      mapping: { 'claude-*': 'target/*' },
      copiedFromProviderId: 'p2',
      copiedFromProviderName: 'Backup',
      copiedFromSchemeName: 'Deep',
    }])

    const patch = formToProviderPatch(providerToForm(copied))
    expect(patch.modelMappingSchemes[0]).toMatchObject({
      copiedFromProviderId: 'p2',
      copiedFromProviderName: 'Backup',
      copiedFromSchemeName: 'Deep',
    })
  })
})

describe('copied-from provenance', () => {
  // 来源按标识解析：来源供应商改名后显示新名称，来源已删除时回退到复制时的名称快照。
  it('shows the source provider current name and falls back to the snapshot', async () => {
    const { copiedFromProviderLabel } = await import('../src/utils/modelMapping')
    const scheme = { name: 'Copy', mapping: {}, copiedFromProviderId: 'p2', copiedFromProviderName: 'Backup' }
    const renamed = { platform: 'claude', defaultProviderId: null, providers: [provider(2, 'Backup Renamed')] } as unknown as RouteProfile
    expect(copiedFromProviderLabel(renamed, scheme)).toBe('Backup Renamed')
    const deleted = { platform: 'claude', defaultProviderId: null, providers: [provider(1, 'Target')] } as unknown as RouteProfile
    expect(copiedFromProviderLabel(deleted, scheme)).toBe('Backup')
    expect(copiedFromProviderLabel(renamed, { name: 'Plain', mapping: {} })).toBe('')
  })
})
