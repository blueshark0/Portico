import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import SessionIndex from '../src/components/Session/Index.vue'
import SessionTrace from '../src/components/Logs/SessionTrace.vue'
import appRouter from '../src/router'
import type { RequestLog } from '../src/services/logs'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  list: vi.fn(),
  trace: vi.fn(),
  unbind: vi.fn(),
}))

vi.mock('../src/services/sessions', () => ({
  fetchPlatformSessions: api.list,
  fetchSessionRequestLogs: api.trace,
  unbindSession: api.unbind,
}))

const rawSessionId = JSON.stringify({ user_id: 'user_123', session_id: 'claude-session-uuid' })
const page = defineComponent({ template: '<div />' })
const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })

const makeLog = (id: number, createdAt: string): RequestLog => ({
  id,
  platform: 'claude',
  model: id === 2 ? 'newest-model' : 'older-model',
  response_model: '',
  provider: 'Provider',
  session_id: rawSessionId,
  http_code: 200,
  input_tokens: 100,
  output_tokens: 20,
  cache_create_tokens: 0,
  cache_read_tokens: 0,
  reasoning_tokens: 0,
  is_stream: true,
  is_fast: false,
  duration_sec: 1.2,
  ttft_sec: 0.2,
  created_at: createdAt,
  input_cost: 0.01,
  output_cost: 0.01,
  cache_create_cost: 0,
  cache_read_cost: 0,
  ephemeral_5m_cost: 0,
  ephemeral_1h_cost: 0,
  total_cost: 0.02,
  has_pricing: true,
  cost_tier: 'low',
})

const newestLog = makeLog(2, '2026-11-06T10:00:00Z')
const olderLog = makeLog(1, '2026-11-05T10:00:00Z')

const makeRouter = async (path: string) => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/sessions', component: page, meta: { nav: 'sessions' } },
      { path: '/sessions/trace', component: SessionTrace, meta: { nav: 'sessions', crumb: 'sessionTrace' } },
      { path: '/logs', component: page, meta: { nav: 'logs' } },
      { path: '/logs/session', component: SessionTrace, meta: { nav: 'logs', crumb: 'sessionTrace' } },
    ],
  })
  await router.push(path)
  await router.isReady()
  return router
}

const mountTrace = async (path: string) => {
  const router = await makeRouter(path)
  const wrapper = mount(SessionTrace, { global: { plugins: [router, i18n] } })
  await flushPromises()
  return { router, wrapper }
}

beforeEach(() => {
  api.list.mockReset().mockImplementation(async (platform: string) => platform === 'claude' ? [{
    platform,
    session_id: rawSessionId,
    provider_name: 'Provider',
    last_success_at: newestLog.created_at,
    created_at: olderLog.created_at,
    requests: 2,
    input_tokens: 200,
    output_tokens: 40,
    total_cost: 0.04,
    models: ['older-model', 'newest-model'],
    title: 'A readable Claude session title',
    project_name: 'metadata-project',
    git_branch: 'metadata-branch',
  }] : [])
  api.trace.mockReset().mockResolvedValue([newestLog, olderLog])
  api.unbind.mockReset().mockResolvedValue(undefined)
})

