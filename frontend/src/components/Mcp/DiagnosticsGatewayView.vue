<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowRight } from 'lucide-vue-next'
import type { McpServerRecord, ToolInfo, UpstreamStatus } from '../../services/mcp'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'

// 网关视图：监听地址、聚合指标、客户端注入情况与工具目录预览。
const props = defineProps<{
  servers: McpServerRecord[]
  statuses: UpstreamStatus[]
  tools: ToolInfo[]
  endpoint: string
  injections: Record<string, boolean>
  rediagnosing: boolean
}>()
const emit = defineEmits<{
  (event: 'navigate', query: Record<string, string>): void
  (event: 'rediagnose'): void
}>()

const { t } = useI18n()

const totalTools = computed(() => props.tools.length)
const injectedCount = computed(() => Object.values(props.injections).filter(Boolean).length)
const connectedCount = computed(
  () => props.statuses.filter((s) => s.state === 'connected').length,
)

const go = (query: Record<string, string>) => emit('navigate', query)
const rediagnoseGateway = () => emit('rediagnose')

const copyEndpoint = async () => {
  try {
    await navigator.clipboard.writeText(props.endpoint)
    showToast(t('mcpDiag.messages.copied'))
  } catch (error) {
    showToast(getErrorMessage(error, t('mcpDiag.messages.copyFailed')), 'error')
  }
}
</script>

<template>
  <div class="cs-page-head">
    <div>
      <h1 class="cs-page-title">{{ t('mcpDiag.gateway.title') }}</h1>
      <p class="cs-page-sub">{{ t('mcpDiag.gateway.subtitle') }}</p>
    </div>
    <div class="cs-page-actions">
      <button type="button" class="cs-btn" @click="go({ view: 'tools' })">
        {{ t('mcpDiag.gateway.toTools') }}
      </button>
    </div>
  </div>

  <div class="cs-card cs-card-pad diag-gw-head">
    <div>
      <h2 class="cs-card-title">{{ t('mcpDiag.gateway.cardTitle') }}</h2>
      <div class="diag-gw-line">
        <span class="cs-pill" :class="connectedCount > 0 ? 'cs-pill--success' : 'cs-pill--muted'">
          {{ connectedCount > 0 ? t('mcpDiag.gateway.running') : t('mcpDiag.gateway.idle') }}
        </span>
        <span class="cs-mono diag-gw-addr">Streamable HTTP · {{ endpoint.replace(/^https?:\/\//, '').replace(/\/mcp$/, '') }}</span>
        <span class="cs-mono diag-gw-path">/mcp</span>
      </div>
    </div>
    <div class="diag-gw-actions">
      <button type="button" class="cs-btn" @click="copyEndpoint">{{ t('mcpDiag.gateway.copyEndpoint') }}</button>
      <button type="button" class="cs-btn cs-btn--primary" :disabled="rediagnosing" @click="rediagnoseGateway">
        {{ rediagnosing ? t('mcpDiag.gateway.rediagnosing') : t('mcpDiag.gateway.rediagnose') }}
      </button>
    </div>
  </div>

  <div class="diag-metrics">
    <div class="cs-card diag-metric">
      <p class="diag-metric-label">{{ t('mcpDiag.gateway.metrics.clients') }}</p>
      <p class="diag-metric-value">{{ t('mcpDiag.gateway.metrics.clientsValue', { count: injectedCount }) }}</p>
      <p class="diag-metric-sub">{{ injections.claude ? 'Claude Code' : '' }}{{ injections.claude && injections.codex ? ' · ' : '' }}{{ injections.codex ? 'Codex' : '' }}</p>
    </div>
    <div class="cs-card diag-metric">
      <p class="diag-metric-label">{{ t('mcpDiag.gateway.metrics.tools') }}</p>
      <p class="diag-metric-value cs-mono">{{ totalTools }}</p>
      <p class="diag-metric-sub">{{ t('mcpDiag.gateway.metrics.toolsSub', { count: connectedCount }) }}</p>
    </div>
    <div class="cs-card diag-metric">
      <p class="diag-metric-label">{{ t('mcpDiag.gateway.metrics.conflicts') }}</p>
      <p class="diag-metric-value diag-metric-value--ok cs-mono">0</p>
      <p class="diag-metric-sub">{{ t('mcpDiag.gateway.metrics.conflictsSub') }}</p>
    </div>
    <div class="cs-card diag-metric">
      <p class="diag-metric-label">{{ t('mcpDiag.gateway.metrics.upstreams') }}</p>
      <p class="diag-metric-value cs-mono">{{ servers.length }}</p>
      <p class="diag-metric-sub">{{ t('mcpDiag.gateway.metrics.upstreamsSub', { count: servers.filter(s => s.enabled).length }) }}</p>
    </div>
  </div>

  <div class="diag-gw-grid">
    <div class="cs-card cs-card-pad">
      <h2 class="cs-card-title">{{ t('mcpDiag.gateway.detailTitle') }}</h2>
      <dl class="diag-kv">
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.listen') }}</dt><dd class="cs-mono">{{ endpoint.replace(/^https?:\/\//, '').replace(/\/mcp$/, '') }}</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.endpoint') }}</dt><dd class="cs-mono">{{ endpoint }}</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.transport') }}</dt><dd>Streamable HTTP</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.protocol') }}</dt><dd>2025-11-25</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.upstreams') }}</dt><dd>{{ servers.map(s => s.name).join(' · ') || '—' }}</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.naming') }}</dt><dd class="cs-mono">{server}__{tool}</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.gateway.kv.conflict') }}</dt><dd>{{ t('mcpDiag.gateway.kv.conflictValue') }}</dd></div>
        <div class="diag-kv-row diag-kv-row--clients">
          <dt>{{ t('mcpDiag.gateway.kv.clients') }}</dt>
          <dd>
            <span
              v-for="platform in (['claude', 'codex'] as const)"
              :key="platform"
              class="diag-client"
            >
              <span>{{ platform === 'claude' ? 'Claude Code' : 'Codex' }}</span>
              <span class="cs-pill" :class="injections[platform] ? 'cs-pill--success' : 'cs-pill--muted'">
                {{ injections[platform] ? t('mcpDiag.gateway.injected') : t('mcpDiag.gateway.notInjected') }}
              </span>
            </span>
          </dd>
        </div>
      </dl>
    </div>

    <div class="cs-card cs-card-pad">
      <h2 class="cs-card-title">{{ t('mcpDiag.gateway.toolsTitle') }}</h2>
      <p class="cs-section-sub">{{ t('mcpDiag.gateway.toolsSub') }}</p>
      <div class="diag-tools-head">
        <span>{{ t('mcpDiag.gateway.colName') }}</span>
        <span>{{ t('mcpDiag.gateway.colSource') }}</span>
        <span>{{ t('mcpDiag.gateway.colSchema') }}</span>
      </div>
      <div v-if="tools.length === 0" class="cs-empty">{{ t('mcpDiag.gateway.toolsEmpty') }}</div>
      <div v-for="tool in tools.slice(0, 12)" :key="tool.publicName" class="diag-tools-row">
        <span class="cs-mono diag-tools-name">{{ tool.publicName }}</span>
        <span class="cs-mono diag-tools-source">{{ tool.serverName }} / {{ tool.upstreamName }}</span>
        <span class="cs-pill cs-pill--success">{{ t('mcpDiag.gateway.published') }}</span>
      </div>
      <button v-if="tools.length > 0" type="button" class="diag-tools-more" @click="go({ view: 'tools' })">
        {{ t('mcpDiag.gateway.allTools', { count: totalTools }) }}
        <ArrowRight :size="12" :stroke-width="2" />
      </button>
    </div>
  </div>
