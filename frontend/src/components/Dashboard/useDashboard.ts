import { computed, onMounted, reactive, ref, watch } from 'vue'
import { providerTabs, type ProviderTab } from '../../constants/platforms'
import { fetchRouteProfile, type ProviderID, type ProviderRecord, type RouteProfile } from '../../services/routing'
import { saveActiveProviderAPIKey } from '../../services/providers'
import { activeProviderAPIKey } from '../Providers/providerAPIKeys'
import { disableProxy, enableProxy, fetchProxyStatus } from '../../services/claudeSettings'
import { fetchRecentSessions } from '../../services/sessions'
import {
  fetchInjectionStatus,
  fetchMcpEndpoint,
  fetchMcpServers,
  fetchMcpStatuses,
  type McpServerRecord,
  type UpstreamStatus,
} from '../../services/mcp'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import { useQuickSwitch } from '../../composables/useQuickSwitch'

export type DashboardClient = {
  platform: ProviderTab
  label: string
  proxyEnabled: boolean
  providerName: string
  providerId: ProviderID
  provider: ProviderRecord | null
  activeMappingScheme: string
  model: string
}

export type RecentSession = {
  platform: ProviderTab
  platformLabel: string
  providerName: string
  providerRemoved: boolean
  sessionId: string
  lastSuccessAt: unknown
}

const modelOf = (supported?: Partial<Record<string, boolean>>) => {
  const models = Object.keys(supported ?? {}).filter((key) => supported?.[key] !== false)
  return models[0] ?? ''
}

const providerFields = (profile: RouteProfile) => {
  const current = profile?.providers?.find((provider) => provider.id === profile.defaultProviderId)
  return {
    providerName: current?.name ?? '',
    providerId: current?.id ?? '',
    provider: current ?? null,
    activeMappingScheme: current?.activeModelMappingScheme ?? '',
    model: current ? modelOf(current.supportedModels) : '',
  }
}

