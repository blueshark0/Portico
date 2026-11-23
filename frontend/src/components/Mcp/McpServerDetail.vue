<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Activity } from 'lucide-vue-next'
import { isOAuthServer } from './useMcpServers'
import {
  ServerType,
  type McpServerRecord,
  type ToolInfo,
  type UpstreamStatus,
} from '../../services/mcp'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'

// 选中服务的详情卡：传输方式、命令或地址、OAuth 授权、最近错误与工具预览。
// 所有动作都通过事件交回页面；这里不注册全局监听，也不直接操作路由。
const props = defineProps<{
  server: McpServerRecord
  status?: UpstreamStatus
  tools: ToolInfo[]
  oauthState: { busyId: number; pending: { serverId: number; url: string } | null }
  testing: boolean
}>()
const emit = defineEmits<{
  (event: 'edit', server: McpServerRecord): void
  (event: 'test', server: McpServerRecord): void
  (event: 'authorize', server: McpServerRecord): void
  (event: 'clear-authorization', server: McpServerRecord): void
  (event: 'open-diagnostics', server: McpServerRecord): void
}>()

const { t } = useI18n()

// OAuth 服务的授权情况只能从连接状态推断：连上即已授权，needs_auth 即未授权，
// 其余（连接中、失败、未启用）不下结论。
const oauthSummary = (server: McpServerRecord) => {
  const state = server.enabled ? props.status?.state : undefined
  if (state === 'needs_auth') return t('mcpPage.detail.oauthNeeded')
  if (state === 'connected') return t('mcpPage.detail.oauthAuthorized')
  return t('mcpPage.detail.oauthOther')
}

const needsAuth = (server: McpServerRecord) =>
  server.enabled && props.status?.state === 'needs_auth'

const isAuthorized = (server: McpServerRecord) =>
  server.enabled && props.status?.state === 'connected'

const pendingAuthUrl = (server: McpServerRecord) =>
  props.oauthState.pending?.serverId === server.id ? props.oauthState.pending.url : ''

const copyAuthLink = async (server: McpServerRecord) => {
  try {
    await navigator.clipboard.writeText(pendingAuthUrl(server))
    showToast(t('mcpPage.messages.linkCopied'), 'success')
  } catch (error) {
    showToast(getErrorMessage(error, t('mcpPage.messages.copyFailed')), 'error')
  }
}

const transportLabel = (server: McpServerRecord) =>
  server.type === ServerType.ServerTypeStdio ? 'stdio' : 'Streamable HTTP'

const serverCommand = (server: McpServerRecord) => {
  if (server.type === ServerType.ServerTypeStdio) {
    return [server.command, ...(server.args ?? [])].filter(Boolean).join(' ')
  }
  return server.url ?? ''
}

const openEdit = (server: McpServerRecord) => emit('edit', server)
const runTest = (server: McpServerRecord) => emit('test', server)
const authorize = (server: McpServerRecord) => emit('authorize', server)
const clearAuthorization = (server: McpServerRecord) => emit('clear-authorization', server)
const openDiagnostics = (server: McpServerRecord) => emit('open-diagnostics', server)
</script>

