import { skillHandlers } from './skills'
import { pluginHandlers } from './plugins'
import { setTransport } from '@wailsio/runtime'
import {
  mockAppLogEntries,
  mockCustomPrices,
  mockPricingCandidates,
  mockPricingTable,
  mockAccountUsageSnapshot,
  mockMcpInjection,
  mockMcpServers,
  mockMcpTools,
  mockPreferences,
  mockProfiles,
  mockProviderView,
  mockProxyStatus,
  mockRemoteSnapshotMeta,
  mockRequestLogs,
  mockSessions,
  mockSyncSettings,
  dayKey,
  utcString,
} from './demoData'

const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value))

const delay = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

const inRange = (createdAt: string, rangeKey: string): boolean => {
  const today = dayKey(new Date().toISOString())
  const key = dayKey(createdAt)
  if (rangeKey === 'today') return key === today
  const cutoff = new Date(Date.now() - (rangeKey === 'last3days' ? 2 : 6) * 24 * 60 * 60 * 1000)
  return key >= dayKey(cutoff.toISOString())
}

// 供应商改名后显示新名称，删除后保留日志中的名称快照。
const withCurrentProviderNames = (logs: typeof mockRequestLogs) =>
  clone(logs).map((log) => {
    const view = mockProviderView(log.platform, log.provider_id)
    return view.provider_removed ? log : { ...log, provider: view.provider_name }
  })

const filterLogs = (
  logs: typeof mockRequestLogs,
  platform: string,
  providerID: string,
  rangeKey: string,
  costTier: string,
  httpStatus: string,
) =>
  logs.filter(
    (log) =>
      (!platform || log.platform === platform) &&
      (!providerID || log.provider_id === providerID) &&
      inRange(log.created_at, rangeKey || 'last7days') &&
      (!costTier || costTier === 'all' || log.cost_tier === costTier) &&
      (!httpStatus ||
        httpStatus === 'all' ||
        (httpStatus === 'success' ? log.http_code < 400 : log.http_code >= 400)),
  )

const hasTokens = (log: (typeof mockRequestLogs)[number]) =>
  log.input_tokens + log.output_tokens + log.cache_read_tokens + log.cache_create_tokens > 0

const statsOf = (logs: typeof mockRequestLogs) => {
  const ok = logs.filter((l) => l.http_code < 400)
  return {
    total_requests: logs.length,
    input_tokens: logs.reduce((s, l) => s + l.input_tokens, 0),
    output_tokens: logs.reduce((s, l) => s + l.output_tokens, 0),
    reasoning_tokens: logs.reduce((s, l) => s + l.reasoning_tokens, 0),
    cache_create_tokens: 0,
    cache_read_tokens: logs.reduce((s, l) => s + l.cache_read_tokens, 0),
    cost_total: Number(logs.reduce((s, l) => s + l.total_cost, 0).toFixed(6)),
    unpriced_requests: logs.filter((l) => !l.has_pricing && hasTokens(l)).length,
    estimated_requests: logs.filter((l) => l.pricing_kind === 'estimated' && hasTokens(l)).length,
    failed_requests: logs.length - ok.length,
    cache_hit_requests: logs.filter((l) => l.cache_read_tokens > 0).length,
    avg_duration_sec: logs.length
      ? Number((ok.reduce((s, l) => s + l.duration_sec, 0) / logs.length).toFixed(1))
      : 0,
  }
}

const seriesOf = (logs: typeof mockRequestLogs) => {
  const byDay = new Map<string, typeof logs>()
  logs.forEach((log) => {
    const key = dayKey(log.created_at)
    byDay.set(key, [...(byDay.get(key) ?? []), log])
  })
  return [...byDay.entries()]
    .sort(([a], [b]) => (a < b ? -1 : 1))
    .map(([day, dayLogs]) => {
      const base = statsOf(dayLogs)
      return {
        day,
        total_requests: base.total_requests,
        input_tokens: base.input_tokens,
        output_tokens: base.output_tokens,
        reasoning_tokens: base.reasoning_tokens,
        cache_create_tokens: base.cache_create_tokens,
        cache_read_tokens: base.cache_read_tokens,
        total_cost: base.cost_total,
      }
    })
}

const mockProviderFor = (platform: string, providerID: string) => {
  const profile = mockProfiles.find((item) => item.platform === platform)
  const provider = profile?.providers.find((item) => item.id === providerID)
  if (!profile || !provider) throw new Error('provider not found (demo)')
  return { profile, provider }
}

