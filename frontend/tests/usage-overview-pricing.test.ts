import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import UsageOverview from '../src/components/Logs/UsageOverview.vue'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({ fetchLogStats: vi.fn() }))
vi.mock('../src/services/logs', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../src/services/logs')>()),
  fetchLogStats: api.fetchLogStats,
}))

const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
const blank = defineComponent({ template: '<div />' })
const stats = (unpriced: number) => ({
  total_requests: 10,
  input_tokens: 100,
  output_tokens: 50,
  reasoning_tokens: 0,
  cache_create_tokens: 0,
  cache_read_tokens: 0,
  cost_total: 1.25,
  unpriced_requests: unpriced,
  estimated_requests: 0,
  failed_requests: 0,
  cache_hit_requests: 0,
  avg_duration_sec: 1,
  series: [],
})

const mountOverview = async () => {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: blank }, { path: '/settings', component: blank }] })
  await router.push('/')
  await router.isReady()
  const wrapper = mount(UsageOverview, { global: { plugins: [router, i18n], stubs: { UsageTrendChart: true } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => api.fetchLogStats.mockReset())

describe('usage overview unpriced hint', () => {
  it('shows how many requests were left out and links to the model price settings', async () => {
    api.fetchLogStats.mockResolvedValue(stats(3))
    const wrapper = await mountOverview()
    const hint = wrapper.find('.overview-metric-unpriced')
    expect(hint.text()).toContain('3 unpriced requests not counted')
    expect(hint.find('a').attributes('href')).toBe('/settings#model-pricing')
  })

  it('stays quiet when every request is priced', async () => {
    api.fetchLogStats.mockResolvedValue(stats(0))
    const wrapper = await mountOverview()
    expect(wrapper.find('.overview-metric-unpriced').exists()).toBe(false)
  })
})