<template>
  <div class="cs-card cs-card-pad mcp-detail">
    <h2 class="mcp-detail-name cs-mono">{{ server.name }}</h2>
    <span class="cs-pill" :class="server.enabled ? 'cs-pill--success' : 'cs-pill--warning'">
      {{ server.enabled ? t('mcpPage.detail.enabled') : t('mcpPage.detail.disabled') }}
    </span>

    <p class="mcp-detail-label">{{ t('mcpPage.detail.transport') }}</p>
    <p class="mcp-detail-value cs-mono">{{ transportLabel(server) }}</p>

    <p class="mcp-detail-label">
      {{ server.type === ServerType.ServerTypeStdio ? t('mcpPage.detail.command') : t('mcpPage.detail.url') }}
    </p>
    <div class="mcp-command cs-mono">{{ serverCommand(server) }}</div>

    <template v-if="isOAuthServer(server)">
      <p class="mcp-detail-label">{{ t('mcpPage.detail.auth') }}</p>
      <p class="mcp-detail-value">{{ oauthSummary(server) }}</p>
      <div v-if="server.enabled" class="mcp-oauth-actions">
        <button
          type="button"
          class="cs-btn"
          :class="{ 'cs-btn--primary': needsAuth(server) }"
          :disabled="oauthState.busyId !== 0"
          @click="authorize(server)"
        >
          {{
            oauthState.busyId === server.id
              ? t('mcpPage.actions.authorizing')
              : needsAuth(server)
                ? t('mcpPage.actions.authorize')
                : t('mcpPage.actions.reauthorize')
          }}
        </button>
        <button
          v-if="isAuthorized(server)"
          type="button"
          class="cs-btn"
          :disabled="oauthState.busyId !== 0"
          @click="clearAuthorization(server)"
        >
          {{ t('mcpPage.actions.clearAuth') }}
        </button>
      </div>
      <p v-if="pendingAuthUrl(server)" class="mcp-oauth-pending">
        {{ t('mcpPage.detail.oauthPending') }}
        <button type="button" class="mcp-oauth-link" @click="copyAuthLink(server)">
          {{ t('mcpPage.detail.oauthCopyLink') }}
        </button>
      </p>
    </template>

    <template v-if="status?.error">
      <p class="mcp-detail-label">{{ t('mcpPage.detail.lastError') }}</p>
      <p class="mcp-detail-error">{{ status?.error }}</p>
    </template>

    <h3 class="mcp-tools-title">{{ t('mcpPage.detail.toolsTitle') }}</h3>
    <hr class="cs-divider" />
    <div v-if="tools.length === 0" class="mcp-tools-empty">
      {{ t('mcpPage.detail.toolsEmpty') }}
    </div>
    <div v-for="tool in tools.slice(0, 8)" :key="tool.publicName" class="mcp-tool-row">
      <span class="cs-mono">{{ tool.upstreamName }}</span>
    </div>
    <p v-if="tools.length > 8" class="mcp-tools-more">
      {{ t('mcpPage.detail.toolsMore', { count: tools.length - 8 }) }}
    </p>

    <div class="mcp-detail-actions">
      <button type="button" class="cs-btn" @click="openEdit(server)">
        {{ t('mcpPage.actions.edit') }}
      </button>
      <button
        type="button"
        class="cs-btn cs-btn--primary"
        :disabled="testing"
        @click="runTest(server)"
      >
        {{ testing ? t('mcpPage.actions.testing') : t('mcpPage.actions.test') }}
      </button>
    </div>
    <button type="button" class="cs-btn cs-btn--tint mcp-diag-btn" @click="openDiagnostics(server)">
      <Activity :size="14" :stroke-width="2" />
      {{ t('mcpPage.actions.openDiagnostics') }}
    </button>
  </div>
</template>

<style scoped>
.mcp-detail {
  display: flex;
  flex-direction: column;
  gap: 10px;
  position: sticky;
  top: 0;
}

.mcp-detail-name {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
  color: var(--cs-text);
}

.mcp-detail .cs-pill {
  align-self: flex-start;
}

.mcp-detail-label {
  margin: 10px 0 0;
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.mcp-detail-value {
  margin: 0;
  font-size: 13px;
  font-weight: 500;
  color: var(--cs-text);
}

.mcp-command {
  background: var(--cs-field);
  border: 1px solid var(--cs-border);
  border-radius: var(--cs-r-field);
  padding: 12px 10px;
  font-size: 10px;
  color: var(--cs-text);
  word-break: break-all;
  user-select: text;
}

.mcp-oauth-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 9px;
  margin-top: 8px;
}

.mcp-oauth-pending {
  margin: 8px 0 0;
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.mcp-oauth-link {
  padding: 0;
  border: 0;
  background: none;
  font: inherit;
  color: var(--cs-brand);
  cursor: pointer;
  text-decoration: underline;
}

.mcp-detail-error {
  margin: 0;
  font-size: 11px;
  color: var(--cs-danger);
  word-break: break-all;
}

.mcp-tools-title {
  margin: 14px 0 0;
  font-size: 14px;
  font-weight: 700;
  color: var(--cs-text);
}

.mcp-tools-empty {
  font-size: 11px;
  color: var(--cs-text-secondary);
  padding: 10px 0;
}

.mcp-tool-row {
  padding: 8px 0;
  border-bottom: 1px solid var(--cs-border);
  font-size: 10px;
  font-weight: 500;
  color: var(--cs-text);
}

.mcp-tools-more {
  margin: 8px 0 0;
  font-size: 10px;
  color: var(--cs-text-secondary);
}

.mcp-detail-actions {
  display: flex;
  gap: 9px;
  margin-top: 12px;
}

.mcp-diag-btn {
  margin-top: 4px;
  width: 100%;
}

@media (max-width: 1100px) {
  .mcp-detail {
    position: static;
  }
}
</style>