const mockProviderID = () =>
  globalThis.crypto?.randomUUID?.() ?? `demo-${Date.now().toString(16)}-${Math.random().toString(16).slice(2)}`

const syncMockActiveMapping = (provider: any) => {
  provider.modelMappingSchemes ??= []
  const active = provider.modelMappingSchemes.find(
    (scheme: any) => scheme.name === provider.activeModelMappingScheme,
  )
  provider.modelMapping = active ? clone(active.mapping) : {}
}

let catalogRevision = 1
let catalogFingerprint = ''

const mockMcpAuthorized = new Set<number>()

const cloudVersions = [mockRemoteSnapshotMeta]
const localBackups: typeof cloudVersions = []
const demoVersion = () => ({
  ...mockRemoteSnapshotMeta,
  id: 'demo-' + Date.now().toString(16).padEnd(64, '0'),
  updatedAt: new Date().toISOString(),
})
const selectedVersion = (request: { action: string; version: string }) => {
  const versions = request.action === 'rollback' ? localBackups : cloudVersions
  return versions.find(v => v.id === request.version) ?? versions[0]
}

// 键为 Wails 生成的绑定方法 ID。未模拟的方法返回 null。
const handlers: Record<number, (...args: any[]) => any> = {
  ...skillHandlers,
  ...pluginHandlers,
  // accountusagefacade 只模拟配额查询，不访问供应商。
  3666572371: async (platform: string, providerID: string) => {
    const { provider } = mockProviderFor(platform, providerID)
    let official = false
    try {
      const parsed = new URL(provider.apiUrl)
      official = parsed.protocol === 'https:' && parsed.hostname === 'api.kimi.com'
    } catch { /* 无效地址按不支持查询处理。 */ }
    if (!official) return { errorCode: 'unsupported_provider' }
    const keys = provider.apiKeys !== undefined
      ? provider.apiKeys
      : provider.apiKey ? [{ id: 'legacy', value: provider.apiKey, note: '' }] : []
    const activeKey = keys.find((key) => key.id === provider.activeApiKeyId) ?? keys[0]
    if (!activeKey?.value?.trim()) return { errorCode: 'no_api_key' }
    await delay(650)
    if (activeKey.id.includes('spare')) return { errorCode: 'network' }
    return {
      snapshot: mockAccountUsageSnapshot(activeKey.id.includes('team') ? 'old' : 'new'),
    }
  },

  // routingfacade
  3055782468: () => clone(mockPreferences),
  2279184234: () => null, // ResetUpstreamConnections
  2684023907: (preferences: any) => {
    Object.assign(mockPreferences, preferences)
    return clone(mockPreferences)
  },
  1587903684: (platform: string) => {
    const profile = mockProfiles.find((p) => p.platform === platform)
    return clone(profile ?? { platform, defaultProviderId: null, providers: [] })
  },
  1086826521: (profile: any) => {
    // 模拟后端在首次保存时分配供应商 ID。
    const saved = clone(profile)
    for (const provider of saved.providers ?? []) {
      if (!provider.id) provider.id = mockProviderID()
    }
    const index = mockProfiles.findIndex((p) => p.platform === saved.platform)
    if (index >= 0) mockProfiles[index] = clone(saved)
    return saved
  },
  3025431918: (platform: string, providerID: string, originalName: string, scheme: any, activate: boolean) => {
    const { profile, provider } = mockProviderFor(platform, providerID)
    provider.modelMappingSchemes ??= []
    const index = originalName
      ? provider.modelMappingSchemes.findIndex((item: any) => item.name.toLowerCase() === originalName.toLowerCase())
      : -1
    if (originalName && index < 0) throw new Error('mapping scheme not found (demo)')
    if (provider.modelMappingSchemes.some((item: any, itemIndex: number) =>
      itemIndex !== index && item.name.toLowerCase() === scheme.name.trim().toLowerCase())) {
      throw new Error('duplicate mapping scheme name (demo)')
    }
    const savedScheme = {
      ...(index >= 0 ? provider.modelMappingSchemes[index] : {}),
      name: scheme.name.trim(),
      mapping: clone(scheme.mapping ?? {}),
    }
    if (index < 0) provider.modelMappingSchemes.push(savedScheme)
    else {
      if (provider.activeModelMappingScheme?.toLowerCase() === originalName.toLowerCase()) {
        provider.activeModelMappingScheme = savedScheme.name
      }
      provider.modelMappingSchemes[index] = savedScheme
    }
    if (activate) provider.activeModelMappingScheme = savedScheme.name
    syncMockActiveMapping(provider)
    return clone(profile)
  },
  1345572490: (
    platform: string,
    sourceProviderID: string,
    sourceSchemeName: string,
    targetProviderID: string,
    targetSchemeName: string,
  ) => {
    const trimmedName = targetSchemeName.trim()
    if (!trimmedName) throw new Error('mapping scheme name required (demo)')
    if (sourceProviderID === targetProviderID) throw new Error('source and target must differ (demo)')
    const { profile, provider: target } = mockProviderFor(platform, targetProviderID)
    const { provider: source } = mockProviderFor(platform, sourceProviderID)
    if (source.archived) throw new Error('cannot copy from an archived provider (demo)')
    const sourceScheme = source.modelMappingSchemes?.find(
      (item) => item.name.toLowerCase() === sourceSchemeName.trim().toLowerCase(),
    )
    if (!sourceScheme) throw new Error('mapping scheme not found (demo)')
    target.modelMappingSchemes ??= []
    if (target.modelMappingSchemes.some((item) => item.name.toLowerCase() === trimmedName.toLowerCase())) {
      throw new Error('duplicate mapping scheme name (demo)')
    }
    target.modelMappingSchemes.push({
      name: trimmedName,
      mapping: clone(sourceScheme.mapping),
      copiedFromProviderId: source.id,
      copiedFromProviderName: source.name,
      copiedFromSchemeName: sourceScheme.name,
    })
    syncMockActiveMapping(target)
    return clone(profile)
  },
  2625227036: (platform: string, providerID: string, name: string) => {
    const { profile, provider } = mockProviderFor(platform, providerID)
    const index = provider.modelMappingSchemes?.findIndex((item: any) => item.name === name) ?? -1
    if (index < 0) throw new Error('mapping scheme not found (demo)')
    if (provider.activeModelMappingScheme === name) throw new Error('active scheme cannot be deleted (demo)')
    provider.modelMappingSchemes?.splice(index, 1)
    syncMockActiveMapping(provider)
    return clone(profile)
  },
  2640447551: (platform: string, providerID: string, name: string) => {
    const { profile, provider } = mockProviderFor(platform, providerID)
    if (name && !provider.modelMappingSchemes?.some((item: any) => item.name === name)) {
      throw new Error('mapping scheme not found (demo)')
    }
    provider.activeModelMappingScheme = name
    syncMockActiveMapping(provider)
    return clone(profile)
  },
  3032235800: async (provider: any) => {
    await delay(350)
    const reachable = !/deepseek/i.test(provider?.name ?? '')
    return reachable
      ? { success: true, httpStatus: 200, durationMs: 180 + Math.floor(Math.random() * 400) }
      : { success: false, httpStatus: 0, durationMs: 2000, error: 'probe timed out (demo)' }
  },

  // observabilityfacade
  1692049370: (platform: string, providerID: string, rangeKey: string, costTier: string, httpStatus: string, page: number, pageSize: number) => {
    const filtered = filterLogs(mockRequestLogs, platform, providerID, rangeKey || 'last7days', costTier, httpStatus)
    const p = Math.max(1, page || 1)
    const size = pageSize || 200
    return { items: withCurrentProviderNames(filtered.slice((p - 1) * size, p * size)), total: filtered.length, page: p, page_size: size }
  },
  3036209520: (platform: string, providerID: string, rangeKey: string, costTier: string, httpStatus: string) =>
    withCurrentProviderNames(filterLogs(mockRequestLogs, platform, providerID, rangeKey || 'last7days', costTier, httpStatus).slice(0, 5000)),
  2012320427: (platform: string, providerID: string, rangeKey: string, costTier: string, httpStatus: string) => ({
    ...statsOf(filterLogs(mockRequestLogs, platform, providerID, rangeKey || 'last7days', costTier, httpStatus)),
    series: seriesOf(filterLogs(mockRequestLogs, platform, providerID, rangeKey || 'last7days', costTier, httpStatus)),
  }),
  2260435430: (platform: string, sessionID: string) =>
    withCurrentProviderNames(mockRequestLogs.filter((l) => l.platform === platform && l.session_id === sessionID)),
  3709587354: (platform: string) => {
    const latest = new Map<string, (typeof mockRequestLogs)[number]>()
    mockRequestLogs
      .filter((l) => l.provider_id && (!platform || l.platform === platform))
      .forEach((l) => {
        const seen = latest.get(l.provider_id)
        if (!seen || seen.created_at < l.created_at) latest.set(l.provider_id, l)
      })
    return [...latest.values()].map((log) => {
      const view = mockProviderView(log.platform, log.provider_id)
      return {
        provider_id: log.provider_id,
        platform: log.platform,
        name: view.provider_removed ? log.provider : view.provider_name,
        removed: view.provider_removed,
      }
    })
  },
  720220581: (platform: string) => {
    const ids = new Set(mockRequestLogs.filter((l) => !platform || l.platform === platform).map((l) => l.provider_id))
    return [...ids].map((providerID) => {
      const logs = mockRequestLogs.filter((l) => l.provider_id === providerID && (!platform || l.platform === platform))
      const okCount = logs.filter((l) => l.http_code < 400).length
      const view = mockProviderView(logs[0].platform, providerID)
      return {
        provider_id: providerID,
        provider: view.provider_removed ? logs[0].provider : view.provider_name,
        total_requests: logs.length,
        successful_requests: okCount,
        failed_requests: logs.length - okCount,
        success_rate: logs.length ? okCount / logs.length : 0,
        input_tokens: logs.reduce((s, l) => s + l.input_tokens, 0),
        output_tokens: logs.reduce((s, l) => s + l.output_tokens, 0),
        reasoning_tokens: logs.reduce((s, l) => s + l.reasoning_tokens, 0),
        cache_create_tokens: 0,
        cache_read_tokens: logs.reduce((s, l) => s + l.cache_read_tokens, 0),
        cost_total: Number(logs.reduce((s, l) => s + l.total_cost, 0).toFixed(6)),
      }
    })
  },
  1068250303: (days: number) => {
    const cutoff = new Date(Date.now() - (days - 1) * 24 * 60 * 60 * 1000)
    const byDay = new Map<string, typeof mockRequestLogs>()
    mockRequestLogs.forEach((log) => {
      const key = dayKey(log.created_at)
      if (key >= dayKey(cutoff.toISOString())) byDay.set(key, [...(byDay.get(key) ?? []), log])
    })
    return [...byDay.entries()]
      .sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([day, logs]) => ({
        day,
        total_requests: logs.length,
        input_tokens: logs.reduce((s, l) => s + l.input_tokens, 0),
        output_tokens: logs.reduce((s, l) => s + l.output_tokens, 0),
        reasoning_tokens: logs.reduce((s, l) => s + l.reasoning_tokens, 0),
        total_cost: Number(logs.reduce((s, l) => s + l.total_cost, 0).toFixed(6)),
      }))
  },

  // sessionfacade
  246191168: (limit: number) => clone(
    ['claude', 'codex', 'gemini'].flatMap((platform) => mockSessions(platform))
      .sort((a, b) => new Date(b.last_success_at).getTime() - new Date(a.last_success_at).getTime())
      .slice(0, Math.min(limit > 0 ? limit : 5, 50))
      .map(({ platform, session_id, provider_id, provider_name, provider_removed, last_success_at, created_at }) =>
        ({ platform, session_id, provider_id, provider_name, provider_removed, last_success_at, created_at })),
  ),
  2856418829: (platform: string) => clone(mockSessions(platform)),
  2191426179: (platform: string, sessionID: string) => {
    for (let i = mockRequestLogs.length - 1; i >= 0; i--) {
      if (mockRequestLogs[i].platform === platform && mockRequestLogs[i].session_id === sessionID) {
        mockRequestLogs.splice(i, 1)
      }
    }
    return null
  },

  // platformproxyfacade
  3973939786: (platform: string) => clone(mockProxyStatus[platform] ?? { enabled: false, base_url: '' }),
  3899534107: (platform: string) => {
    if (mockProxyStatus[platform]) mockProxyStatus[platform].enabled = true
    return null
  },
  471175048: (platform: string) => {
    if (mockProxyStatus[platform]) mockProxyStatus[platform].enabled = false
    return null
  },

  // mcpgatewayfacade
  3219733437: (knownRevision: number) => {
    const enabled = new Set(mockMcpServers.filter((server) => server.enabled).map((server) => server.id))
    const tools = mockMcpTools.filter((tool) => enabled.has(tool.serverId))
    const fingerprint = JSON.stringify(tools)
    if (fingerprint !== catalogFingerprint) {
      catalogFingerprint = fingerprint
      catalogRevision += 1
    }
    const catalogChanged = knownRevision !== catalogRevision
    return {
      statuses: handlers[2403049257](), catalogRevision, catalogChanged,
      ...(catalogChanged ? { tools: clone(tools) } : {}),
    }
  },
  787164027: () => clone(mockMcpServers),
  1788497038: (server: any) => {
    if (server.id) {
      const index = mockMcpServers.findIndex((s) => s.id === server.id)
      if (index >= 0) mockMcpServers[index] = clone(server)
    } else {
      server.id = Math.max(0, ...mockMcpServers.map((s) => s.id)) + 1
      mockMcpServers.push(clone(server))
    }
    return clone(server)
  },
  2806829936: (id: number) => {
    const index = mockMcpServers.findIndex((s) => s.id === id)
    if (index >= 0) mockMcpServers.splice(index, 1)
    return null
  },
  4039365050: (id: number, enabled: boolean) => {
    const server = mockMcpServers.find((s) => s.id === id)
    if (server) server.enabled = enabled
    return null
  },
  2395227903: async (server: any) => {
    await delay(400)
    return server?.enabled === false
      ? { success: false, toolCount: 0, error: 'server disabled (demo)', durationMs: 10 }
      : { success: true, toolCount: 5, durationMs: 320 }
  },
  2403049257: () =>
    mockMcpServers.map((server) => {
      const needsAuth = server.authType === 'oauth' && !mockMcpAuthorized.has(server.id)
      const live = server.enabled && !needsAuth
      return {
        serverId: server.id,
        state: !server.enabled ? 'disabled' : needsAuth ? 'needs_auth' : 'connected',
        toolCount: live ? mockMcpTools.filter((tool) => tool.serverId === server.id).length : 0,
      }
    }),
  // StartOAuth 在预览中模拟授权成功，无需等待浏览器回调。
  1330205088: async (id: number) => {
    await delay(300)
    window.setTimeout(() => mockMcpAuthorized.add(id), 3000)
    return 'https://example.com/oauth/authorize?demo=1'
  },
  // ClearOAuth
  2100668963: (id: number) => {
    mockMcpAuthorized.delete(id)
    return null
  },
  // OAuthRedirectURL
  1219843111: () => 'http://127.0.0.1:18100/mcp/oauth/callback',
  3609087734: () => 'http://127.0.0.1:18100/mcp',
  308868850: () => clone(mockMcpTools),
  314695828: (platform: string) => mockMcpInjection[platform] ?? false,
  420971030: (platform: string) => {
    mockMcpInjection[platform] = true
    return null
  },
  2053537476: (platform: string) => {
    mockMcpInjection[platform] = false
    return null
  },

  // configsyncfacade
  3381139004: () => clone(mockSyncSettings),
  1278112865: (settings: any) => {
    Object.assign(mockSyncSettings, settings)
    return clone(mockSyncSettings)
  },
  1558873298: async () => {
    await delay(300)
    return null
  },
  2735180831: (local: boolean) => clone(local ? localBackups : cloudVersions),
  2551192697: (request: any) => {
    return {
      token: 'demo-preview',
      workspace: true,
      remote: clone(selectedVersion(request)),
      conflict: true,
      changes: [
        { group: 'claude', before: 2, after: 3, added: ['Alpha'], changed: ['Kimi'] },
        { group: 'plugins', before: 1, after: 2, added: ['Tools'] },
        { group: 'skill', before: 1, after: 2, added: ['Tools / review'] },
        { group: 'mcp', before: 0, after: 1, added: ['Tools / docs'] },
        { group: 'relay', before: 0, after: 1, added: ['codex'] },
      ],
      access: { relay: ['codex'], gateway: [] },
      commands: ['Tools / docs · stdio · npx'],
    }
  },
  2476789501: ({ request }: any) => {
    const upload = request.action === 'upload'
    const version = upload ? demoVersion() : selectedVersion(request)
    if (upload) cloudVersions.unshift(version)
    else localBackups.unshift(demoVersion())
    return { version, ui: request.ui, rollback: upload ? '' : localBackups[0]?.id, warnings: [] }
  },

  // applogfacade
  1766650753: (offset: number, maxLines: number, level: string, keyword: string) => {
    let entries = [...mockAppLogEntries]
    if (level) entries = entries.filter((e) => e.level === level)
    if (keyword) entries = entries.filter((e) => e.message.includes(keyword))
    entries = entries.slice(-(maxLines || 500))
    const text = mockAppLogEntries.map((e) => `${e.time} ${e.level} ${e.message}`).join('\n').length
    return { entries: clone(entries), next_offset: text, file_size: text, reset: offset === 0, truncated: false }
  },

  // pricingfacade 只更新内存中的价格，演示日志不重新计价。
  1191674103: () => pricingInfo(),
  318970384: () => clone(mockCustomPrices),
  3492803796: (price: (typeof mockCustomPrices)[number]) => {
    const model = String(price?.model ?? '').trim()
    if (!model) throw new Error('模型名不能为空')
    const saved = { ...price, model, updated_at: utcString(new Date()) }
    const index = mockCustomPrices.findIndex((item) => item.model.toLowerCase() === model.toLowerCase())
    if (index >= 0) mockCustomPrices.splice(index, 1, saved)
    else mockCustomPrices.push(saved)
    mockCustomPrices.sort((a, b) => a.model.localeCompare(b.model))
    return clone(saved)
  },
  2872777422: (model: string) => {
    const index = mockCustomPrices.findIndex((item) => item.model.toLowerCase() === String(model).trim().toLowerCase())
    if (index >= 0) mockCustomPrices.splice(index, 1)
    return null
  },
  1837303571: () => {
    const groups = new Map<string, { model: string; kind: string; pricing_key: string; requests: number; last_seen: string }>()
    mockRequestLogs
      .filter((log) => hasTokens(log) && (!log.has_pricing || log.pricing_kind === 'estimated'))
      .forEach((log) => {
        const kind = log.has_pricing ? 'estimated' : 'none'
        const key = `${log.model}|${kind}`
        const item = groups.get(key) ?? { model: log.model, kind, pricing_key: kind === 'estimated' ? log.pricing_key : '', requests: 0, last_seen: log.created_at }
        item.requests += 1
        if (log.created_at > item.last_seen) item.last_seen = log.created_at
        groups.set(key, item)
      })
    return [...groups.values()]
      .sort((a, b) => b.requests - a.requests || a.model.localeCompare(b.model))
      .map((item) => {
        const custom = mockCustomPrices.find((price) => price.model.toLowerCase() === item.model.toLowerCase())
        return {
          ...item,
          current_kind: custom ? 'custom' : item.kind,
          current_key: custom ? custom.model : item.pricing_key,
        }
      })
  },
  4227327151: (query: string, limit: number) => {
    const q = String(query).toLowerCase().replace(/[-_.:/ ]/g, '')
    if (!q) return []
    return clone(mockPricingCandidates.filter((item) => item.key.toLowerCase().replace(/[-_.:/ ]/g, '').includes(q)).slice(0, limit || 8))
  },
  3053450318: async () => {
    await delay(900)
    mockPricingTable.downloaded = {
      entries: 7472,
      fetched_at: utcString(new Date()),
      source_url: 'https://cdn.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json',
      stale: false,
    }
    return { ok: true, code: '', message: '', info: pricingInfo() }
  },
}

const pricingInfo = () => ({
  builtin_entries: 2948,
  override_entries: 0,
  custom_prices: mockCustomPrices.length,
  downloaded: clone(mockPricingTable.downloaded),
})

export const installMockTransport = () => {
  setTransport({
    call: async (objectID: number, method: number, _windowName: string, args: any) => {
      await delay(60)
      if (objectID === 10) return null // CancelCall
      // 浏览器预览只允许 Browser.OpenURL 打开 HTTP(S) 链接。
      if (objectID === 9 && method === 0) {
        const url = typeof args?.url === 'string' ? args.url : ''
        if (/^https?:\/\//i.test(url)) window.open(url, '_blank', 'noopener,noreferrer')
        return null
      }
      const methodID = args?.methodID
      const handler = handlers[methodID]
      if (!handler) return null
      return handler(...(args?.args ?? []))
    },
  })
}