export const useDashboard = () => {
  const clients = ref<DashboardClient[]>([])
  const profiles = reactive<Record<ProviderTab, RouteProfile | null>>({
    claude: null,
    codex: null,
    gemini: null,
  })
  const keyBusy = ref<Record<string, boolean>>({})
  const recentSessions = ref<RecentSession[]>([])
  const mcpEndpoint = ref('')
  const mcpServers = ref<McpServerRecord[]>([])
  const mcpStatuses = ref<UpstreamStatus[]>([])
  const mcpInjected = ref<Record<string, boolean>>({})
  const loading = ref(true)
  const proxyBusy = ref<Record<string, boolean>>({})

  // 切换客户端接入状态：写入该 CLI 的本地配置指向本机 relay（幂等）。
  const toggleClientProxy = async (platform: ProviderTab, enabled: boolean, failMessage: string) => {
    if (proxyBusy.value[platform]) return
    proxyBusy.value = { ...proxyBusy.value, [platform]: true }
    try {
      if (enabled) {
        await enableProxy(platform)
      } else {
        await disableProxy(platform)
      }
      clients.value = clients.value.map((client) =>
        client.platform === platform ? { ...client, proxyEnabled: enabled } : client,
      )
    } catch (error) {
      showToast(getErrorMessage(error, failMessage), 'error')
    } finally {
      proxyBusy.value = { ...proxyBusy.value, [platform]: false }
    }
  }

  const enabledServerCount = computed(
    () => mcpServers.value.filter((server) => server.enabled).length,
  )
  const totalToolCount = computed(() =>
    mcpStatuses.value.reduce((sum, status) => sum + (status.toolCount || 0), 0),
  )
  // 网关健康：存在启用服务时，全部已连接为正常；任一失败为异常；无启用服务为未启用
  const mcpHealth = computed<'ok' | 'error' | 'idle'>(() => {
    if (enabledServerCount.value === 0) return 'idle'
    const enabledIds = new Set(
      mcpServers.value.filter((server) => server.enabled).map((server) => server.id),
    )
    const states = mcpStatuses.value.filter((status) => enabledIds.has(status.serverId))
    if (states.some((status) => status.state === 'failed')) return 'error'
    if (states.length > 0 && states.every((status) => status.state === 'connected')) return 'ok'
    return 'idle'
  })

  const loadMcpOverview = async () => {
    const [statusList, serverList, endpoint, claudeInjected, codexInjected] = await Promise.all([
      fetchMcpStatuses(),
      fetchMcpServers(),
      fetchMcpEndpoint(),
      fetchInjectionStatus('claude'),
      fetchInjectionStatus('codex'),
    ])
    mcpStatuses.value = statusList ?? []
    mcpServers.value = serverList ?? []
    mcpEndpoint.value = endpoint
    mcpInjected.value = { claude: claudeInjected, codex: codexInjected }
  }

  const loadRecentSessions = async () => {
    const bindings = await fetchRecentSessions(5)
    recentSessions.value = (bindings ?? []).map((binding) => ({
      platform: binding.platform as ProviderTab,
      platformLabel: providerTabs.find((tab) => tab.id === binding.platform)?.label ?? binding.platform,
      providerName: binding.provider_name,
      providerRemoved: binding.provider_removed,
      sessionId: binding.session_id,
      lastSuccessAt: binding.last_success_at,
    }))
  }

  // 用返回值而非 push，保证 clients 顺序恒为 providerTabs 声明顺序。
  const loadClients = async () => {
    clients.value = await Promise.all(
      providerTabs.map(async (tab) => {
        const [profile, proxyStatus] = await Promise.all([
          fetchRouteProfile(tab.id),
          fetchProxyStatus(tab.id),
        ])
        const clientRow: DashboardClient = {
          platform: tab.id,
          label: tab.label,
          proxyEnabled: Boolean(proxyStatus?.enabled),
          ...providerFields(profile),
        }
        profiles[tab.id] = profile
        return clientRow
      }),
    )
  }

  // 三块数据互相独立：并行请求缩短首屏，一块失败也不影响其余两块显示。
  const load = async () => {
    loading.value = true
    const results = await Promise.allSettled([loadMcpOverview(), loadRecentSessions(), loadClients()])
    for (const result of results) {
      if (result.status === 'rejected') console.error('failed to load dashboard section', result.reason)
    }
    loading.value = false
  }

  // 快捷切换面板改完默认供应商后，就地刷新卡片的当前供应商/模型（不触发整页 loading）。
  const refreshClients = async () => {
    const latestProfiles = await Promise.all(providerTabs.map((tab) => fetchRouteProfile(tab.id)))
    const fieldsByPlatform = new Map(
      providerTabs.map((tab, index) => {
        const profile = latestProfiles[index]
        profiles[tab.id] = profile
        return [tab.id, providerFields(profile)] as const
      }),
    )
    clients.value = clients.value.map((client) => ({
      ...client,
      ...(fieldsByPlatform.get(client.platform) ?? {}),
    }))
  }

  const applyMappingProfile = (profile: RouteProfile) => {
    const platform = profile.platform as ProviderTab
    profiles[platform] = profile
    clients.value = clients.value.map((client) =>
      client.platform === platform ? { ...client, ...providerFields(profile) } : client,
    )
  }

  const { profileRevision, notifyProfileChanged } = useQuickSwitch()
  const setActiveAPIKey = async (client: DashboardClient, keyID: string) => {
    const profile = profiles[client.platform]
    if (!profile || keyBusy.value[client.platform]) return null
    keyBusy.value = { ...keyBusy.value, [client.platform]: true }
    try {
      const saved = await saveActiveProviderAPIKey(client.platform, client.providerId, keyID)
      applyMappingProfile(saved)
      const provider = saved.providers.find((item) => item.id === client.providerId)
      const selected = provider ? activeProviderAPIKey(provider) : null
      notifyProfileChanged()
      return selected
    } finally {
      keyBusy.value = { ...keyBusy.value, [client.platform]: false }
    }
  }

  watch(profileRevision, () => {
    void refreshClients().catch((error) => console.error('failed to refresh dashboard clients', error))
  })

  onMounted(() => {
    void load()
  })

  return {
    clients,
    recentSessions,
    mcpEndpoint,
    mcpServers,
    mcpHealth,
    mcpInjected,
    enabledServerCount,
    totalToolCount,
    loading,
    proxyBusy,
    keyBusy,
    toggleClientProxy,
    setActiveAPIKey,
    applyMappingProfile,
    reload: load,
  }
}
