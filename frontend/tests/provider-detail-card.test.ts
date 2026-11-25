import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ProviderDetailCard from '../src/components/Providers/ProviderDetailCard.vue'
import type { DirectoryEntry } from '../src/components/Providers/useProviderDirectory'
import type { ProviderRecord } from '../src/services/routing'

const i18n = createI18n({
  legacy: false,
  locale: 'en',
  messages: {
    en: {
      modelMapping: {
        title: 'Model mapping',
        noMapping: 'No mapping',
      },
      providersPage: {
        detail: {
          baseUrl: 'API BASE URL',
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
