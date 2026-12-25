<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Ellipsis, Plug, Plus } from 'lucide-vue-next'
import BaseModal from '../common/BaseModal.vue'
import McpCliCard from './McpCliCard.vue'
import McpEditorModal from './McpEditorModal.vue'
import McpServerDetail from './McpServerDetail.vue'
import { useMcpServers } from './useMcpServers'
import {
  ServerType,
  testMcpConnection,
  type McpServerRecord,
} from '../../services/mcp'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'

const { t } = useI18n()
const router = useRouter()

const {
  servers,
  statuses,
  tools,
  editorState,
  confirmState,
  loadAll,
  refreshStatuses,
  injections,
  injecting,
  toggleInjection,
  openCreate,
  openEdit,
  closeEditor,
  submitEditor,
  submitEditorAndTest,
  toggleEnabled,
  oauthState,
  authorize,
  clearAuthorization,
  askDelete,
  confirmDelete,
} = useMcpServers(t)

const selectedId = ref<number | null>(null)
const menuFor = ref(0)
const testingId = ref(0)

let pollTimer: number | undefined
let disposed = false

// RuntimeSnapshot 始终刷新状态，仅在 catalogRevision 变化时携带完整工具清单。
const refreshRuntime = () => {
  if (disposed || document.hidden) return
  void refreshStatuses({ skipIfLoading: true })
}

onMounted(async () => {
  await loadAll()
  if (disposed) return
  pollTimer = window.setInterval(refreshRuntime, 1000)
  window.addEventListener('click', closeMenu)
})

onUnmounted(() => {
  disposed = true
  if (pollTimer !== undefined) window.clearInterval(pollTimer)
  window.removeEventListener('click', closeMenu)
})

const statusMap = computed(() => statuses.value)

const statusOf = (server: McpServerRecord) => {
  if (!server.enabled) return { tone: 'warning', label: t('mcpPage.status.disabled') }
  const state = statusMap.value[server.id]?.state
  if (state === 'connected') return { tone: 'success', label: t('mcpPage.status.connected') }
  if (state === 'failed') return { tone: 'danger', label: t('mcpPage.status.failed') }
  if (state === 'needs_auth') return { tone: 'warning', label: t('mcpPage.status.needsAuth') }
  return { tone: 'muted', label: t('mcpPage.status.connecting') }
}

const toolCountOf = (server: McpServerRecord) => statusMap.value[server.id]?.toolCount ?? 0

const enabledCount = computed(() => servers.value.filter((s) => s.enabled).length)
const totalTools = computed(() =>
  servers.value.reduce((sum, s) => sum + (s.enabled ? toolCountOf(s) : 0), 0),
)

const selectedServer = computed(
  () => servers.value.find((s) => s.id === selectedId.value) ?? servers.value[0] ?? null,
)

const selectedTools = computed(() =>
  selectedServer.value ? tools.value.filter((tool) => tool.serverId === selectedServer.value!.id) : [],
)

const transportLabel = (server: McpServerRecord) =>
  server.type === ServerType.ServerTypeStdio ? 'stdio' : 'Streamable HTTP'

const serverSubtitle = (server: McpServerRecord) =>
  [
    transportLabel(server),
    server.type === ServerType.ServerTypeStdio ? t('mcpPage.localProcess') : t('mcpPage.remoteService'),
    t('mcpPage.toolCount', { count: toolCountOf(server) }),
  ].join(' · ')

const closeMenu = () => {
  menuFor.value = 0
}

const toggleMenu = (id: number) => {
  menuFor.value = menuFor.value === id ? 0 : id
}

const runTest = async (server: McpServerRecord) => {
  if (testingId.value) return
  testingId.value = server.id
  try {
    const result = await testMcpConnection(server)
    if (result.success) {
      showToast(t('mcpPage.messages.testOk', { count: result.toolCount, ms: result.durationMs }))
    } else if (result.needsAuth) {
      showToast(t('mcpPage.messages.needsAuth'))
    } else {
      showToast(t('mcpPage.messages.testErr', { error: result.error ?? '' }), 'error')
    }
  } catch (error) {
    showToast(getErrorMessage(error, t('mcpPage.messages.testFailed')), 'error')
  } finally {
    testingId.value = 0
  }
}

const openDiagnostics = (server?: McpServerRecord) => {
  if (server) {
    void router.push({ path: '/mcp/diagnostics', query: { view: 'upstream', server: String(server.id) } })
  } else {
    void router.push({ path: '/mcp/diagnostics' })
  }
}

</script>