</template>

<style scoped src="./diagnostics-shared.css"></style>
<style scoped>
.diag-gw-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.diag-gw-line {
  display: flex;
  align-items: center;
  gap: 14px;
  margin-top: 12px;
}

.diag-gw-addr {
  font-size: 12px;
  font-weight: 500;
  color: var(--cs-text);
}

.diag-gw-path {
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.diag-gw-actions {
  display: flex;
  gap: 10px;
  flex-shrink: 0;
}

.diag-kv-row--clients dd {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.diag-client {
  display: flex;
  align-items: center;
  gap: 10px;
}

.diag-tools-head,
.diag-tools-row {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr) 70px;
  gap: 12px;
  align-items: center;
  padding: 8px 10px;
}

.diag-tools-head {
  background: var(--cs-field);
  border-radius: 6px;
  font-size: 10px;
  font-weight: 500;
  color: var(--cs-text-secondary);
  margin-top: 12px;
}

.diag-tools-row {
  border-bottom: 1px solid var(--cs-border);
  font-size: 10px;
}

.diag-tools-name,
.diag-tools-source {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.diag-tools-source {
  color: var(--cs-text-secondary);
}

.diag-tools-more {
  margin-top: 10px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border: none;
  background: transparent;
  color: var(--cs-brand);
  font-size: 10px;
  font-weight: 500;
  font-family: inherit;
  cursor: pointer;
  padding: 0;
}
</style>
