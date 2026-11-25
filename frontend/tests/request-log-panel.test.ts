import { beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, reactive, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import RequestLogPanel from '../src/components/Logs/RequestLogPanel.vue'
import type { LogProviderOption, RequestLog } from '../src/services/logs'
import { formatLocalDate, formatLocalDateTime } from '../src/utils/dateTime'
import { formatUsdPrecise } from '../src/utils/currency'
import en from '../src/locales/en.json'

const mocks = vi.hoisted(() => ({
  useLogsDashboard: vi.fn(),
}))

vi.mock('../src/components/Logs/useLogsDashboard', () => ({
  useLogsDashboard: mocks.useLogsDashboard,
}))

const localTimestamp = (day: number, hour = 18) => new Date(2026, 10, day, hour, 38, 32).toISOString()

const makeLog = (overrides: Partial<RequestLog> = {}): RequestLog => ({
  id: 1,
  platform: 'claude',
  model: 'claude-sonnet-4-5',
  response_model: 'claude-sonnet-4-5',
  provider: 'Anthropic',
  session_id: 'session-1',
  http_code: 200,
  input_tokens: 12_345,
  output_tokens: 6_789,
  cache_create_tokens: 456,
  cache_read_tokens: 10_203,
  reasoning_tokens: 0,
  is_stream: true,
  is_fast: false,
  duration_sec: 8.37,
  ttft_sec: 0.82,
  created_at: localTimestamp(19),
  input_cost: 0.01,
  output_cost: 0.008,
  cache_create_cost: 0.0002,
  cache_read_cost: 0.0001,
  ephemeral_5m_cost: 0,
  ephemeral_1h_cost: 0,
  total_cost: 0.0184,
  has_pricing: true,
  cost_tier: 'low',
  ...overrides,
})

const pagedLogs = ref<RequestLog[]>([])
const page = ref(1)
const pageSize = ref(15)
const totalLogs = computed(() => pagedLogs.value.length)
const dashboard = {
  filters: reactive({
    platform: '',
    providerId: '',
    httpStatus: 'all',
    rangeKey: 'today',
    costTier: 'all',
  }),
  providerOptions: ref<LogProviderOption[]>([]),
  rangeOptions: ref([]),
  httpStatusOptions: ref([]),
  summaryStats: ref(null),
  pagedLogs,
  loading: ref(false),
  exporting: ref(false),
  page,
  pageSize,
  pageSizeOptions: [{ value: 15, label: '15' }],
  totalPages: computed(() => Math.max(1, Math.ceil(totalLogs.value / pageSize.value))),
  totalLogs,
  applyFilters: vi.fn(),
  manualRefresh: vi.fn(),
  nextPage: vi.fn(),
  prevPage: vi.fn(),
  updatePageSize: vi.fn(),
  exportCsv: vi.fn(),
}

const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
const blankPage = defineComponent({ template: '<div />' })

const mountPanel = async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/logs', component: blankPage },
      { path: '/logs/session', component: blankPage },
    ],
  })
  await router.push('/logs')
  await router.isReady()
  const wrapper = mount(RequestLogPanel, { global: { plugins: [router, i18n] } })
  return { wrapper, router }
}

beforeEach(() => {
  vi.clearAllMocks()
  dashboard.filters.platform = ''
  dashboard.filters.providerId = ''
  dashboard.providerOptions.value = []
  pagedLogs.value = [makeLog()]
  page.value = 1
  pageSize.value = 15
  mocks.useLogsDashboard.mockReturnValue(dashboard)
})

describe('provider filter', () => {
  // 选项按标识区分：不同平台的同名供应商分成两项，值是标识而不是名称。
  it('lists providers by id with their platform and marks removed ones', async () => {
    dashboard.providerOptions.value = [
      { provider_id: 'p-claude', platform: 'claude', name: 'Alpha', removed: false },
      { provider_id: 'p-codex', platform: 'codex', name: 'Alpha', removed: false },
      { provider_id: 'p-gone', platform: 'claude', name: 'Old', removed: true },
    ]
    const { wrapper } = await mountPanel()
    const select = wrapper.find('select[aria-label="Provider"]')
    const options = select.findAll('option').slice(1)
    expect(options.map((option) => option.attributes('value'))).toEqual(['p-claude', 'p-codex', 'p-gone'])
    expect(options[0].text()).toBe('Alpha · Claude Code')
    expect(options[1].text()).toBe('Alpha · Codex')
    expect(options[2].text()).toBe('Old (removed) · Claude Code')

    await select.setValue('p-codex')
    expect(dashboard.filters.providerId).toBe('p-codex')
    expect(dashboard.applyFilters).toHaveBeenCalled()
  })

  it('omits the platform label once a client is selected', async () => {
    dashboard.filters.platform = 'claude'
    dashboard.providerOptions.value = [{ provider_id: 'p-claude', platform: 'claude', name: 'Alpha', removed: false }]
    const { wrapper } = await mountPanel()
    const options = wrapper.find('select[aria-label="Provider"]').findAll('option').slice(1)
    expect(options.map((option) => option.text())).toEqual(['Alpha'])
  })
})