<template>
  <div class="cs-page" @click="closeMenu">
    <div class="cs-page-head">
      <div>
        <button class="cs-btn" @click="router.push('/plugins')">← {{ t('shell.nav.plugins') }}</button>
        <h1 class="cs-page-title">{{ t('mcpPage.title') }}</h1>
        <p class="cs-page-sub">{{ t('mcpPage.subtitle') }}</p>
      </div>
      <div class="cs-page-actions">
        <button type="button" class="cs-btn" @click="openDiagnostics()">
          {{ t('mcpPage.actions.diagnostics') }}
        </button>
        <button type="button" class="cs-btn cs-btn--primary" @click="openCreate">
          <Plus :size="14" :stroke-width="2" />
          {{ t('mcpPage.actions.create') }}
        </button>
      </div>
    </div>

    <McpCliCard :injections="injections" :injecting="injecting" @toggle="toggleInjection" />

    <div class="mcp-grid">
      <div class="cs-card cs-card-pad mcp-list">
        <h2 class="cs-card-title">{{ t('mcpPage.list.title') }}</h2>
        <p class="cs-section-sub">
          {{ t('mcpPage.list.summary', { enabled: enabledCount, tools: totalTools }) }}
        </p>

        <div v-if="servers.length === 0" class="cs-empty">{{ t('mcpPage.list.empty') }}</div>

        <button
          v-for="server in servers"
          :key="server.id"
          type="button"
          class="mcp-row"
          :class="{ selected: selectedServer?.id === server.id }"
          @click.stop="selectedId = server.id"
        >
          <span class="mcp-avatar"><Plug :size="16" :stroke-width="2" /></span>
          <span class="mcp-main">
            <span class="mcp-name cs-mono">{{ server.name }}</span>
            <span class="mcp-sub">{{ serverSubtitle(server) }}</span>
          </span>
          <span class="cs-pill" :class="`cs-pill--${statusOf(server).tone}`">
            {{ statusOf(server).label }}
          </span>
          <span class="cs-menu-anchor" @click.stop>
            <button type="button" class="mcp-kebab" @click="toggleMenu(server.id)">
              <Ellipsis :size="16" :stroke-width="2" />
            </button>
            <div v-if="menuFor === server.id" class="cs-menu">
              <button type="button" class="cs-menu-item" @click="openEdit(server); closeMenu()">
                {{ t('mcpPage.menu.edit') }}
              </button>
              <button type="button" class="cs-menu-item" @click="toggleEnabled(server); closeMenu()">
                {{ server.enabled ? t('mcpPage.menu.disable') : t('mcpPage.menu.enable') }}
              </button>
              <button type="button" class="cs-menu-item cs-menu-item--danger" @click="askDelete(server); closeMenu()">
                {{ t('mcpPage.menu.delete') }}
              </button>
            </div>
          </span>
        </button>
      </div>

      <McpServerDetail
        v-if="selectedServer"
        :server="selectedServer"
        :status="statusMap[selectedServer.id]"
        :tools="selectedTools"
        :oauth-state="oauthState"
        :testing="testingId === selectedServer.id"
        @edit="openEdit"
        @test="runTest"
        @authorize="authorize"
        @clear-authorization="clearAuthorization"
        @open-diagnostics="openDiagnostics"
      />
    </div>

    <McpEditorModal
      :state="editorState"
      @close="closeEditor"
      @submit="submitEditor"
      @submit-and-test="submitEditorAndTest"
    />

    <BaseModal
      :open="confirmState.open"
      :title="t('mcpPage.delete.title')"
      width="narrow"
      @close="confirmState.open = false"
    >
      <p class="mcp-delete-body">
        {{ t('mcpPage.delete.body', { name: confirmState.target?.name ?? '' }) }}
      </p>
      <template #footer>
        <button type="button" class="cs-btn" @click="confirmState.open = false">
          {{ t('common.cancel') }}
        </button>
        <button
          type="button"
          class="cs-btn cs-btn--danger"
          :disabled="confirmState.busy"
          @click="confirmDelete"
        >
          {{ t('mcpPage.delete.confirm') }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
.mcp-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.9fr) minmax(340px, 1fr);
  gap: 18px;
  align-items: start;
}

.mcp-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.mcp-list .cs-section-sub {
  margin-bottom: 8px;
}

.mcp-row {
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 88px;
  padding: 12px 14px;
  border-radius: var(--cs-r-row);
  border: 1px solid var(--cs-border);
  background: var(--cs-surface);
  font-family: inherit;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.12s ease, background 0.12s ease;
}

.mcp-row.selected {
  background: var(--cs-brand-tint);
  border-color: var(--cs-brand-tint-border);
}

.mcp-avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--cs-text-secondary);
  flex-shrink: 0;
  width: 20px;
}

.mcp-main {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  flex: 1;
}

.mcp-name {
  font-size: 12px;
  font-weight: 500;
  color: var(--cs-text);
}

.mcp-sub {
  font-size: 10px;
  color: var(--cs-text-secondary);
}

.mcp-kebab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: none;
  background: transparent;
  color: var(--cs-text-secondary);
  cursor: pointer;
  padding: 4px 8px;
  border-radius: 6px;
}

.mcp-kebab:hover {
  background: var(--cs-row-hover);
}

.mcp-delete-body {
  margin: 0 0 12px;
  font-size: 12px;
  color: var(--cs-text);
  line-height: 1.7;
}

@media (max-width: 1100px) {
  .mcp-grid {
    grid-template-columns: 1fr;
  }
}
</style>
