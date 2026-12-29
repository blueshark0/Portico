<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, CodeXml, Eye, FileText, Info, Settings2, Terminal } from 'lucide-vue-next'
import { api, Catalog, clients, Clients, Instructions, label } from '../../services/plugins'
import { fetchInjectionStatus, injectMcp, removeMcpInjection } from '../../services/mcp'
import brandClaude from '../../assets/icons/brand-claude.svg'
import brandCodex from '../../assets/icons/brand-codex.svg'
import ClientChangePreview from './ClientChangePreview.vue'
import './plugins.css'

const { t } = useI18n()
const tr = (key: string) => t('plugins.' + key)
const route = useRoute()
const router = useRouter()
const editingRules = route.meta.clientPage === 'instructions'
const reviewing = computed(() => route.query.review === '1')
const fromSettings = route.meta.nav === 'settings'
const pageTitle = fromSettings ? 'clientSettings' : editingRules ? 'instructions' : 'access'
const previewTitle = editingRules ? 'confirmRules' : 'confirmAccess'
const intro = editingRules ? 'rulesIntro' : 'accessIntro'
const previewHint = editingRules ? 'sectionHint' : 'gatewayReviewHint'
const catalog = ref(new Catalog())
const saved = ref(new Clients())
const draft = ref(new Clients())
const rules = ref(new Instructions())
const busy = ref(false)
const ready = ref(false)
const error = ref('')
const gutter = ref<HTMLElement>()
const headings = ref<HTMLElement>()
const lines = computed(() => rules.value.text.split('\n'))
const instructionFile = { claude: '~/.claude/CLAUDE.md', codex: '~/.codex/AGENTS.md' }
const gatewayFile = {
  claude: '~/.claude.json · mcpServers.portico',
  codex: '~/.codex/config.toml · mcp_servers.portico',
}
const changed = computed(() =>
  clients.filter((c) =>
    editingRules
      ? rules.value.clients[c] &&
        !!rules.value.text.trim() &&
        rules.value.text !== catalog.value.sections?.[c]
      : draft.value[c] !== saved.value[c],
  ),
)
const emptyReason = computed(() => {
  if (!editingRules) return 'gatewayUnchanged'
  if (!clients.some((c) => rules.value.clients[c])) return 'noTargets'
  return rules.value.text.trim() ? 'rulesUnchanged' : 'empty_instructions'
})
const sync = computed(() => {
  const resources = catalog.value.plugins.flatMap((p) => p.resources)
  return clients.map((client) => {
    const active = resources.filter((r) => r.status[client] && r.status[client] !== 'off')
    const skills = active.filter((r) => r.kind === 'skill')
    const skillsWritten = skills.every((r) => r.status[client] === 'pending')
    const hasRules = !!catalog.value.sections?.[client]
    const needsAttention = active.some((r) =>
      ['failed', 'conflict', 'retry', 'needs_auth', 'gatewayConflict'].includes(r.status[client] || ''),
    )
    return {
      client,
      active,
      hasRules,
      needsAttention,
      skillStatus: !skills.length ? 'unwritten' : skillsWritten ? 'written' : 'attention',
      synced: hasRules && skills.length > 0 && !needsAttention,
    }
  })
})
function syncEditor(event: Event) {
  const { scrollTop, scrollLeft } = event.target as HTMLTextAreaElement
  if (gutter.value) gutter.value.scrollTop = scrollTop
  if (headings.value) headings.value.style.transform = `translate(${-scrollLeft}px, ${-scrollTop}px)`
}
function leave() {
  if (fromSettings) return router.replace('/settings')
  if (editingRules) return router.replace('/')
  const { view, source } = route.query
  const query: Record<string, string> = {}
  if (view === 'mcp' || view === 'skill') query.view = view
  if (source === 'official' || source === 'third' || source === 'custom') query.source = source
  return router.replace({ path: '/plugins', query })
}
function review() {
  error.value = ''
  void router.push({ path: route.path, query: { ...route.query, review: '1' } })
}
function backToEdit() {
  error.value = ''
  router.back()
}
async function load() {
  busy.value = true
  error.value = ''
  try {
    catalog.value = await api.List()
    if (editingRules) {
      rules.value = Instructions.createFrom(JSON.stringify(catalog.value.instructions))
    } else {
      for (const c of clients) saved.value[c] = await fetchInjectionStatus(c)
      draft.value = new Clients(saved.value)
    }
    ready.value = true
  } catch {
    error.value = tr('failed')
  } finally {
    busy.value = false
  }
}
async function commit() {
  if (!ready.value || !reviewing.value || !changed.value.length || busy.value) return
  busy.value = true
  error.value = ''
  const preview = route.fullPath
  try {
    if (editingRules) {
      const current = await api.List()
      const target = new Clients()
      for (const c of changed.value) {
        if (current.sections?.[c] !== catalog.value.sections?.[c]) throw Error()
        target[c] = true
      }
      await api.Instructions(new Instructions({ clients: target, text: rules.value.text }))
    } else {
      for (const c of changed.value) {
        if ((await fetchInjectionStatus(c)) !== saved.value[c]) throw Error()
        await (draft.value[c] ? injectMcp : removeMcpInjection)(c)
        saved.value[c] = await fetchInjectionStatus(c)
        if (saved.value[c] !== draft.value[c]) throw Error()
      }
    }
    if (route.fullPath === preview) await leave()
  } catch {
    error.value = tr('conflict') + ' · ' + tr('failed')
  } finally {
    busy.value = false
  }
}
onMounted(async () => {
  // 刷新后草稿已丢失，不能用已保存的配置代替。
  if (reviewing.value)
    await router.replace({ path: route.path, query: { ...route.query, review: undefined } })
  await load()
})
</script>

