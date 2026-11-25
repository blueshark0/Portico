import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ProviderAccountUsage from '../src/components/AccountUsage/ProviderAccountUsage.vue'
import RatioMetricRow from '../src/components/AccountUsage/RatioMetricRow.vue'
import type { DirectoryEntry } from '../src/components/Providers/useProviderDirectory'
import type { ProviderRecord } from '../src/services/routing'
import type { AccountUsageSnapshot } from '../src/services/accountUsage'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({ query: vi.fn() }))
vi.mock('../bindings/portico/internal/interfaces/wails/accountusagefacade', () => ({
  QueryAccountUsage: vi.fn(),
}))
vi.mock('../src/services/accountUsage', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../src/services/accountUsage')>()
  return { ...actual, queryAccountUsage: api.query }
})

const newSnapshot = (): AccountUsageSnapshot => ({
  fetchedAt: '2026-11-23T06:32:00Z',
  summaryMetricId: 'window_5h',
  ratios: [
    { id: 'window_5h', usedRatio: 0.3225, resetAt: '2026-11-23T10:30:00Z' },
    { id: 'month_total', usedRatio: 0.614, resetAt: '2026-12-04T16:00:00Z' },
    { id: 'month_code', usedRatio: 0.1875, resetAt: '2026-12-04T16:00:00Z' },
  ],
  counters: [{
    id: 'request_count', used: 760, remaining: 1240, limit: 2000,
    unit: 'requests', windowDuration: 5, windowTimeUnit: 'HOUR',
    resetAt: '2026-11-23T10:30:00Z',
  }],
})

const oldSnapshot = (): AccountUsageSnapshot => ({
  fetchedAt: '2026-11-23T06:32:00Z',
  summaryMetricId: 'window_7d',
  ratios: [
    { id: 'window_5h', usedRatio: 0.468, resetAt: '2026-11-23T08:30:00Z' },
    { id: 'window_7d', usedRatio: 0.7215, resetAt: '2026-11-26T12:00:00Z' },
  ],
  counters: [],
})

const provider = (overrides: Partial<ProviderRecord> = {}): ProviderRecord => ({
  id: 'p1',
  name: 'Kimi Coding',
  apiUrl: 'https://api.kimi.com/coding',
  apiKey: 'sk-first',
  apiKeys: [{ id: 'first', value: 'sk-first', note: 'Development' }],
  activeApiKeyId: 'first',
  officialSite: '',
  tint: '',
  accent: '',
  position: 1,
  ...overrides,
} as ProviderRecord)

const entry = (value = provider()): DirectoryEntry => ({
  platform: 'claude', platformLabel: 'Claude Code', provider: value,
})

const i18n = () => createI18n({ legacy: false, locale: 'en', messages: { en } })
let wrapper: VueWrapper | undefined

const mountUsage = (value = entry()) => mount(ProviderAccountUsage, {
  props: { entry: value },
  global: { plugins: [i18n()] },
  attachTo: document.body,
})

const bodyButton = (label: string) => Array.from(document.body.querySelectorAll('button'))
  .find((button) => button.textContent?.trim() === label)

