<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, ServerOverride, ServerSettings, SettingEntry, type Resource } from '../../services/plugins'
import { getErrorMessage } from '../../utils/errors'

const props = defineProps<{ owner: string; resource: Resource; settings: ServerSettings; busy: boolean }>()
const emit = defineEmits<{ cancel: []; save: [data: ServerSettings] }>()
const { t } = useI18n()
const tr = (key: string) => t('plugins.' + key)
const base = props.settings
const local = ref(new ServerOverride({
  ...base.local,
  args: [...base.local.args],
  entries: base.local.entries.map((e) => new SettingEntry(e)),
}))
const timeout = ref<number | ''>(local.value.timeout || '')
const resetClient = ref(false)
const testing = ref(false)
const message = ref('')
const confirmed = ref(false)
const target = computed(() => local.value.target.trim() || base.target)
const auth = computed(() => local.value.auth || base.auth || 'none')
const authLabel = (value: string) => value === 'oauth' ? 'OAuth' : tr(value === 'auto' ? 'autoAuth' : 'staticAuth')
const modes = [
  { value: '', label: 'followSource' },
  { value: 'append', label: 'appendArgs' },
  { value: 'replace', label: 'replaceArgs' },
]
const args = computed(() => {
  if (local.value.argsMode === 'replace') return local.value.args
  return local.value.argsMode === 'append' ? [...base.args, ...local.value.args] : base.args
})
const command = computed(() => {
  let hide = false
  return [target.value, ...args.value].map((part) => {
    const masked = hide
    const key = part.split('=')[0]
    const sensitive = /token|secret|pass(word|wd)?|api[-_]?key|authorization|credential|cookie|bearer|private[-_]?key|headers?/i.test(key)
    hide = !masked && sensitive && key.startsWith('-') && !part.includes('=')
    if (masked) return '••••••'
    if (part.includes('://') && /[?@#]/.test(part)) return '••••••'
    if (sensitive && part.includes('=')) return key + '=••••••'
    return !part || /[\s"']/.test(part) ? JSON.stringify(part) : part
  })
})
const endpoint = computed(() => {
  try {
    const url = new URL(target.value)
    return url.origin + url.pathname
  } catch {
    return ''
  }
})
const keyOf = (name: string) => base.http ? name.trim().toLowerCase() : name.trim()
const keys = computed(() => {
  const result = new Map(base.keys.map((name) => [keyOf(name), name]))
  for (const e of local.value.entries) {
    if (!e.key.trim()) continue
    if (e.remove) result.delete(keyOf(e.key))
    else result.set(keyOf(e.key), e.key.trim())
  }
  return [...result.values()]
})
const invalid = computed(() => {
  const names = local.value.entries.map((e) => keyOf(e.key))
  if (names.includes('') || new Set(names).size !== names.length) return 'invalidKeys'
  if (base.http && auth.value !== 'none' && keys.value.some((k) => keyOf(k) === 'authorization')) return 'authHeaderConflict'
  return ''
})
const changedTarget = computed(() => target.value !== (base.local.target || base.target))
const needsConfirm = computed(() => changedTarget.value && keys.value.length > 0)
const blocked = computed(() => props.busy || testing.value || !!invalid.value || (needsConfirm.value && !confirmed.value))
watch([local, timeout, resetClient], () => { message.value = '' }, { deep: true })
watch(target, () => { confirmed.value = false })
function reset() {
  local.value = new ServerOverride()
  timeout.value = ''
  resetClient.value = base.hasClient
}
function data() {
  return new ServerSettings({
    revision: base.revision,
    confirmTarget: confirmed.value,
    resetClient: resetClient.value,
    local: new ServerOverride({
      ...local.value,
      target: local.value.target.trim(),
      timeout: Number(timeout.value),
      args: local.value.argsMode ? [...local.value.args] : [],
      entries: local.value.entries.map((e) => new SettingEntry({ ...e, key: e.key.trim() })),
    }),
  })
}
async function test() {
  if (blocked.value) return
  testing.value = true
  message.value = ''
  try {
    const result = await api.TestSettings(props.owner, props.resource.id, data())
    message.value = tr(result.success ? 'testOK' : result.needsAuth ? 'needs_auth' : 'testFail')
  } catch (e) {
    message.value = tr(getErrorMessage(e, '') === 'stale' ? 'stale' : 'testFail')
  } finally {
    testing.value = false
  }
}
</script>

<template>
  <form class="pg-stack" @submit.prevent="!blocked && emit('save', data())">
    <div class="pg-between">
      <h1 class="cs-page-title">{{ tr('configure') }} · {{ resource.title }}</h1>
      <button type="button" class="pg-link" :disabled="testing" @click="reset">{{ tr('restoreSource') }}</button>
    </div>
    <p class="pg-muted">{{ tr('overrideHint') }}</p>
    <div class="pg-columns" :inert="testing">
      <section class="cs-card pg-box pg-stack">
        <label>
          {{ base.http ? 'URL' : tr('command') }}
          <input v-model="local.target" class="cs-input" :type="base.http ? 'url' : 'text'" :placeholder="base.target" />
          <small v-if="local.target" class="pg-muted">{{ tr('sourceDefault') }} · {{ base.target }}</small>
        </label>
        <template v-if="base.http">
          <label>{{ tr('connectionAuth') }}
            <select class="cs-select" v-model="local.auth">
              <option value="">{{ tr('followSource') }} · {{ authLabel(base.auth) }}</option>
              <option value="auto">{{ tr('autoAuth') }}</option>
              <option value="none">{{ tr('staticAuth') }}</option>
              <option value="oauth">OAuth</option>
            </select>
          </label>
          <small v-if="auth === 'oauth'" class="pg-muted">{{ tr('explicitOAuthHint') }}</small>
          <small v-if="changedTarget || (auth === 'none' && base.hasClient)" class="pg-alert">{{ tr('oauthRevokeHint') }}</small>
          <label v-if="base.hasClient"><input type="checkbox" v-model="resetClient" /> {{ tr('resetOAuthClient') }}</label>
        </template>
        <template v-else>
          <div>
            <h2 class="cs-section-title">{{ tr('launchArgs') }}</h2>
            <div class="pg-filter">
              <button
                v-for="mode in modes"
                :key="mode.value"
                type="button"
                :aria-pressed="local.argsMode === mode.value"
                @click="local.argsMode = mode.value"
              >
                {{ tr(mode.label) }}
              </button>
            </div>
          </div>
          <code v-if="base.args.length" class="pg-muted">{{ tr('sourceDefault') }} · {{ JSON.stringify(base.args) }}</code>
          <template v-if="local.argsMode">
            <div class="pg-row" v-for="(_, i) in local.args" :key="i">
              <input class="cs-input" v-model="local.args[i]" :aria-label="tr('launchArgs') + ' ' + (i + 1)" />
              <button class="pg-danger" type="button" @click="local.args.splice(i, 1)">{{ tr('delete') }}</button>
            </div>
            <button class="pg-link" type="button" @click="local.args.push('')">＋ {{ tr('addArg') }}</button>
          </template>
        </template>
        <div>
          <h2 class="cs-section-title">{{ tr(base.http ? 'headerKeys' : 'envKeys') }}</h2>
          <small class="pg-muted">{{ tr('entryHint') }}</small>
        </div>
        <div v-for="key in base.keys" :key="key" class="pg-between">
          <code>{{ key }} · {{ tr('sourceDefault') }}</code>
          <div v-if="!local.entries.some((e) => keyOf(e.key) === keyOf(key))" class="pg-row">
            <button class="pg-link" type="button" @click="local.entries.push(new SettingEntry({ key }))">{{ tr('overrideKey') }}</button>
            <button class="pg-danger" type="button" @click="local.entries.push(new SettingEntry({ key, remove: true }))">{{ tr('omitKey') }}</button>
          </div>
        </div>
        <div class="entry" v-for="(e, i) in local.entries" :key="i">
          <input class="cs-input" v-model="e.key" :disabled="e.keep || e.remove" :aria-label="tr('keyName')" :placeholder="tr('keyName')" required />
          <span v-if="e.remove" class="pg-muted">{{ tr('omitted') }}</span>
          <input v-else class="cs-input" type="password" autocomplete="new-password" :aria-label="tr('keyValue')"
            :placeholder="e.keep ? tr('oauthKeepSecret') : tr('keyValue')" v-model="e.value" @input="e.keep = false" />
          <button class="pg-danger" type="button" @click="local.entries.splice(i, 1)">{{ tr(e.remove ? 'undoOmit' : 'delete') }}</button>
        </div>
        <button class="pg-link" type="button" @click="local.entries.push(new SettingEntry())">＋ {{ tr(base.http ? 'addHeader' : 'addEnv') }}</button>
        <label>{{ tr('timeout') }}
          <input class="cs-input" type="number" min="1" max="300" step="1" :placeholder="String(base.timeout)" v-model.number="timeout" />
        </label>
      </section>
      <aside class="cs-card pg-box pg-stack summary">
        <h2 class="cs-section-title">{{ tr('effectiveSettings') }}</h2>
        <code v-if="base.http" class="preview">{{ endpoint }}</code>
        <code v-else class="preview"><template v-for="(part, i) in command" :key="i">{{ i ? ' ' : '' }}<span>{{ part }}</span></template></code>
        <span v-if="base.http">{{ authLabel(auth) }}</span>
        <code v-for="key in keys" :key="key">{{ key }}=••••••</code>
        <span>{{ tr('timeout') }} · {{ timeout || base.timeout }}</span>
        <p v-if="invalid" class="pg-danger" role="alert">{{ tr(invalid) }}</p>
        <label v-if="needsConfirm" class="pg-alert">
          <input type="checkbox" v-model="confirmed" /> {{ tr('confirmTarget') }}
        </label>
        <small v-if="!base.http" class="pg-muted">{{ tr('launchHint') }}</small>
        <button type="button" class="cs-btn" :disabled="blocked" @click="test">{{ tr('test') }}</button>
        <p v-if="message || testing" role="status">{{ testing ? tr('working') : message }}</p>
        <div class="pg-actions">
          <button type="button" class="cs-btn" @click="emit('cancel')">{{ tr('cancel') }}</button>
          <button class="cs-btn cs-btn--primary" :disabled="blocked">{{ tr('save') }}</button>
        </div>
      </aside>
    </div>
  </form>
</template>

<style scoped>
.summary { align-self: start; position: sticky; top: 12px; }
.entry { display: grid; gap: 10px; grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr) auto; align-items: center; }
.preview { background: var(--cs-canvas); padding: 12px; border-radius: 8px; }
.preview span { display: inline-block; max-width: 100%; vertical-align: top; }
code, small { overflow-wrap: anywhere; white-space: pre-wrap; }
.pg-row .cs-input { min-width: 0; flex: 1; }
.pg-filter { margin-top: 12px; flex-wrap: wrap; }
button { flex-shrink: 0; }
@media (max-width: 1000px) {
  .summary { position: static; }
}
</style>