describe('request log table structure', () => {
  it('renders seven ordered columns and seven direct cells per request row', async () => {
    const { wrapper } = await mountPanel()
    const headers = wrapper.findAll('.logs-request-row--head [role="columnheader"]')
    expect(headers).toHaveLength(7)
    expect(headers[0].text()).toContain('Time / client')
    expect(headers[1].text()).toBe('Model / provider')
    expect(headers[2].text()).toBe('Latency')
    expect(headers[3].text()).toContain('Token usage')
    expect(headers[4].text()).toBe('Cost')
    expect(headers[5].text()).toBe('Result')
    expect(headers[6].text()).toBe('Session')

    const cells = Array.from(wrapper.find('.logs-request-row--data').element.children)
    expect(cells).toHaveLength(7)
    expect(cells.every((cell) => cell.getAttribute('role') === 'cell')).toBe(true)
  })

  it('uses a shared date heading and local time for same-day records', async () => {
    const { wrapper } = await mountPanel()
    const log = pagedLogs.value[0]
    const timeCell = wrapper.find('.logs-cell-time')

    expect(wrapper.find('.logs-time-heading-date').text()).toBe(formatLocalDate(log.created_at))
    expect(wrapper.find('.logs-cell-time-primary').text()).toBe('18:38:32')
    expect(wrapper.find('.logs-cell-time-secondary').text()).toBe('Claude Code')
    expect(timeCell.attributes('title')).toBe(formatLocalDateTime(log.created_at))
    expect(timeCell.attributes('aria-label')).toContain('Claude Code')
  })

  it('keeps full local timestamps visible when the page crosses dates', async () => {
    pagedLogs.value = [
      makeLog({ id: 1, created_at: localTimestamp(19) }),
      makeLog({ id: 2, created_at: localTimestamp(18) }),
    ]
    const { wrapper } = await mountPanel()

    expect(wrapper.find('.logs-time-heading-date').exists()).toBe(false)
    const times = wrapper.findAll('.logs-cell-time-primary').map((cell) => cell.text())
    expect(times).toEqual(pagedLogs.value.map((log) => formatLocalDateTime(log.created_at)))
  })
})

describe('request log row metrics and actions', () => {
  it('renders latency, four full Token values, tiered cost, and HTTP result', async () => {
    const { wrapper } = await mountPanel()
    const row = wrapper.find('.logs-request-row--data')

    expect(row.findAll('.logs-duration-label').map((label) => label.text())).toEqual(['Total', 'TTFT'])
    expect(row.findAll('.logs-duration-value').map((value) => value.text())).toEqual(['8.37 s', '0.82 s'])
    expect(row.findAll('.logs-token-label').map((label) => label.text())).toEqual([
      'Input', 'Output', 'Cache read', 'Cache write',
    ])
    expect(row.findAll('.logs-token-value').map((value) => value.text())).toEqual([
      (12_345).toLocaleString(),
      (6_789).toLocaleString(),
      (10_203).toLocaleString(),
      (456).toLocaleString(),
    ])
    expect(row.find('.logs-cell-cost').text()).toBe(formatUsdPrecise(0.0184))
    expect(row.find('.logs-cell-cost').classes()).toContain('token-cost-low')
    expect(row.find('.logs-result').text()).toBe('Success')
    expect(row.find('.logs-result').attributes('title')).toBe('HTTP 200')
  })

  it('preserves empty values, failure status, and each cost tier without coloring unpriced logs', async () => {
    pagedLogs.value = [
      makeLog({ id: 1, cost_tier: 'low' }),
      makeLog({ id: 2, cost_tier: 'medium', total_cost: 0.1 }),
      makeLog({ id: 3, cost_tier: 'high', total_cost: 0.8 }),
      makeLog({
        id: 4,
        cost_tier: 'high',
        has_pricing: false,
        http_code: 500,
        ttft_sec: 0,
        session_id: '',
      }),
    ]
    const { wrapper } = await mountPanel()
    const rows = wrapper.findAll('.logs-request-row--data')
    const costs = rows.map((row) => row.find('.logs-cell-cost'))

    expect(costs[0].classes()).toContain('token-cost-low')
    expect(costs[1].classes()).toContain('token-cost-medium')
    expect(costs[2].classes()).toContain('token-cost-high')
    expect(costs[3].text()).toBe('—')
    expect(costs[3].classes()).toContain('logs-cell-muted')
    expect(costs[3].classes()).not.toContain('token-cost-high')
    expect(rows[3].findAll('.logs-duration-value')[1].text()).toBe('—')
    expect(rows[3].find('.logs-result').text()).toBe('Failed')
    expect(rows[3].find('.logs-result').attributes('title')).toBe('HTTP 500')
    expect((rows[3].find('.logs-trace-button').element as HTMLButtonElement).disabled).toBe(true)
  })

  it('keeps the existing session trace route and source request query', async () => {
    const { wrapper, router } = await mountPanel()
    await wrapper.find('.logs-trace-button').trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.path).toBe('/logs/session')
    expect(router.currentRoute.value.query).toEqual({
      platform: 'claude',
      session: 'session-1',
      request: '1',
    })
  })
})
