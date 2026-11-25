import { defineComponent, h, nextTick, ref, type Ref } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { useAccountUsage } from '../src/components/AccountUsage/useAccountUsage'
import type { DirectoryEntry } from '../src/components/Providers/useProviderDirectory'
import type { ProviderRecord } from '../src/services/routing'
import type {
  AccountUsageQuery,
  AccountUsageSnapshot,
} from '../src/services/accountUsage'

vi.mock('../bindings/portico/internal/interfaces/wails/accountusagefacade', () => ({
  QueryAccountUsage: vi.fn(),
}))

const snapshot = (usedRatio = 0.3225): AccountUsageSnapshot => ({
  fetchedAt: '2026-11-23T06:32:00Z',
  summaryMetricId: 'window_5h',
  ratios: [{ id: 'window_5h', usedRatio, resetAt: '2026-11-23T10:30:00Z' }],
  counters: [{
    id: 'request_count', used: 760, remaining: 1240, limit: 2000,
    unit: 'requests', windowDuration: 5, windowTimeUnit: 'HOUR',
  }],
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

const directoryEntry = (value = provider()): DirectoryEntry => ({
  platform: 'claude', platformLabel: 'Claude Code', provider: value,
})

const deferred = <T,>() => {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

const mountUsage = (entry: Ref<DirectoryEntry>, query: AccountUsageQuery) => {
  let usage!: ReturnType<typeof useAccountUsage>
  const wrapper = mount(defineComponent({
    setup() {
      usage = useAccountUsage(entry, query)
      return () => h('div')
    },
  }))
  return { usage, wrapper }
}

describe('account usage explicit query state machine', () => {
  it('does not query on mount/view/close and prevents double-click requests', async () => {
    const pending = deferred<Awaited<ReturnType<AccountUsageQuery>>>()
    const query = vi.fn<AccountUsageQuery>(() => pending.promise)
    const { usage, wrapper } = mountUsage(ref(directoryEntry()), query)

    expect(query).not.toHaveBeenCalled()
    usage.openDetails()
    expect(usage.dialogOpen.value).toBe(false)
    expect(query).not.toHaveBeenCalled()

    const action = usage.entryAction()
    expect(query).toHaveBeenCalledTimes(1)
    expect(usage.dialogOpen.value).toBe(true)
    expect(usage.status.value).toBe('loading')
    usage.entryAction()
    void usage.query()
    expect(query).toHaveBeenCalledTimes(1)

    usage.closeDialog()
    expect(usage.dialogOpen.value).toBe(false)
    pending.resolve({ snapshot: snapshot() })
    await action
    expect(usage.status.value).toBe('success')
    expect(usage.snapshot.value?.ratios[0].usedRatio).toBe(0.3225)

    usage.openDetails()
    expect(usage.dialogOpen.value).toBe(true)
    expect(query).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('ignores late success and finally from an older provider identity', async () => {
    const first = deferred<Awaited<ReturnType<AccountUsageQuery>>>()
    const second = deferred<Awaited<ReturnType<AccountUsageQuery>>>()
    const query = vi.fn<AccountUsageQuery>()
      .mockImplementationOnce(() => first.promise)
      .mockImplementationOnce(() => second.promise)
    const entry = ref(directoryEntry())
    const { usage, wrapper } = mountUsage(entry, query)

    const oldRequest = usage.query()
    entry.value = directoryEntry(provider({
      id: 'p2',
      apiKeys: [{ id: 'second', value: 'sk-second', note: '' }],
      activeApiKeyId: 'second',
    }))
    await nextTick()
    expect(usage.status.value).toBe('idle')
    expect(usage.dialogOpen.value).toBe(false)
    expect(usage.snapshot.value).toBeNull()

    const newRequest = usage.query()
    expect(usage.pending.value).toBe(true)
    first.resolve({ snapshot: snapshot(0.9) })
    await oldRequest
    expect(usage.pending.value).toBe(true)
    expect(usage.snapshot.value).toBeNull()
    expect(usage.dialogOpen.value).toBe(true)

    second.resolve({ snapshot: snapshot(0.4) })
    await newRequest
    expect(usage.pending.value).toBe(false)
    expect(usage.snapshot.value?.ratios[0].usedRatio).toBe(0.4)
    wrapper.unmount()
  })

  it('ignores a late failure after the new identity has already succeeded', async () => {
    const first = deferred<Awaited<ReturnType<AccountUsageQuery>>>()
    const second = deferred<Awaited<ReturnType<AccountUsageQuery>>>()
    const query = vi.fn<AccountUsageQuery>()
      .mockImplementationOnce(() => first.promise)
      .mockImplementationOnce(() => second.promise)
    const entry = ref(directoryEntry())
    const { usage, wrapper } = mountUsage(entry, query)

    const oldRequest = usage.query()
    entry.value = directoryEntry(provider({
      id: 'p2',
      apiKeys: [{ id: 'second', value: 'sk-second', note: '' }],
      activeApiKeyId: 'second',
    }))
    await nextTick()
    const newRequest = usage.query()
    second.resolve({ snapshot: snapshot(0.4) })
    await newRequest

    first.reject(new Error('late failure'))
    await oldRequest
    expect(usage.status.value).toBe('success')
    expect(usage.errorCode.value).toBe('')
    expect(usage.pending.value).toBe(false)
    expect(usage.snapshot.value?.ratios[0].usedRatio).toBe(0.4)
    wrapper.unmount()
  })

  it('clears a successful snapshot when the active key value changes', async () => {
    const query = vi.fn<AccountUsageQuery>().mockResolvedValue({ snapshot: snapshot() })
    const entry = ref(directoryEntry())
    const { usage, wrapper } = mountUsage(entry, query)
    await usage.query()
    expect(usage.snapshot.value).not.toBeNull()

    entry.value.provider.apiKeys![0].value = 'sk-edited'
    await nextTick()
    expect(usage.snapshot.value).toBeNull()
    expect(usage.dialogOpen.value).toBe(false)
    expect(usage.status.value).toBe('idle')
    expect(query).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('keeps the previous snapshot after a refresh failure', async () => {
    const query = vi.fn<AccountUsageQuery>()
      .mockResolvedValueOnce({ snapshot: snapshot() })
      .mockResolvedValueOnce({ errorCode: 'timeout' })
    const { usage, wrapper } = mountUsage(ref(directoryEntry()), query)
    await usage.query()
    const previous = usage.snapshot.value

    await usage.query()
    expect(query).toHaveBeenCalledTimes(2)
    expect(usage.status.value).toBe('error')
    expect(usage.errorCode.value).toBe('timeout')
    expect(usage.snapshot.value).toBe(previous)

    usage.openDetails()
    expect(query).toHaveBeenCalledTimes(2)
    expect(usage.dialogOpen.value).toBe(true)
    wrapper.unmount()
  })

  it('maps rejected requests to a safe error and preserves no fake metrics', async () => {
    const query = vi.fn<AccountUsageQuery>().mockRejectedValue(new Error('secret upstream body'))
    const { usage, wrapper } = mountUsage(ref(directoryEntry()), query)
    await usage.query()
    expect(usage.status.value).toBe('error')
    expect(usage.errorCode.value).toBe('network')
    expect(usage.snapshot.value).toBeNull()
    wrapper.unmount()
  })

  it('distinguishes an empty successful response', async () => {
    const query = vi.fn<AccountUsageQuery>().mockResolvedValue({
      snapshot: { fetchedAt: '2026-11-23T06:32:00Z', ratios: [], counters: [] },
    })
    const { usage, wrapper } = mountUsage(ref(directoryEntry()), query)
    await usage.query()
    expect(usage.status.value).toBe('empty')
    expect(usage.errorCode.value).toBe('')
    wrapper.unmount()
  })

  it('never queries no-key or unsupported providers', async () => {
    const query = vi.fn<AccountUsageQuery>()
    const noKey = mountUsage(ref(directoryEntry(provider({ apiKeys: [], apiKey: 'stale' }))), query)
    await noKey.usage.query()
    expect(noKey.usage.status.value).toBe('no-key')
    expect(noKey.usage.dialogOpen.value).toBe(false)
    noKey.wrapper.unmount()

    const unsupported = mountUsage(ref(directoryEntry(provider({ apiUrl: 'https://api.moonshot.cn/anthropic' }))), query)
    await unsupported.usage.query()
    expect(unsupported.usage.supported.value).toBe(false)
    expect(query).not.toHaveBeenCalled()
    unsupported.wrapper.unmount()
  })
})
