<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Server } from 'lucide-vue-next'
import {
  ServerType,
  type McpServerRecord,
  type ToolInfo,
  type UpstreamStatus,
} from '../../services/mcp'

// 上游服务视图：单个上游的连接状态、探测结果与能力概览。
const props = defineProps<{
  servers: McpServerRecord[]
  selectedServer: McpServerRecord | null
  statusMap: Record<number, UpstreamStatus>
  tools: ToolInfo[]
  probes: Record<number, { latencyMs: number; toolCount: number; at: number; ok: boolean }>
  probingId: number
}>()
const emit = defineEmits<{
  (event: 'navigate', query: Record<string, string>): void
  (event: 'rediagnose', server: McpServerRecord): void
}>()

const { t } = useI18n()

const statusOf = (server: McpServerRecord) => {
  if (!server.enabled) return { tone: 'warning', label: t('mcpDiag.status.disabled') }
  const state = props.statusMap[server.id]?.state
  if (state === 'connected') return { tone: 'success', label: t('mcpDiag.status.connected') }
  if (state === 'failed') return { tone: 'danger', label: t('mcpDiag.status.failed') }
  if (state === 'needs_auth') return { tone: 'warning', label: t('mcpDiag.status.needsAuth') }
  return { tone: 'muted', label: t('mcpDiag.status.connecting') }
}

const toolsOf = (serverId: number) => props.tools.filter((tool) => tool.serverId === serverId)

const go = (query: Record<string, string>) => emit('navigate', query)
const rediagnoseUpstream = (server: McpServerRecord) => emit('rediagnose', server)

