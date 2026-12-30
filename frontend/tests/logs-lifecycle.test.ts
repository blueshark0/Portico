import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { useLogsDashboard } from '../src/components/Logs/useLogsDashboard'
import * as toast from '../src/utils/toast'

const api = vi.hoisted(() => ({ list: vi.fn(), exportLogs: vi.fn(), stats: vi.fn(), providers: vi.fn() }))
vi.mock('../src/services/logs', () => ({
  DEFAULT_LOG_RANGE: 'today', DEFAULT_LOG_HTTP_STATUS: 'success', DEFAULT_LOG_PAGE_SIZE: 15,
  LOG_RANGE_OPTIONS: ['today', 'last7days'], LOG_PAGE_SIZE_OPTIONS: [15],
  normalizeLogPageSize: (n: number) => n, normalizeLogRangeKey: (s: string) => s,
  fetchRequestLogs: api.list, fetchRequestLogsForExport: api.exportLogs, fetchLogStats: api.stats, fetchLogProviders: api.providers,
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => { resolve = done })
  return { promise, resolve }
}
const emptyPage = { items: [], total: 0, page: 1, page_size: 15 }
function harness() {
  let state!: ReturnType<typeof useLogsDashboard>
  const wrapper = mount(defineComponent({ setup() {
    state = useLogsDashboard({ t: ((key: string) => key) as never })
    return () => h('div')
  } }))
  return { wrapper, state }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  api.list.mockReset().mockResolvedValue(emptyPage)
  api.exportLogs.mockReset().mockResolvedValue([])
  api.stats.mockReset().mockResolvedValue(null)
  api.providers.mockReset().mockResolvedValue([])
})
afterEach(() => { vi.useRealTimers() })

describe('request-log page lifecycle', () => {
  it('ignores late data and does not leak resources when unmounted during loading', async () => {
    const add = vi.spyOn(document, 'addEventListener')
    for (let i = 0; i < 10; i++) {
      const pending = deferred<typeof emptyPage>()
      api.list.mockReturnValueOnce(pending.promise)
      const { wrapper, state } = harness()
      wrapper.unmount()
      pending.resolve({ ...emptyPage, total: 99 })
      await flushPromises()
      expect(state.totalLogs.value).toBe(0)
    }
    expect(vi.getTimerCount()).toBe(0)
    expect(add.mock.calls.filter(([name]) => name === 'visibilitychange')).toHaveLength(0)
    await vi.advanceTimersByTimeAsync(60000)
    expect(api.list).toHaveBeenCalledTimes(10)
  })
  it('cleans up after loading and pauses requests while hidden', async () => {
    const remove = vi.spyOn(document, 'removeEventListener')
    const { wrapper } = harness()
    await flushPromises()
    expect(vi.getTimerCount()).toBe(1)
    await vi.advanceTimersByTimeAsync(30000)
    expect(api.list).toHaveBeenCalledTimes(2)
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(api.list).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    expect(vi.getTimerCount()).toBe(0)
    expect(remove.mock.calls.some(([name]) => name === 'visibilitychange')).toBe(true)
  })
  it('cleans up when the initial request fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    api.list.mockRejectedValueOnce(new Error('unavailable'))
    const { wrapper } = harness()
    await flushPromises()
    wrapper.unmount()
    expect(vi.getTimerCount()).toBe(0)
  })
})

describe('request-log CSV export', () => {
  it('fetches once without paging and still downloads after leaving the page', async () => {
    const createUrl = vi.fn(() => 'blob:export')
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: createUrl, revokeObjectURL: vi.fn() }))
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const { wrapper, state } = harness()
    await flushPromises()
    api.list.mockClear()
    const pending = deferred<unknown[]>()
    api.exportLogs.mockReturnValueOnce(pending.promise)
    const exporting = state.exportCsv()
    wrapper.unmount()
    pending.resolve([{ id: 1, created_at: '2026-11-06 10:00:00', platform: 'claude' }])
    await exporting
    expect(api.exportLogs).toHaveBeenCalledTimes(1)
    expect(api.list).not.toHaveBeenCalled()
    expect(createUrl).toHaveBeenCalledTimes(1)
    expect(click).toHaveBeenCalledTimes(1)
    expect(state.exporting.value).toBe(false)
    vi.unstubAllGlobals()
  })
})