<template>
  <section class="cs-page pg client-page" :inert="busy" :aria-busy="busy">
    <button class="pg-link pg-back" @click="reviewing ? backToEdit() : leave()">
      <ArrowLeft :size="16" />{{
        tr(
          reviewing
            ? 'backEdit'
            : fromSettings
              ? 'backSettings'
              : editingRules
                ? 'backDashboard'
                : 'backPlugins',
        )
      }}
    </button>
    <header class="cs-page-head">
      <div>
        <h1 class="cs-page-title">{{ tr(reviewing ? previewTitle : pageTitle) }}</h1>
        <p class="cs-page-sub">{{ tr(reviewing ? previewHint : intro) }}</p>
      </div>
      <div v-if="!reviewing" class="cs-page-actions">
        <button class="cs-btn" @click="leave">{{ tr('cancel') }}</button>
        <button class="cs-btn cs-btn--primary" :disabled="!ready" @click="review">
          <Eye :size="16" />{{ tr('reviewSettings') }}
        </button>
      </div>
    </header>
    <nav v-if="!reviewing && fromSettings" class="pg-filter">
      <button :aria-pressed="!editingRules" @click="router.push('/settings/clients')">
        {{ tr('access') }}
      </button>
      <button :aria-pressed="editingRules" @click="router.push('/settings/clients/instructions')">
        {{ tr('instructions') }}
      </button>
    </nav>
    <div v-if="error" class="pg-alert pg-between" role="alert">
      {{ error }}
      <button v-if="!ready" class="pg-link" @click="load">{{ tr('retryAction') }}</button>
    </div>
    <p v-if="!ready && busy" class="pg-muted">{{ tr('working') }}</p>

    <ClientChangePreview
      v-if="ready && reviewing"
      :instructions="editingRules"
      :changed="changed"
      :files="editingRules ? instructionFile : gatewayFile"
      :sections="catalog.sections"
      :text="rules.text"
      :gateway="draft"
      :empty-reason="emptyReason"
      @back="backToEdit"
      @commit="commit"
    />

    <div v-else-if="ready && editingRules" class="pg-columns">
      <section class="cs-card panel">
        <div class="pg-row">
          <h2 class="cs-section-title">{{ tr('instructionContent') }}</h2>
          <span class="cs-pill cs-pill--brand">{{ tr('shared') }}</span>
          <span class="pg-muted format">Markdown</span>
        </div>
        <p class="pg-muted">{{ tr('rulesHint') }}</p>
        <div class="editor">
          <div ref="gutter" class="lines" aria-hidden="true">
            <div v-for="i in lines.length" :key="i">{{ i }}</div>
          </div>
          <div class="input-wrap">
            <textarea
              v-model="rules.text"
              :aria-label="tr('instructionContent')"
              wrap="off"
              :placeholder="tr('rulesPlaceholder')"
              spellcheck="false"
              @scroll="syncEditor"
            />
            <div ref="headings" class="headings" aria-hidden="true">
              <div v-for="(line, i) in lines" :key="i">{{ /^#{1,6}\s/.test(line) ? line : '' }}</div>
            </div>
          </div>
        </div>
        <p class="pg-muted">{{ tr('sectionHint') }}</p>
      </section>
      <aside class="cs-card panel">
        <h2 class="cs-section-title">{{ tr('writeLocations') }}</h2>
        <div v-for="c in clients" :key="c" class="destination">
          <div class="pg-between">
            <strong>{{ label[c] }}</strong>
            <button
              class="pg-switch"
              role="switch"
              :aria-label="label[c]"
              :aria-checked="rules.clients[c]"
              @click="rules.clients[c] = !rules.clients[c]"
            />
          </div>
          <p class="pg-muted cs-mono">{{ instructionFile[c] }}</p>
        </div>
        <h3 class="cs-card-title">{{ tr('related') }}</h3>
        <div class="pg-between">
          <RouterLink class="pg-link" to="/plugins?view=skill">
            <FileText :size="16" />{{ tr('allSkills') }}
          </RouterLink>
          <span class="pg-muted">{{ tr('overview') }}</span>
        </div>
        <div class="pg-hint tip">
          <Info :size="17" />
          <div>
            <strong>{{ tr('independentRules') }}</strong>
            <p>{{ tr('keepRules') }}</p>
          </div>
        </div>
      </aside>
    </div>

    <template v-else-if="ready">
      <section class="cs-card gateway">
        <h2 class="cs-card-title">{{ tr('gatewayAccess') }}</h2>
        <p class="pg-muted">{{ tr('syncHint') }}</p>
        <div class="pg-pair">
          <div v-for="c in clients" :key="c" class="cs-card pg-row gateway-client">
            <img :src="c === 'claude' ? brandClaude : brandCodex" alt="" width="22" height="22" />
            <div>
              <strong>{{ label[c] }}</strong>
              <small>{{ tr(saved[c] ? 'gatewayOn' : 'gatewayOff') }}</small>
            </div>
            <button
              class="pg-switch"
              role="switch"
              :aria-label="label[c]"
              :aria-checked="draft[c]"
              @click="draft[c] = !draft[c]"
            />
          </div>
        </div>
        <p class="pg-muted">{{ tr('restartHint') }}</p>
      </section>

      <div class="pg-columns">
        <section class="cs-card panel">
          <h2 class="cs-section-title">{{ tr('localStatus') }}</h2>
          <p class="pg-muted">{{ tr('readOnlyHint') }}</p>
          <div
            v-for="{ client: c, active, hasRules, skillStatus, synced, needsAttention } in sync"
            :key="c"
            class="cs-card local"
          >
            <div class="pg-row">
              <span class="icon"><component :is="c === 'claude' ? CodeXml : Terminal" :size="20" /></span>
              <h3 class="cs-card-title">{{ label[c] }}</h3>
              <span v-if="synced" class="cs-pill cs-pill--success">{{ tr('synced') }}</span>
              <span v-else-if="needsAttention" class="cs-pill cs-pill--warning">{{ tr('attention') }}</span>
            </div>
            <div class="file-row">
              <span>{{ tr('skillDirectory') }}</span
              ><code>~/.{{ c }}/skills/</code><span>{{ tr(skillStatus) }}</span>
            </div>
            <div class="file-row">
              <span>{{ tr('instructions') }}</span
              ><code>{{ instructionFile[c] }}</code>
              <span :class="{ written: hasRules }">{{ tr(hasRules ? 'written' : 'unwritten') }}</span>
            </div>
            <details v-if="active.length">
              <summary>{{ tr('resourceStatus') }} ({{ active.length }})</summary>
              <div v-for="r in active" :key="r.id" class="pg-between">
                {{ r.title
                }}<span>{{
                  tr(
                    r.status[c] === 'pending'
                      ? r.kind === 'skill'
                        ? 'skillPending'
                        : 'unverified'
                      : r.status[c] || 'off',
                  )
                }}</span>
              </div>
            </details>
          </div>
          <div class="pg-hint tip">
            <Info :size="17" />
            <div>
              <strong>{{ tr('verifySession') }}</strong>
              <p>{{ tr('localReady') }}</p>
            </div>
          </div>
        </section>
        <aside class="cs-card panel">
          <h2 class="cs-section-title">{{ tr('resourceManagement') }}</h2>
          <p class="pg-muted">{{ tr('resourceHint') }}</p>
          <RouterLink class="cs-btn" to="/plugins?view=skill"
            ><Settings2 :size="15" />{{ tr('manageSkills') }}</RouterLink
          >
          <RouterLink class="cs-btn" to="/plugins?view=mcp">{{ tr('manageMcp') }}</RouterLink>
          <RouterLink class="cs-btn" to="/mcp/diagnostics">{{ tr('diagnostics') }}</RouterLink>
          <h3 class="cs-card-title">{{ tr('syncMethod') }}</h3>
          <p class="pg-muted">{{ tr('keepResources') }}</p>
        </aside>
      </div>
    </template>
  </section>
</template>

<style scoped>
.client-page {
  padding-top: 22px;
  gap: 16px;
}
.pg-back {
  gap: 8px;
  font-size: 13px;
}
.cs-page-head {
  flex-wrap: wrap;
  margin-bottom: 5px;
}
.cs-page-actions .cs-btn {
  min-width: 84px;
}
.cs-page-actions .cs-btn--primary,
aside .cs-btn {
  min-width: 120px;
}
.pg-columns {
  gap: 20px;
}
.panel {
  display: flex;
  flex-direction: column;
  gap: 20px;
  padding: 22px;
  min-width: 0;
}
.panel > a {
  align-self: flex-start;
}
.pg-muted,
.tip {
  color: var(--cs-info-text);
}
.format,
.local .cs-pill,
.gateway-client button {
  margin-left: auto;
}
.destination {
  padding-bottom: 20px;
  border-bottom: 1px solid var(--cs-border);
}
.destination p {
  margin-top: 10px;
}
.tip {
  margin-top: auto;
  display: flex;
  gap: 10px;
  font-size: 13px;
}
.tip svg {
  flex-shrink: 0;
  color: var(--cs-brand);
}
.tip strong,
.local h3 {
  color: var(--cs-text);
}
.tip p {
  margin-top: 5px;
}
.editor {
  display: flex;
  height: 438px;
  background: var(--cs-field);
  border: 1px solid var(--cs-border);
  border-radius: var(--cs-r-field);
  overflow: hidden;
  font: 14px/2.3 var(--cs-font-mono);
}
.editor:focus-within {
  border-color: var(--cs-brand);
}
.lines {
  overflow: hidden;
  padding: 16px;
  text-align: right;
  color: var(--cs-info-text);
  user-select: none;
}
.input-wrap {
  position: relative;
  overflow: hidden;
  flex: 1;
}
.editor textarea {
  padding: 16px 16px 16px 0;
  resize: none;
  width: 100%;
  height: 100%;
  outline: none;
}
.headings {
  color: var(--cs-brand);
  position: absolute;
  top: 16px;
  left: 0;
  white-space: pre;
  pointer-events: none;
  user-select: none;
}
.headings div {
  height: 2.3em;
}
.editor textarea:focus + .headings {
  visibility: hidden;
}
.gateway {
  padding: 14px 18px;
}
.gateway p {
  font-size: 12px;
  margin-top: 6px;
}
.gateway-client {
  padding: 8px 12px;
  gap: 10px;
  border-radius: var(--cs-r-row);
}
.gateway-client small {
  margin-top: 1px;
}
.pg-pair {
  margin-top: 10px;
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.pg-switch {
  width: 36px;
  height: 20px;
  flex-shrink: 0;
}
.pg-switch::after {
  width: 16px;
  height: 16px;
  left: 2px;
  top: 2px;
}
.pg-switch[aria-checked='true']::after {
  transform: translateX(16px);
}
.local {
  padding: 18px;
  color: var(--cs-info-text);
  background: var(--cs-field);
}
.local .pg-row {
  padding-bottom: 16px;
  border-bottom: 1px solid var(--cs-border);
}
.icon {
  display: inline-grid;
  place-items: center;
  width: 38px;
  height: 38px;
  color: var(--cs-brand);
  background: var(--cs-brand-tint);
  border-radius: var(--cs-r-row);
}
.file-row {
  display: grid;
  grid-template-columns: minmax(94px, auto) 1fr auto;
  gap: 12px;
  margin-block: 22px 10px;
}
.file-row code {
  color: var(--cs-text);
}
.written {
  color: var(--cs-success);
}
.local details {
  font-size: 12px;
}
.local details .pg-between {
  margin-top: 6px;
}
@media (max-width: 800px) {
  .pg-pair {
    grid-template-columns: 1fr;
  }
  .panel {
    padding: 16px;
  }
  .file-row {
    grid-template-columns: 1fr auto;
    gap: 6px;
  }
  .file-row code {
    grid-row: 2;
    grid-column: 1 / -1;
  }
}
</style>