const formatTime = (at: number) => {
  const d = new Date(at)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

const serverCommand = (server: McpServerRecord) => {
  if (server.type === ServerType.ServerTypeStdio) {
    return [server.command, ...(server.args ?? [])].filter(Boolean).join(' ')
  }
  return server.url ?? ''
}
</script>

<template>
  <div class="cs-page-head">
    <div>
      <h1 class="cs-page-title">{{ t('mcpDiag.upstream.title') }}</h1>
      <p class="cs-page-sub">{{ t('mcpDiag.upstream.subtitle') }}</p>
    </div>
    <div class="cs-page-actions">
      <select
        class="cs-select diag-upstream-picker"
        :value="selectedServer?.id ?? ''"
        @change="go({ view: 'upstream', server: ($event.target as HTMLSelectElement).value })"
      >
        <option v-for="server in servers" :key="server.id" :value="String(server.id)">{{ server.name }}</option>
      </select>
      <button type="button" class="cs-btn" @click="go({})">{{ t('mcpDiag.upstream.backToGateway') }}</button>
    </div>
  </div>

  <template v-if="selectedServer">
    <div class="cs-card cs-card-pad diag-up-head">
      <span class="diag-up-icon"><Server :size="22" :stroke-width="2" /></span>
      <div class="diag-up-title">
        <h2 class="diag-up-name cs-mono">{{ selectedServer.name }}</h2>
        <p class="diag-up-cmd cs-mono">{{ serverCommand(selectedServer) }}</p>
      </div>
      <div class="diag-up-side">
        <span class="cs-pill" :class="`cs-pill--${statusOf(selectedServer).tone}`">{{ statusOf(selectedServer).label }}</span>
        <span v-if="probes[selectedServer.id]" class="diag-up-probe">
          {{ t('mcpDiag.upstream.lastProbe', { time: formatTime(probes[selectedServer.id].at) }) }}
        </span>
        <button
          type="button"
          class="cs-btn"
          :disabled="probingId === selectedServer.id"
          @click="rediagnoseUpstream(selectedServer)"
        >
          {{ probingId === selectedServer.id ? t('mcpDiag.upstream.probing') : t('mcpDiag.upstream.rediagnose') }}
        </button>
        <button type="button" class="cs-btn cs-btn--primary" @click="go({ view: 'tools', perspective: 'upstream' })">
          {{ t('mcpDiag.upstream.toolList') }}
        </button>
      </div>
    </div>

    <div class="diag-metrics">
      <div class="cs-card diag-metric">
        <p class="diag-metric-label">{{ t('mcpDiag.upstream.metrics.connection') }}</p>
        <p class="diag-metric-value" :class="`diag-metric-value--${statusOf(selectedServer).tone}`">
          {{ statusOf(selectedServer).label }}
        </p>
        <p class="diag-metric-sub">{{ statusMap[selectedServer.id]?.error || t('mcpDiag.upstream.metrics.connectionOk') }}</p>
      </div>
      <div class="cs-card diag-metric">
        <p class="diag-metric-label">{{ t('mcpDiag.upstream.metrics.latency') }}</p>
        <p class="diag-metric-value cs-mono">
          {{ probes[selectedServer.id] ? `${probes[selectedServer.id].latencyMs} ms` : '—' }}
        </p>
        <p class="diag-metric-sub">{{ t('mcpDiag.upstream.metrics.latencySub') }}</p>
      </div>
      <div class="cs-card diag-metric">
        <p class="diag-metric-label">{{ t('mcpDiag.upstream.metrics.tools') }}</p>
        <p class="diag-metric-value cs-mono">{{ statusMap[selectedServer.id]?.toolCount ?? 0 }}</p>
        <p class="diag-metric-sub">{{ t('mcpDiag.upstream.metrics.toolsSub', { count: toolsOf(selectedServer.id).length }) }}</p>
      </div>
      <div class="cs-card diag-metric">
        <p class="diag-metric-label">{{ t('mcpDiag.upstream.metrics.transport') }}</p>
        <p class="diag-metric-value diag-metric-value--sm">{{ selectedServer.type === ServerType.ServerTypeStdio ? 'stdio' : 'Streamable HTTP' }}</p>
        <p class="diag-metric-sub">{{ selectedServer.type === ServerType.ServerTypeStdio ? t('mcpDiag.upstream.metrics.local') : t('mcpDiag.upstream.metrics.remote') }}</p>
      </div>
    </div>

    <div class="diag-gw-grid">
      <div class="cs-card cs-card-pad">
        <h2 class="cs-card-title">{{ t('mcpDiag.upstream.detailTitle') }}</h2>
        <dl class="diag-kv">
          <div class="diag-kv-row"><dt>{{ t('mcpDiag.upstream.kv.transport') }}</dt><dd>{{ selectedServer.type === ServerType.ServerTypeStdio ? 'stdio' : 'Streamable HTTP' }}</dd></div>
          <div class="diag-kv-row"><dt>{{ selectedServer.type === ServerType.ServerTypeStdio ? t('mcpDiag.upstream.kv.command') : t('mcpDiag.upstream.kv.url') }}</dt><dd class="cs-mono">{{ serverCommand(selectedServer) }}</dd></div>
          <div class="diag-kv-row"><dt>{{ t('mcpDiag.upstream.kv.timeout') }}</dt><dd>{{ selectedServer.timeoutSec || 30 }} s</dd></div>
          <div class="diag-kv-row"><dt>{{ t('mcpDiag.upstream.kv.enabled') }}</dt><dd>{{ selectedServer.enabled ? t('mcpDiag.upstream.kv.enabledYes') : t('mcpDiag.upstream.kv.enabledNo') }}</dd></div>
          <div class="diag-kv-row"><dt>{{ t('mcpDiag.upstream.kv.lastError') }}</dt><dd class="diag-kv-error">{{ statusMap[selectedServer.id]?.error || t('mcpDiag.upstream.kv.noError') }}</dd></div>
        </dl>
      </div>

      <div class="cs-card cs-card-pad">
        <div class="diag-cap-head">
          <h2 class="cs-card-title">{{ t('mcpDiag.upstream.capTitle') }}</h2>
          <span class="cs-pill" :class="statusOf(selectedServer).tone === 'danger' ? 'cs-pill--danger' : 'cs-pill--success'">
            {{ statusOf(selectedServer).tone === 'danger' ? t('mcpDiag.upstream.capBlocked') : t('mcpDiag.upstream.capOk') }}
          </span>
        </div>
        <dl class="diag-kv">
          <div class="diag-kv-row"><dt class="cs-mono">Tools</dt><dd>{{ t('mcpDiag.upstream.capTools', { count: toolsOf(selectedServer.id).length }) }}</dd></div>
          <div class="diag-kv-row"><dt class="cs-mono">Resources</dt><dd>{{ t('mcpDiag.upstream.capNotCollected') }}</dd></div>
          <div class="diag-kv-row"><dt class="cs-mono">Prompts</dt><dd>{{ t('mcpDiag.upstream.capNotCollected') }}</dd></div>
          <div class="diag-kv-row"><dt class="cs-mono">Logging</dt><dd>{{ t('mcpDiag.upstream.capNotCollected') }}</dd></div>
          <div class="diag-kv-row"><dt class="cs-mono">Roots</dt><dd>{{ t('mcpDiag.upstream.capNotCollected') }}</dd></div>
        </dl>
        <h3 class="diag-events-title">{{ t('mcpDiag.upstream.eventsTitle') }}</h3>
        <span v-if="probes[selectedServer.id]?.ok" class="cs-pill cs-pill--success">
          {{ t('mcpDiag.upstream.eventProbeOk', { time: formatTime(probes[selectedServer.id].at) }) }}
        </span>
        <span v-else-if="statusOf(selectedServer).tone === 'success'" class="cs-pill cs-pill--success">
          {{ t('mcpDiag.upstream.eventConnected') }}
        </span>
        <span v-else class="cs-pill cs-pill--muted">{{ t('mcpDiag.upstream.eventNone') }}</span>
      </div>
    </div>
  </template>
  <div v-else class="cs-card cs-card-pad">
    <div class="cs-empty">{{ t('mcpDiag.upstream.empty') }}</div>
  </div>
</template>

<style scoped src="./diagnostics-shared.css"></style>
<style scoped>
.diag-kv-error {
  color: var(--cs-danger) !important;
}

.diag-up-head {
  display: flex;
  align-items: center;
  gap: 16px;
}

.diag-up-icon {
  width: 50px;
  height: 50px;
  border-radius: 12px;
  background: var(--cs-brand-tint);
  color: var(--cs-brand);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.diag-up-title {
  min-width: 0;
  flex: 1;
}

.diag-up-name {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  color: var(--cs-text);
}

.diag-up-cmd {
  margin: 6px 0 0;
  font-size: 11px;
  color: var(--cs-text-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.diag-up-side {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.diag-up-probe {
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.diag-upstream-picker {
  width: auto;
  min-width: 160px;
}

.diag-cap-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.diag-events-title {
  margin: 18px 0 10px;
  font-size: 12px;
  font-weight: 700;
  color: var(--cs-text);
}
</style>