describe('request-log CSV pricing columns', () => {
  // 核对历史费用需要请求写入时的计价状态和来源。
  it('appends has_pricing, pricing_kind and pricing_key', async () => {
    let blob: Blob | undefined
    vi.stubGlobal('URL', Object.assign(URL, {
      createObjectURL: vi.fn((value: Blob) => { blob = value; return 'blob:export' }),
      revokeObjectURL: vi.fn(),
    }))
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const { state } = harness()
    await flushPromises()
    api.exportLogs.mockResolvedValueOnce([
      { id: 7, created_at: '2026-11-06 10:00:00', platform: 'claude', provider: 'Kimi', model: 'kimi-for-coding', session_id: 's', http_code: 200, ttft_sec: 0, duration_sec: 1, input_tokens: 10, output_tokens: 2, cache_create_tokens: 0, cache_read_tokens: 0, reasoning_tokens: 0, total_cost: 0, has_pricing: false, pricing_kind: 'none', pricing_key: '' },
      { id: 8, created_at: '2026-11-06 10:01:00', platform: 'claude', provider: 'Kimi', model: 'claude-sonnet-4-5-20251001', session_id: 's', http_code: 200, ttft_sec: 0.5, duration_sec: 2, input_tokens: 10, output_tokens: 2, cache_create_tokens: 0, cache_read_tokens: 0, reasoning_tokens: 0, total_cost: 0.0001, has_pricing: true, pricing_kind: 'estimated', pricing_key: 'claude-sonnet-4-5' },
    ])
    await state.exportCsv()
    const [header, unpriced, estimated] = (await blob!.text()).split('\n')
    expect(header.endsWith(',total_cost,has_pricing,pricing_kind,pricing_key')).toBe(true)
    expect(unpriced.endsWith(',0,0,none,')).toBe(true)
    expect(estimated.endsWith(',0.0001,1,estimated,claude-sonnet-4-5')).toBe(true)
    vi.unstubAllGlobals()
  })
})

describe('request-log provider filter', () => {
  it('filters by provider id and clears a selection whose provider is gone', async () => {
    api.providers.mockResolvedValue([{ provider_id: 'p-1', platform: 'claude', name: 'Alpha', removed: false }])
    const { wrapper, state } = harness()
    await flushPromises()

    state.filters.providerId = 'p-1'
    await state.applyFilters()
    await flushPromises()
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ providerId: 'p-1' }))
    expect(api.stats).toHaveBeenLastCalledWith(expect.objectContaining({ providerId: 'p-1' }))

    // 换平台后即使供应商同名，也不能沿用旧筛选。
    api.providers.mockResolvedValue([{ provider_id: 'p-2', platform: 'codex', name: 'Alpha', removed: false }])
    state.filters.platform = 'codex'
    await flushPromises()
    expect(state.filters.providerId).toBe('')
    wrapper.unmount()
  })
})

describe('request-log refresh and filters', () => {
  it('coalesces refreshes while pending and uses the latest filters for the page, summary and export', async () => {
    const pending = deferred<typeof emptyPage>()
    api.list.mockReturnValueOnce(pending.promise)
    api.providers.mockResolvedValue([{ provider_id: 'p-1', platform: 'claude' }])
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const notify = vi.spyOn(toast, 'showToast').mockImplementation(() => {})
    const { state, wrapper } = harness()
    try {
      state.filters.platform = 'claude'
      await flushPromises()
      state.manualRefresh()
      state.updatePageSize()
      const filters = { platform: 'claude', providerId: 'p-1', rangeKey: 'last7days', costTier: 'high', httpStatus: 'failed' }
      Object.assign(state.filters, filters)
      const applied = state.applyFilters()
      expect(api.list).toHaveBeenCalledTimes(1)
      pending.resolve(emptyPage)
      await applied
      expect(api.list).toHaveBeenCalledTimes(2)
      expect(api.list).toHaveBeenLastCalledWith({ ...filters, page: 1, pageSize: 15 })
      expect(api.stats).toHaveBeenLastCalledWith(filters)
      await state.exportCsv()
      expect(api.exportLogs).toHaveBeenCalledExactlyOnceWith(filters)
      expect(notify).toHaveBeenCalledExactlyOnceWith('logsPage.messages.exported')
    } finally {
      wrapper.unmount()
    }
  })

  it('skips polling during a request and reloads the last page if the result shrinks', async () => {
    api.list.mockResolvedValueOnce({ ...emptyPage, total: 45 })
    const { state, wrapper } = harness()
    try {
      await flushPromises()
      const pending = deferred<typeof emptyPage>()
      api.list.mockReturnValueOnce(pending.promise)
      state.nextPage()
      await vi.advanceTimersByTimeAsync(30000)
      pending.resolve({ ...emptyPage, page: 2, total: 45 })
      await flushPromises()
      expect(api.list).toHaveBeenCalledTimes(2)
      api.list.mockResolvedValue({ ...emptyPage, total: 12 })
      state.manualRefresh()
      await flushPromises()
      expect(api.list.mock.calls.map(([query]) => query.page)).toEqual([1, 2, 2, 1])
      expect(state.page.value).toBe(1)
      expect(state.totalPages.value).toBe(1)
    } finally {
      wrapper.unmount()
    }
  })
})