describe('session-management trace entry', () => {
  it('renders Claude prompt metadata without models or a UUID copy control', async () => {
    const router = await makeRouter('/sessions')
    const wrapper = mount(SessionIndex, { global: { plugins: [router, i18n] } })
    await flushPromises()

    expect(wrapper.find('.sess-id').text()).toBe('A readable Claude session title')
    expect(wrapper.find('.sess-sub').text()).toContain('metadata-project · metadata-branch')
    expect(wrapper.find('.sess-sub').text()).not.toContain('newest-model')
    expect(wrapper.find('.sess-sub').text()).not.toContain('older-model')
    expect(wrapper.find('.sess-uuid').exists()).toBe(false)
    expect(wrapper.find('.sess-search-icon').exists()).toBe(true)
    expect(wrapper.find('.sess-search').attributes('placeholder')).toBe('Search sessions')
    wrapper.unmount()
  })

  it('searches Claude title, project and branch metadata', async () => {
    const router = await makeRouter('/sessions')
    const wrapper = mount(SessionIndex, { global: { plugins: [router, i18n] } })
    await flushPromises()
    for (const keyword of ['readable Claude', 'metadata-project', 'metadata-branch']) {
      await wrapper.find('.sess-search').setValue(keyword)
      expect(wrapper.findAll('.sess-row')).toHaveLength(1)
    }
    await wrapper.find('.sess-search').setValue('not-in-any-session')
    expect(wrapper.findAll('.sess-row')).toHaveLength(0)
    wrapper.unmount()
  })

  it('falls back to the full UUID when no Claude title is available', async () => {
    api.list.mockImplementation(async (platform: string) => platform === 'claude' ? [{
      platform,
      session_id: rawSessionId,
      provider_name: 'Provider',
      last_success_at: newestLog.created_at,
      created_at: olderLog.created_at,
      requests: 0,
      input_tokens: 0,
      output_tokens: 0,
      total_cost: 0,
      models: [],
      title: '',
      project_name: '',
      git_branch: '',
    }] : [])
    const router = await makeRouter('/sessions')
    const wrapper = mount(SessionIndex, { global: { plugins: [router, i18n] } })
    await flushPromises()
    expect(wrapper.find('.sess-id').text()).toBe('claude-session-uuid')
    expect(wrapper.find('.sess-uuid').exists()).toBe(false)
    wrapper.unmount()
  })

  it('navigates with the raw Claude session ID and no source request', async () => {
    const router = await makeRouter('/sessions')
    const wrapper = mount(SessionIndex, { global: { plugins: [router, i18n] } })
    await flushPromises()

    await wrapper.find('.sess-chevron').trigger('click')
    const actions = wrapper.findAll('.cs-menu-item')
    expect(actions).toHaveLength(2)
    expect(actions[0].text()).toBe('Trace session')
    expect(actions[1].classes()).toContain('cs-menu-item--danger')

    await actions[0].trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/sessions/trace')
    expect(router.currentRoute.value.query).toEqual({ platform: 'claude', session: rawSessionId })
    expect(api.unbind).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('registers trace breadcrumbs under both owning sections', () => {
    expect(appRouter.resolve('/sessions/trace').meta).toMatchObject({ nav: 'sessions', crumb: 'sessionTrace' })
    expect(appRouter.resolve('/logs/session').meta).toMatchObject({ nav: 'logs', crumb: 'sessionTrace' })
  })
})

describe('session trace source and navigation', () => {
  it('selects the newest request without a source badge when request is omitted', async () => {
    const { wrapper } = await mountTrace(`/sessions/trace?platform=claude&session=${encodeURIComponent(rawSessionId)}`)

    expect(api.trace).toHaveBeenCalledExactlyOnceWith('claude', rawSessionId)
    expect(wrapper.find('.trace-source-entry').exists()).toBe(false)
    expect(wrapper.find('.trace-source-id').text()).toContain('#2')
    expect(wrapper.findAll('.trace-request-row')).toHaveLength(1)
    expect(wrapper.find('.trace-request-row').text()).toContain('newest-model')
    wrapper.unmount()
  })

  it('keeps a valid request-log source as the selection and day anchor', async () => {
    const { wrapper } = await mountTrace(`/logs/session?platform=claude&session=${encodeURIComponent(rawSessionId)}&request=1`)

    expect(wrapper.find('.trace-source-entry').exists()).toBe(true)
    expect(wrapper.find('.trace-source-id').text()).toContain('#1')
    expect(wrapper.findAll('.trace-request-row')).toHaveLength(1)
    expect(wrapper.find('.trace-request-row').text()).toContain('older-model')
    wrapper.unmount()
  })

  it('falls back to the newest request when the source request is unmatched', async () => {
    const { wrapper } = await mountTrace(`/logs/session?platform=claude&session=${encodeURIComponent(rawSessionId)}&request=999`)

    expect(wrapper.find('.trace-source-entry').exists()).toBe(false)
    expect(wrapper.find('.trace-source-id').text()).toContain('#2')
    expect(wrapper.find('.trace-request-row').text()).toContain('newest-model')
    wrapper.unmount()
  })

  it('returns each entry context to its owning list on direct load', async () => {
    const sessions = await mountTrace(`/sessions/trace?platform=claude&session=${encodeURIComponent(rawSessionId)}`)
    await sessions.wrapper.find('.trace-back').trigger('click')
    await flushPromises()
    expect(sessions.router.currentRoute.value.path).toBe('/sessions')
    sessions.wrapper.unmount()

    const logs = await mountTrace(`/logs/session?platform=claude&session=${encodeURIComponent(rawSessionId)}&request=1`)
    await logs.wrapper.find('.trace-back').trigger('click')
    await flushPromises()
    expect(logs.router.currentRoute.value.path).toBe('/logs')
    expect(logs.router.currentRoute.value.query).toEqual({ view: 'requests' })
    logs.wrapper.unmount()
  })
})

it('keeps neutral responses out of both counters and filters while displaying every request', async () => {
  api.trace.mockResolvedValueOnce([
    { ...newestLog, id: 6, http_code: 300, has_pricing: false, ttft_sec: 0, duration_sec: 10 },
    { ...newestLog, id: 5, http_code: 399 },
    { ...newestLog, id: 4, http_code: 400 },
    { ...newestLog, id: 3, http_code: 299, cache_read_tokens: 12 },
    newestLog,
    { ...olderLog, http_code: 199 },
  ])
  const { wrapper } = await mountTrace('/logs/session?platform=claude&session=trace')
  try {
    const metrics = () => wrapper.findAll('.trace-metric-value').map((metric) => metric.text())
    const codes = () => wrapper.findAll('.trace-status').map((badge) => badge.text())
    expect(metrics()).toEqual(['5', '40.0%', '20.0%', '20.0%'])
    const first = wrapper.get('.trace-request-row')
    expect(first.get('.trace-status').classes()).toContain('cs-pill--danger')
    expect(first.get('.trace-time').classes()).not.toContain('trace-time--failure')
    expect(first.get('.trace-ttft').text()).toBe('—')
    expect(first.get('.trace-request-cost').text()).toBe('—')
    expect(wrapper.findAll('.trace-source-metrics strong').map((cell) => cell.text())).toEqual(['—', '—', '10.0 s'])
    await wrapper.get('.trace-range-tab--full').trigger('click')
    expect(metrics()).toEqual(['6', '33.3%', '16.7%', '16.7%'])
    expect(codes()).toEqual(['300', '399', '400', '299', '200', '199'])
    await wrapper.get('.trace-status-filter').setValue('failed')
    expect(codes()).toEqual(['400'])
    await wrapper.get('.trace-status-filter').setValue('success')
    expect(codes()).toEqual(['299', '200'])
    await wrapper.get('.trace-request-row').trigger('click')
    expect(wrapper.findAll('.trace-source-metrics strong').map((cell) => cell.text())).toEqual(['$0.0200', '0.20 s', '1.20 s'])
  } finally {
    wrapper.unmount()
  }
})
