<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, Catalog, clients, Clients, Instructions, label, type Client } from '../../services/plugins'
import { fetchInjectionStatus, injectMcp, removeMcpInjection } from '../../services/mcp'
import './plugins.css'

const { t } = useI18n()
const route = useRoute()
const tr = (key: string) => t('plugins.' + key)
const catalog = ref(new Catalog())
const saved = ref(new Clients())
const draft = ref(new Clients())
const rules = ref(new Instructions())
const editingRules = ref(false)
const reviewing = ref(false)
const busy = ref(false)
const error = ref('')
const ready = ref(false)
const changed = computed(() =>
  clients.filter((c) =>
    editingRules.value
      ? rules.value.clients[c] &&
        !!rules.value.text.trim() &&
        rules.value.text !== catalog.value.sections?.[c]
      : draft.value[c] !== saved.value[c],
  ),
)
const file = (c: Client) =>
  editingRules.value
    ? c === 'claude'
      ? '~/.claude/CLAUDE.md'
      : '~/.codex/AGENTS.md'
    : c === 'claude'
      ? '~/.claude.json · mcpServers.portico'
      : '~/.codex/config.toml · mcp_servers.portico'
function reset(mode: boolean) {
  editingRules.value = mode
  reviewing.value = false
  draft.value = new Clients(saved.value)
  rules.value = Instructions.createFrom(JSON.stringify(catalog.value.instructions))
  error.value = ''
}
async function load(mode = false) {
  busy.value = true
  try {
    catalog.value = await api.List()
    for (const c of clients) saved.value[c] = await fetchInjectionStatus(c)
    reset(mode)
    ready.value = true
  } catch {
    error.value = tr('failed')
  } finally {
    busy.value = false
  }
}
async function commit() {
  if (!reviewing.value || !changed.value.length || busy.value) return
  busy.value = true
  try {
    if (editingRules.value) {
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
    await load()
  } catch {
    error.value = tr('conflict') + ' · ' + tr('failed')
  } finally {
    busy.value = false
  }
}
onMounted(() => load(route.query.view === 'instructions'))
</script>
<template>
  <section class="cs-page pg" :inert="busy">
    <header class="cs-page-head">
      <h1 class="cs-page-title">{{ tr(reviewing ? 'reviewSettings' : 'clientSettings') }}</h1>
      <div class="pg-row">
        <button class="cs-btn" @click="reset(false)">{{ tr('cancel') }}</button>
        <button v-if="reviewing" class="cs-btn" @click="reviewing = false">{{ tr('backEdit') }}</button>
        <button
          class="cs-btn cs-btn--primary"
          :disabled="!ready || !changed.length"
          @click="reviewing ? commit() : (reviewing = true)"
        >
          {{ tr(reviewing ? 'write' : 'reviewSettings') }}
        </button>
      </div>
    </header>
    <p v-if="error" class="pg-alert" role="alert">{{ error }}</p>
    <template v-if="reviewing">
      <section v-for="c in changed" :key="c" class="cs-card pg-box pg-stack">
        <h2>{{ label[c] }} · {{ file(c) }}</h2>
        <pre class="pg-code">
− {{ editingRules ? catalog.sections?.[c] || '—' : tr(saved[c] ? 'enabled' : 'off') }}</pre
        >
        <pre class="pg-code">+ {{ editingRules ? rules.text : tr(draft[c] ? 'enabled' : 'off') }}</pre>
      </section>
    </template>
    <template v-else>
      <nav class="cs-card pg-row pg-pad">
        <RouterLink to="/settings">← {{ tr('settingsBack') }}</RouterLink>
        <button class="cs-btn" :class="{ 'cs-btn--primary': editingRules }" @click="editingRules = true">
          {{ tr('instructions') }}
        </button>
        <button class="cs-btn" :class="{ 'cs-btn--primary': !editingRules }" @click="editingRules = false">
          {{ tr('access') }}
        </button>
      </nav>
      <section class="cs-card pg-box pg-stack">
        <h2 class="cs-section-title">{{ tr(editingRules ? 'instructions' : 'cli') }}</h2>
        <p class="pg-muted">{{ tr(editingRules ? 'sectionHint' : 'syncHint') }}</p>
        <textarea v-if="editingRules" v-model="rules.text" rows="12" class="cs-textarea pg-code" />
        <div class="pg-pair">
          <label v-for="c in clients" :key="c" class="cs-card pg-pad">
            {{ label[c] }}
            <input v-if="editingRules" v-model="rules.clients[c]" type="checkbox" />
            <button
              v-else
              class="pg-switch"
              style="float: right"
              role="switch"
              :aria-label="label[c]"
              :aria-checked="draft[c]"
              @click="draft[c] = !draft[c]"
            />
            <small>{{ file(c) }}</small>
          </label>
        </div>
      </section>
      <div v-if="!editingRules" class="pg-columns">
        <section class="cs-card pg-box pg-stack">
          <h2 class="cs-section-title">{{ tr('sync') }}</h2>
          <div v-for="c in clients" :key="c" class="pg-hint">
            <strong>{{ label[c] }}</strong>
            <p>~/.{{ c }}/skills/</p>
            <p>
              ~/.{{ c }}/{{ c === 'claude' ? 'CLAUDE.md' : 'AGENTS.md' }} ·
              {{ tr(catalog.sections?.[c] ? 'pending' : 'off') }}
            </p>
            <template v-for="p in catalog.plugins" :key="p.id">
              <p v-for="r in p.resources.filter((r) => r.status[c] !== 'off')" :key="r.id">
                {{ r.title }} · {{ tr(r.status[c] || 'off') }}
              </p>
            </template>
          </div>
        </section>
        <aside class="cs-card pg-box pg-stack">
          <h2 class="cs-section-title">{{ tr('contents') }}</h2>
          <RouterLink class="cs-btn" to="/plugins?view=skill">{{ tr('skill') }}</RouterLink>
          <RouterLink class="cs-btn" to="/plugins?view=mcp">{{ tr('mcp') }}</RouterLink>
          <RouterLink class="cs-btn" to="/mcp/diagnostics">{{ tr('diagnostics') }}</RouterLink>
        </aside>
      </div>
    </template>
  </section>
</template>
<style scoped>
pre {
  white-space: pre-wrap;
}
</style>
