import { expect, it, vi } from 'vitest'
import { fetchLogStats, fetchRequestLogs, fetchRequestLogsForExport } from '../src/services/logs'

const api = vi.hoisted(() => ({
  ListRequestLogs: vi.fn(),
  ExportRequestLogs: vi.fn(),
  StatsSince: vi.fn(),
}))
vi.mock('../bindings/portico/internal/interfaces/wails/observabilityfacade', () => api)

it.each([
  { name: 'default', query: undefined, filters: ['', '', 'today', 'all', 'all'], page: [1, 15] },
  {
    name: 'filtered',
    query: { platform: 'codex', providerId: 'p2', rangeKey: 'last7days', costTier: 'high', httpStatus: 'failed', page: 3.9, pageSize: 50 },
    filters: ['codex', 'p2', 'last7days', 'high', 'failed'],
    page: [3, 50],
  },
  {
    name: 'unknown',
    query: { rangeKey: '?', costTier: '?', httpStatus: '?', page: -3, pageSize: 1 },
    filters: ['', '', 'today', 'all', 'all'],
    page: [1, 15],
  },
])('passes the same $name filters to Wails and paginates only the list', async ({ query, filters, page }) => {
  const input = query as Parameters<typeof fetchRequestLogs>[0]
  const logs = { items: [], total: 0 }
  const stats = { requests: 0 }
  api.ListRequestLogs.mockResolvedValueOnce(logs)
  api.ExportRequestLogs.mockResolvedValueOnce(logs.items)
  api.StatsSince.mockResolvedValueOnce(stats)
  await expect(fetchRequestLogs(input)).resolves.toBe(logs)
  await expect(fetchRequestLogsForExport(input)).resolves.toBe(logs.items)
  await expect(fetchLogStats(input)).resolves.toBe(stats)
  expect(api.ListRequestLogs).toHaveBeenLastCalledWith(...filters, ...page)
  expect(api.ExportRequestLogs).toHaveBeenLastCalledWith(...filters)
  expect(api.StatsSince).toHaveBeenLastCalledWith(...filters)
})
