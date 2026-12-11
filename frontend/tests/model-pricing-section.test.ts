import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ModelPricingSection from '../src/components/General/ModelPricingSection.vue'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  fetchPricingInfo: vi.fn(),
  fetchCustomPrices: vi.fn(),
  fetchPricingAttentionModels: vi.fn(),
  refreshPricingTable: vi.fn(),
  deleteCustomPrice: vi.fn(),
}))
vi.mock('../src/services/pricing', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../src/services/pricing')>()),
  ...api,
}))
const toast = vi.hoisted(() => ({ showToast: vi.fn() }))
vi.mock('../src/utils/toast', () => toast)
vi.mock('vue-router', () => ({ useRoute: () => ({ hash: '' }) }))

const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
let wrapper: VueWrapper | undefined

const builtinInfo = { builtin_entries: 2948, override_entries: 0, custom_prices: 1, downloaded: null }
const downloadedInfo = {
  ...builtinInfo,
  downloaded: { entries: 7472, fetched_at: '2026-12-10 13:05:00', source_url: 'https://cdn.jsdelivr.net/gh/BerriAI/litellm@main/x.json', stale: false },
}

const mountSection = async () => {
  wrapper = mount(ModelPricingSection, { global: { plugins: [i18n], stubs: { ModelPriceDialog: true } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.fetchPricingInfo.mockResolvedValue(builtinInfo)
  api.fetchCustomPrices.mockResolvedValue([
    { model: 'kimi-for-coding', input_per_mtok: 0, output_per_mtok: 0, cache_read_per_mtok: 0, cache_write_per_mtok: 0, updated_at: '' },
    { model: 'glm-5.1', input_per_mtok: 1.4, output_per_mtok: 4.4, cache_read_per_mtok: 0.26, cache_write_per_mtok: null, updated_at: '' },
  ])
  api.fetchPricingAttentionModels.mockResolvedValue([
    { model: 'MiniMax-M2.7-highspeed', kind: 'none', pricing_key: '', requests: 128, last_seen: '2026-12-11 01:12:00', current_kind: 'none', current_key: '' },
    { model: 'claude-sonnet-4-5-20251001', kind: 'estimated', pricing_key: 'claude-sonnet-4-5', requests: 42, last_seen: '2026-12-11 02:40:00', current_kind: 'estimated', current_key: 'claude-sonnet-4-5' },
    { model: 'kimi-for-coding', kind: 'none', pricing_key: '', requests: 356, last_seen: '2026-12-10 01:00:00', current_kind: 'custom', current_key: 'kimi-for-coding' },
  ])
  api.deleteCustomPrice.mockResolvedValue(undefined)
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

describe('ModelPricingSection', () => {
  it('lists custom prices and the models that still need attention', async () => {
    const section = await mountSection()
    expect(section.find('.mp-table-text').text()).toBe('Built-in price table · ships with the app · 2,948 entries')
    const custom = section.findAll('.mp-list')[0].findAll('.mp-row')
    expect(custom[0].text()).toContain('Plan · $0')
    expect(custom[1].text()).toContain('Input $1.4 · Output $4.4 · Cache read $0.26 · Cache write input × 1.25')

    const attention = section.findAll('.mp-list')[1].findAll('.mp-row')
    expect(attention[0].text()).toContain('Unpriced')
    expect(attention[0].text()).toContain('Set price')
    expect(attention[1].text()).toContain('Priced as claude-sonnet-4-5')
    // 设价前写入的记录仍是未定价，但新请求已按自定义价计价。
    expect(attention[2].text()).toContain('Price set · applies to new requests')
    expect(attention[2].text()).toContain('Edit')
  })

  it('updates the price table and reports success', async () => {
    api.refreshPricingTable.mockResolvedValue({ ok: true, code: '', message: '', info: downloadedInfo })
    const section = await mountSection()
    await section.find('.mp-refresh').trigger('click')
    await flushPromises()
    expect(toast.showToast).toHaveBeenCalledWith('Price table updated: 7,472 entries')
    expect(section.find('.mp-table-text').text()).toContain('LiteLLM community price table · from jsDelivr')
    expect(section.find('.mp-table-text').text()).toContain('7,472 entries')
  })

  it('keeps the current table and explains a failed update', async () => {
    api.refreshPricingTable.mockResolvedValue({ ok: false, code: 'timeout', message: 'context deadline exceeded', info: builtinInfo })
    const section = await mountSection()
    await section.find('.mp-refresh').trigger('click')
    await flushPromises()
    expect(toast.showToast).toHaveBeenCalledWith('The download timed out. Check your network or proxy settings', 'error')
    expect(section.find('.mp-table-text').text()).toContain('Built-in price table')
  })

  it('marks a stale download and offers to update again', async () => {
    api.fetchPricingInfo.mockResolvedValue({ ...downloadedInfo, downloaded: { ...downloadedInfo.downloaded, stale: true } })
    const section = await mountSection()
    expect(section.find('.mp-table-text').text()).toContain('Stale')
    expect(section.find('.mp-refresh').text()).toBe('Update again')
    expect(section.find('.mp-refresh').classes()).toContain('cs-btn--primary')
  })

  it('asks for a second click before deleting a custom price', async () => {
    const section = await mountSection()
    const deleteButton = () => section.findAll('.mp-list')[0].findAll('.mp-link--danger')[1]
    await deleteButton().trigger('click')
    expect(api.deleteCustomPrice).not.toHaveBeenCalled()
    expect(deleteButton().text()).toBe('Delete?')
    await deleteButton().trigger('click')
    await flushPromises()
    expect(api.deleteCustomPrice).toHaveBeenCalledWith('glm-5.1')
    expect(api.fetchCustomPrices).toHaveBeenCalledTimes(2)
  })
})
