<script setup lang="ts">
import { api as plugins } from "../../services/plugins"
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
  fetchInjectionStatus,
  fetchMcpEndpoint,
  fetchMcpServers,
  fetchMcpStatuses,
  fetchMcpTools,
  testMcpConnection,
  type McpServerRecord,
  type ToolInfo,
  type UpstreamStatus,
} from '../../services/mcp'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import { runWithToast } from '../../utils/runWithToast'
import DiagnosticsGatewayView from './DiagnosticsGatewayView.vue'
import DiagnosticsToolsView from './DiagnosticsToolsView.vue'
import DiagnosticsUpstreamView from './DiagnosticsUpstreamView.vue'

type View = 'gateway' | 'upstream' | 'tools'
type Perspective = 'upstream' | 'downstream'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const servers = ref<McpServerRecord[]>([])
const statuses = ref<UpstreamStatus[]>([])
const tools = ref<ToolInfo[]>([])
const endpoint = ref('')
const injections = ref<Record<string, boolean>>({ claude: false, codex: false })
// 单上游重新诊断结果（会话内保留）：serverId → 探测结果
const probes = ref<Record<number, { latencyMs: number; toolCount: number; at: number; ok: boolean }>>({})
const probingId = ref(0)
const rediagnosing = ref(false)

const view = computed<View>(() => {
  const v = route.query.view
  return v === 'upstream' || v === 'tools' ? v : 'gateway'
})

const perspective = computed<Perspective>(() =>
  route.query.perspective === 'upstream' ? 'upstream' : 'downstream',
)

const selectedServerId = computed(() => Number(route.query.server) || 0)

const selectedServer = computed(
  () => servers.value.find((s) => s.id === selectedServerId.value) ?? servers.value[0] ?? null,
)

const statusMap = computed(() => {
  const map: Record<number, UpstreamStatus> = {}
  for (const status of statuses.value) map[status.serverId] = status
  return map
})

const loadAll = async () => {
  const [serverList, statusList, toolList, ep, claude, codex] = await Promise.all([
    fetchMcpServers(),
    fetchMcpStatuses(),
    runWithToast(() => fetchMcpTools(), { fallback: t('mcpDiag.messages.loadFailed'), silent: true }),
    fetchMcpEndpoint(),
    fetchInjectionStatus('claude'),
    fetchInjectionStatus('codex'),
  ])
  servers.value = [...(serverList ?? []), ...(await plugins.Servers() ?? [])]
  statuses.value = statusList ?? []
  tools.value = toolList ?? []
  endpoint.value = ep
  injections.value = { claude, codex }
}

onMounted(() => {
  void loadAll()
})

const go = (query: Record<string, string>) => {
  void router.push({ path: '/mcp/diagnostics', query })
}

// 网关级重新诊断：刷新状态与工具目录。
const rediagnoseGateway = async () => {
  if (rediagnosing.value) return
  rediagnosing.value = true
  try {
    const [statusList, toolList] = await Promise.all([fetchMcpStatuses(), fetchMcpTools()])
    statuses.value = statusList ?? []
    tools.value = toolList ?? []
    showToast(t('mcpDiag.messages.rediagnosed'))
  } catch (error) {
    showToast(getErrorMessage(error, t('mcpDiag.messages.loadFailed')), 'error')
  } finally {
    rediagnosing.value = false
  }
}

// 上游级重新诊断：对该上游做一次真实连接探测（延迟 + 工具数）。
const rediagnoseUpstream = async (server: McpServerRecord) => {
  if (probingId.value) return
  probingId.value = server.id
  try {
    const result = server.id < 0 ? await plugins.Probe(server.id) : await testMcpConnection(server)
    probes.value = {
      ...probes.value,
      [server.id]: {
        latencyMs: result.durationMs,
        toolCount: result.toolCount,
        at: Date.now(),
        ok: result.success,
      },
    }
    if (result.needsAuth) {
      showToast(t('mcpDiag.messages.needsAuth'))
    } else if (!result.success) {
      showToast(t('mcpDiag.messages.testErr', { error: result.error ?? '' }), 'error')
    }
  } catch (error) {
    showToast(getErrorMessage(error, t('mcpDiag.messages.testFailed')), 'error')
  } finally {
    probingId.value = 0
  }
}

// ---- 工具视图：筛选条件与选中项留在页面里，切换视图后仍然保留 ----
const toolKeyword = ref('')
const toolSource = ref('')
const selectedTool = ref<ToolInfo | null>(null)
</script>

<template>
  <div class="cs-page">
    <button class="cs-btn" style="align-self:flex-start" @click="router.push('/plugins?view=mcp')">← {{ t('plugins.mcp') }}</button>
    <!-- ================= 网关视图 ================= -->
    <DiagnosticsGatewayView
      v-if="view === 'gateway'"
      :servers="servers"
      :statuses="statuses"
      :tools="tools"
      :endpoint="endpoint"
      :injections="injections"
      :rediagnosing="rediagnosing"
      @navigate="go"
      @rediagnose="rediagnoseGateway"
    />

    <!-- ================= 上游服务视图 ================= -->
    <DiagnosticsUpstreamView
      v-else-if="view === 'upstream'"
      :servers="servers"
      :selected-server="selectedServer"
      :status-map="statusMap"
      :tools="tools"
      :probes="probes"
      :probing-id="probingId"
      @navigate="go"
      @rediagnose="rediagnoseUpstream"
    />

    <!-- ================= 工具视图 ================= -->
    <DiagnosticsToolsView
      v-else
      v-model:keyword="toolKeyword"
      v-model:source="toolSource"
      v-model:selected="selectedTool"
      :tools="tools"
      :perspective="perspective"
      @navigate="go"
    />
  </div>
</template>
