import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

const external = vi.hoisted(() => ({ openExternal: vi.fn() }))
vi.mock('../src/utils/openExternal', () => external)
const toast = vi.hoisted(() => ({ showToast: vi.fn() }))
vi.mock('../src/utils/toast', () => toast)

import ProviderDetailCard from '../src/components/Providers/ProviderDetailCard.vue'
import type { DirectoryEntry } from '../src/components/Providers/useProviderDirectory'
import type { ProviderRecord } from '../src/services/routing'

const i18n = createI18n({
  legacy: false,
  locale: 'en',
  messages: {
    en: {
      common: {
        openLinkFailed: "Couldn't open the link",
      },
      modelMapping: {
        title: 'Model mapping',
        noMapping: 'No mapping',
      },
      providersPage: {
        detail: {
          baseUrl: 'API BASE URL',
          officialSite: 'Official site',
          openOfficialSite: 'Open {host} in your browser',
          apiKey: 'API Key',
          manageMapping: 'Manage schemes',
          copy: 'Copy',
        },
        keys: {
          count: '{count} keys',
          manage: 'Manage keys',
        },
        messages: {
          copied: 'Copied',
          copyFailed: 'Copy failed',
        },
      },
    },
  },
})

const provider: ProviderRecord = {
  id: 'p1',
  name: 'Example',
  apiUrl: 'https://example.com',
  apiKey: 'sk-full-key',
  apiKeys: [{ id: 'first', value: 'sk-full-key', note: 'Development' }],
  activeApiKeyId: 'first',
  modelMappingSchemes: [
    { name: 'Daily', mapping: { sonnet: 'claude-sonnet-4-5' } },
    { name: 'Review', mapping: { sonnet: 'claude-opus' } },
  ],
  activeModelMappingScheme: 'Daily',
  modelMapping: { sonnet: 'claude-sonnet-4-5' },
  officialSite: '',
  tint: '',
  accent: '',
  position: 1,
} as ProviderRecord

const entry: DirectoryEntry = { platform: 'claude', platformLabel: 'Claude Code', provider }
const cloneProvider = () => JSON.parse(JSON.stringify(provider)) as ProviderRecord

const mountCard = (overrides: Record<string, unknown> = {}) => mount(ProviderDetailCard, {
  props: { entry, title: 'Current details', ...overrides },
  slots: {
    actions: '<button class="edit-action">Edit</button><button class="current-action">Set current</button>',
  },
  global: {
    plugins: [i18n],
    stubs: { ProviderAPIKeyMenu: { template: '<div class="key-menu-stub" />' } },
  },
})

describe('provider detail mapping controls', () => {
  it('uses real schemes and keeps the select controlled until saved state arrives', async () => {
    const wrapper = mountCard()
    const select = wrapper.find<HTMLSelectElement>('.prov-mapping-select select')
    expect(select.findAll('option').map((option) => option.text())).toEqual(['No mapping', 'Daily', 'Review'])
    expect(select.element.value).toBe('Daily')

    await select.setValue('Review')
    expect(wrapper.emitted('select-mapping')).toEqual([['Review']])
    expect(select.element.value).toBe('Daily')

    const savedProvider = cloneProvider()
    savedProvider.activeModelMappingScheme = 'Review'
    await wrapper.setProps({ entry: { ...entry, provider: savedProvider } })
    expect(select.element.value).toBe('Review')
  })

  it('emits mapping and key management events independently', async () => {
    const wrapper = mountCard()
    const manageButtons = wrapper.findAll('.prov-detail-heading button')
    await manageButtons[0].trigger('click')
    await manageButtons[1].trigger('click')
    expect(wrapper.emitted('manage-mapping')).toHaveLength(1)
    expect(wrapper.emitted('manage-key')).toHaveLength(1)
  })

  it('shows only the real empty state when no schemes exist', () => {
    const emptyProvider = cloneProvider()
    emptyProvider.modelMappingSchemes = []
    emptyProvider.activeModelMappingScheme = ''
    emptyProvider.modelMapping = {}
    const wrapper = mountCard({ entry: { ...entry, provider: emptyProvider } })
    const select = wrapper.find<HTMLSelectElement>('.prov-mapping-select select')

    expect(select.findAll('option').map((option) => option.text())).toEqual(['No mapping'])
    expect(select.element.disabled).toBe(true)
    expect(wrapper.text()).toContain('Manage schemes')
  })

  it('disables mapping and key controls while a save is busy', () => {
    const wrapper = mountCard({ mappingBusy: true, keyBusy: true })
    expect(wrapper.find<HTMLSelectElement>('.prov-mapping-select select').element.disabled).toBe(true)
    for (const button of wrapper.findAll('.prov-detail-heading button')) {
      expect((button.element as HTMLButtonElement).disabled).toBe(true)
    }
  })

  it('places the optional account usage slot between the current key and detail actions', () => {
    const wrapper = mount(ProviderDetailCard, {
      props: { entry, title: 'Current details' },
      slots: {
        'account-usage': '<div class="account-usage-test">Quota entry</div>',
        actions: '<button class="edit-action">Edit</button>',
      },
      global: {
        plugins: [i18n],
        stubs: { ProviderAPIKeyMenu: { template: '<div class="key-menu-stub" />' } },
      },
    })
    const keyRow = wrapper.find('.prov-key-row').element
    const usage = wrapper.find('.account-usage-test').element
    expect(keyRow.nextElementSibling).toBe(usage)
    expect(usage.textContent).toBe('Quota entry')
    expect(wrapper.find('.prov-detail-actions').text()).toBe('Edit')
  })
})

describe('provider detail official site', () => {
  beforeEach(() => {
    external.openExternal.mockReset()
    toast.showToast.mockReset()
  })

  const withSite = (officialSite: string) => ({ entry: { ...entry, provider: { ...cloneProvider(), officialSite } } })

  it('hides the row when no official site is set', () => {
    const wrapper = mountCard()
    expect(wrapper.find('.prov-detail-link').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Official site')
  })

  it('shows only the host and opens the full address in the system browser', async () => {
    external.openExternal.mockResolvedValue(undefined)
    const wrapper = mountCard(withSite('console.anthropic.com/settings'))
    const link = wrapper.get('.prov-detail-link')

    expect(link.text()).toBe('console.anthropic.com')
    expect(link.attributes('title')).toBe('https://console.anthropic.com/settings')
    expect(link.attributes('aria-label')).toBe('Open console.anthropic.com in your browser')

    await link.trigger('click')
    expect(external.openExternal).toHaveBeenCalledWith('https://console.anthropic.com/settings')
    expect(toast.showToast).not.toHaveBeenCalled()
  })

  it('keeps the official site out of the positional heading buttons', () => {
    const wrapper = mountCard(withSite('https://example.com'))
    expect(wrapper.findAll('.prov-detail-heading button').map((button) => button.text())).toEqual([
      'Manage schemes',
      'Manage keys',
    ])
  })

  it('shows an error toast when the link cannot be opened', async () => {
    external.openExternal.mockRejectedValue(new Error('unsupported url'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountCard(withSite('https://bad host'))

    expect(wrapper.get('.prov-detail-link').text()).toBe('https://bad host')
    await wrapper.get('.prov-detail-link').trigger('click')
    await flushPromises()
    expect(toast.showToast).toHaveBeenCalledWith("Couldn't open the link", 'error')
  })
})