beforeEach(() => {
  api.query.mockReset()
  document.body.innerHTML = ''
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('account usage Entry + Dialog', () => {
  it('opens new-plan details and never refetches on view or close', async () => {
    api.query.mockResolvedValue({ snapshot: newSnapshot() })
    wrapper = mountUsage()
    expect(api.query).not.toHaveBeenCalled()
    expect(wrapper.find('.account-usage-entry').exists()).toBe(true)

    await wrapper.find('.account-usage-entry button').trigger('click')
    await flushPromises()
    expect(api.query).toHaveBeenCalledTimes(1)
    expect(document.body.textContent).toContain('32.25%')
    expect(document.body.textContent).toContain('61.4%')
    expect(document.body.textContent).toContain('1,240 / 2,000')
    expect(document.body.querySelectorAll('[role="meter"]')).toHaveLength(3)
    expect(document.body.querySelector('[role="meter"]')?.getAttribute('aria-valuenow')).toBe('32.25')

    bodyButton('Close')?.click()
    await flushPromises()
    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
    expect(api.query).toHaveBeenCalledTimes(1)

    await wrapper.find('.account-usage-entry button').trigger('click')
    await flushPromises()
    expect(document.body.querySelector('[role="dialog"]')).not.toBeNull()
    expect(api.query).toHaveBeenCalledTimes(1)

    bodyButton('Refresh')?.click()
    await flushPromises()
    expect(api.query).toHaveBeenCalledTimes(2)
  })

  it('renders the old plan without duplicating the 7-day window as a legacy count', async () => {
    api.query.mockResolvedValue({ snapshot: oldSnapshot() })
    wrapper = mountUsage()
    await wrapper.find('.account-usage-entry button').trigger('click')
    await flushPromises()

    expect(document.body.textContent).toContain('46.8%')
    expect(document.body.textContent).toContain('72.15%')
    expect(document.body.textContent).not.toContain('680 / 1,000')
    expect(document.body.textContent).not.toContain('Count quota')
    expect(document.body.textContent).not.toContain('Monthly code usage')
    expect(document.body.querySelectorAll('[role="meter"]')).toHaveLength(2)
    expect(wrapper.find('.account-usage-entry').text()).toContain('7-day 27.85% remaining')
  })

  it('renders the legacy count only when ratio windows are unavailable', async () => {
    api.query.mockResolvedValue({
      snapshot: {
        fetchedAt: '2026-11-23T06:32:00Z',
        summaryMetricId: 'legacy_count',
        ratios: [],
        counters: [{
          id: 'legacy_count', used: 320, remaining: 680, limit: 1000,
          unit: 'count', resetAt: '2026-11-26T12:00:00Z',
        }],
      },
    })
    wrapper = mountUsage()
    await wrapper.find('.account-usage-entry button').trigger('click')
    await flushPromises()

    expect(document.body.textContent).toContain('Count quota')
    expect(document.body.textContent).toContain('680 / 1,000')
    expect(document.body.querySelectorAll('[role="meter"]')).toHaveLength(0)
  })

  it('keeps stale data after refresh failure; entry view does not retry', async () => {
    api.query
      .mockResolvedValueOnce({ snapshot: newSnapshot() })
      .mockResolvedValueOnce({ errorCode: 'timeout' })
      .mockResolvedValueOnce({ snapshot: newSnapshot() })
    wrapper = mountUsage()
    await wrapper.find('.account-usage-entry button').trigger('click')
    await flushPromises()
    bodyButton('Refresh')?.click()
    await flushPromises()

    expect(api.query).toHaveBeenCalledTimes(2)
    expect(document.body.textContent).toContain('Update failed. Showing the previous results.')
    expect(document.body.textContent).toContain('32.25%')
    bodyButton('Close')?.click()
    await flushPromises()

    await wrapper.find('.account-usage-entry button').trigger('click')
    await flushPromises()
    expect(api.query).toHaveBeenCalledTimes(2)
    expect(bodyButton('Retry')).toBeDefined()
    bodyButton('Retry')?.click()
    await flushPromises()
    expect(api.query).toHaveBeenCalledTimes(3)
  })

  it('disables no-key entry and hides unsupported providers', async () => {
    wrapper = mountUsage(entry(provider({ apiKeys: [], apiKey: 'stale' })))
    const button = wrapper.find<HTMLButtonElement>('.account-usage-entry button')
    expect(button.element.disabled).toBe(true)
    expect(wrapper.text()).toContain('No key available to query')
    await button.trigger('click')
    expect(api.query).not.toHaveBeenCalled()
    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
    wrapper.unmount()

    wrapper = mountUsage(entry(provider({ apiUrl: 'https://api.moonshot.cn/anthropic' })))
    expect(wrapper.find('.account-usage-entry').exists()).toBe(false)
    expect(api.query).not.toHaveBeenCalled()
    wrapper.unmount()

    wrapper = mountUsage(entry(provider({ archived: true })))
    expect(wrapper.find('.account-usage-entry').exists()).toBe(false)
    expect(api.query).not.toHaveBeenCalled()
  })

  it('does not query when the local countdown timer advances', async () => {
    vi.useFakeTimers()
    wrapper = mountUsage()
    await vi.advanceTimersByTimeAsync(180_000)
    expect(api.query).not.toHaveBeenCalled()
  })
})

describe('ratio meter thresholds', () => {
  it('uses warning, danger and limit text rather than color alone', async () => {
    const meter = mount(RatioMetricRow, {
      props: {
        metric: { id: 'window_5h', usedRatio: 0.8 },
        now: Date.parse('2026-11-23T06:32:00Z'),
      },
      global: { plugins: [i18n()] },
    })
    expect(meter.find('.ratio-meter').classes()).toContain('is-warning')
    expect(meter.text()).toContain('High usage')

    await meter.setProps({ metric: { id: 'window_5h', usedRatio: 0.95 } })
    expect(meter.find('.ratio-meter').classes()).toContain('is-danger')
    expect(meter.text()).toContain('Near limit')

    await meter.setProps({ metric: { id: 'window_5h', usedRatio: 1 } })
    expect(meter.text()).toContain('Limit reached')
    expect(meter.find('[role="meter"]').attributes('aria-valuenow')).toBe('100')
    meter.unmount()
  })
})
