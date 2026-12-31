<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Plus, ChevronRight, RefreshCw } from 'lucide-vue-next'
import {
  api,
  Catalog,
  type Clients,
  type LocalScan,
  type RemovalReview,
  Draft,
  Import,
  Input,
  type OAuthClient,
  type ServerSettings,
  clients,
  label,
  type Plugin,
  type Resource,
  type Preview,
  type Client,
} from '../../services/plugins'
import { McpServer, ServerType } from '../../services/mcp'
import { skills } from '../../services/skills'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import BaseModal from '../common/BaseModal.vue'
import ResourceEditor from './ResourceEditor.vue'
import ServerSettingsEditor from './ServerSettingsEditor.vue'
import OAuthClientModal from './OAuthClientModal.vue'
import { oauthMessage, openAuthorization, useDraftAuthorization } from './useDraftAuthorization'
import { useOAuthRefresh } from './useOAuthRefresh'
import './plugins.css'

const { t, te } = useI18n(),
  router = useRouter(),
  route = useRoute()
const tr = (key: string) => t('plugins.' + key)
const cat = ref(new Catalog()),
  busy = ref(false),
  error = ref(''),
  notes = ref<string[]>([])
useOAuthRefresh(cat, busy)
const tabs = ['overview', 'mcp', 'skill', 'archived']
const sources = ['all', 'official', 'custom', 'third']
const menu = ref(''),
  filter = ref(sources.find((source) => source === route.query.source) ?? 'all'),
  screen = ref(tabs.find((view) => view === route.query.view) ?? 'overview')
const originView = ref(screen.value)

const settings = ref<{ resource: Resource; data: ServerSettings }>()
function configure(p: Plugin, r: Resource) {
  void run(async () => {
    settings.value = { resource: r, data: await api.ServerSettings(p.id, r.id) }
    navigate('settings', p.id)
  })
}
function saveSettings(data: ServerSettings) {
  void run(async () => {
    if (!settings.value) return
    accept(await api.SaveSettings(current.value, settings.value.resource.id, data), true)
    settings.value = undefined
  })
}
const inspect = ref<{ resource: Resource; content: string }>()
async function showResource(p: Plugin, r: Resource) {
  await run(async () => {
    inspect.value = { resource: r, content: await api.Inspect(p.id, r.id) }
  })
}
function tab(view: string) {
  navigate(view)
  originView.value = view
}
function openAccess() {
  const query: Record<string, string> = {}
  if (screen.value !== 'overview') query.view = screen.value
  if (filter.value !== 'all') query.source = filter.value
  void router.push({ path: '/plugins/access', query })
}
const current = ref(''),
  editing = ref(false),
  newName = ref('')
const plugin = computed(() => cat.value.plugins.find((p) => p.id === current.value))
const archived = computed(() => cat.value.plugins.filter((p) => p.archived))
const shown = computed(() =>
  screen.value === 'archived'
    ? archived.value
    : cat.value.plugins.filter((p) => !p.archived && (filter.value === 'all' || filter.value === p.kind)),
)
// 同名的插件资源和网关服务各有操作入口，不能并入本地记录。
const independent = computed(() => {
  const byName = new Map<string, Set<string>>()
  for (const item of cat.value.existing || []) {
    if (item.kind !== screen.value) continue
    const configured = byName.get(item.name) ?? new Set<string>()
    configured.add(item.client)
    byName.set(item.name, configured)
  }
  return Array.from(byName, ([name, configured]) => ({ name, configured }))
})
onUnmounted(() => window.removeEventListener('focus', refresh))
function authorizeSaved(p: Plugin, r: Resource) {
  void run(async () => {
    try {
      await openAuthorization(await api.AuthorizeSaved(p.id, r.id))
    } catch (e) {
      error.value = oauthMessage(e, tr)
      return
    }
    window.addEventListener('focus', refresh, { once: true })
    notes.value = [tr('authorizing')]
  })
}
const rows = computed(() =>
  cat.value.plugins
    .filter((p) => (screen.value === 'detail' ? p.id === current.value : !p.archived))
    .flatMap((p) =>
      p.resources
        .filter((r) => screen.value === 'detail' || r.kind === screen.value)
        .map((r) => ({ p, r })),
    ),
)
const draft = ref(new Draft()),
  manual = ref(false)
const newGithubImport = () => new Import({ source: new Input({ kind: 'github' }) })
const input = ref(newGithubImport()),
  market = ref<Preview>(),
  selectedEntry = ref<Import['entry']>(),
  review = ref<Preview>(),
  targets = ref<Record<string, boolean>>({})
const installedEntries = computed(() => {
  const source = market.value?.plugin.source
  return new Set(
    cat.value.plugins
      .filter((p) => p.source.kind === source?.kind && p.source.location === source.location)
      .map((p) => p.source.subdir),
  )
})
const previousSource = computed(() => cat.value.plugins.find((p) => p.id === review.value?.plugin.id))
function changeInput(kind: string) {
  input.value.source = new Input({ kind })
  input.value.config = ''
}
const confirm = ref(false),
  removing = ref<Resource>(),
  removal = ref<RemovalReview>(),
  scan = ref<LocalScan>()
const blocked = computed(() => !!(removal.value?.personal.length || removal.value?.unregistered.length))
const eligible = computed(() => scan.value?.items.filter((item) => !item.issue).length ?? 0)
const scanConflict = computed(() => scan.value?.items.some((item) => item.issue === 'skill_path_conflict'))
const icons: Record<string, string> = {
  'figma/mcp-server-guide': 'figma.svg',
  'makenotion/claude-code-notion-plugin': 'notion.svg',
  'larksuite/cli': 'lark.png',
}
function icon(p: Plugin) {
  return (
    p.kind === 'official' &&
    icons[
      p.source.location
        .toLowerCase()
        .replace('https://github.com/', '')
        .replace(/\.git$/, '')
    ]
  )
}
const scope = ref<{ p: Plugin; r?: Resource; values: Clients }>()
const failed = ref<{ p: Plugin; r: Resource; c: Client }>()
function askScope(p: Plugin, r?: Resource) {
  const values = r ? r.pending : p.pending
  if (values) scope.value = { p, r, values }
}
function decide(on: boolean) {
  const target = scope.value
  if (!target) return
  void run(async () => {
    accept(await api.ConfirmScope(target.p.id, target.r?.id || '', on))
    scope.value = undefined
  })
}
function empty(p: Plugin) {
  return p.enabled && !p.resources.some((r) => r.selected || r.pending)
}
function retry(p: Plugin, r: Resource, c: Client) {
  void run(async () => {
    const result = await api.Retry(p.id, r.id, c)
    accept(result)
    const status = result.plugins.find((item) => item.id === p.id)?.resources.find((item) => item.id === r.id)
      ?.status[c]
    failed.value = undefined
    if (status === 'pending' && r.kind === 'skill')
      showToast(t('plugins.retryWritten', { client: label[c] }), 'success')
  })
}
function resultText(r: Resource, c: Client) {
  const state = r.issues?.[c] || r.status[c] || 'off'
  return tr(state === 'pending' ? (r.kind === 'skill' ? 'skillPending' : 'unverified') : state)
}
function details(r: Resource) {
  return clients.map((c) => label[c] + ' · ' + resultText(r, c)).join(' / ')
}
function explain(note: string) {
  const split = note.lastIndexOf(' · ')
  const code = note.slice(split + 3)
  return split >= 0 && te('plugins.' + code) ? note.slice(0, split + 3) + tr(code) : note
}
function skillConflict(r: Resource, c: Client) {
  return r.kind === 'skill' && r.status[c] === 'conflict' && !r.written?.[c]
}
function showSkillLink(p: Plugin) {
  return (
    p.resources.every((r) => r.kind === 'skill') &&
    p.resources.some((r) => clients.some((c) => skillConflict(r, c)))
  )
}
function notifyConflict(note: string, p?: Plugin) {
  const match = /^(claude|codex)\/(.+) · conflict$/.exec(note)
  if (!match) return false
  const c = match[1] as Client
  const name = match[2]
  const skill = p?.resources.some((r) => r.name === name && skillConflict(r, c))
  const key = skill ? 'plugins.localSkillKept' : 'plugins.localConfigKept'
  showToast(t(key, { client: label[c], name }), 'error', { tag: tr('unwritten') })
  return true
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notes.value = []
  menu.value = ''
  try {
    await fn()
  } catch (e) {
    const [key, location] = getErrorMessage(e, 'failed').split(' · ')
    if (key === 'stale' && (scan.value || confirm.value)) {
      error.value = tr('localReviewStale')
      return
    }
    if (location && te('plugins.' + key)) {
      error.value = tr(key) + ' · ' + location
      return
    }
    error.value = te('plugins.' + key) ? tr(key) : tr('failed')
  } finally {
    busy.value = false
  }
}
function navigate(view: string, id = '') {
  market.value = undefined
  screen.value = view
  current.value = id
  editing.value = false
  menu.value = ''
  error.value = ''
  notes.value = []
  if (view === 'import') input.value = newGithubImport()
}
function accept(result: Catalog, focus = false) {
  cat.value = result
  if (focus) {
    navigate(result.focus ? 'detail' : originView.value, result.focus)
  }
  // 页面跳转后仍需在页头保留冲突明细。
  notes.value = []
  const owner = result.plugins.find((p) => p.id === result.focus)
  for (const note of result.notices || []) {
    if (!focus && owner && notifyConflict(note, owner)) continue
    notes.value.push(note)
  }
}
function refresh() {
  return run(async () => accept(await api.List()))
}
onMounted(async () => {
  await refresh()
  if (screen.value === 'mcp') tab('mcp')
})
const backLabel = computed(() => {
  if (screen.value === 'settings') return 'detail'
  if (screen.value === 'preview' && market.value) return 'backMarketplace'
  if (screen.value === 'marketplace' || (screen.value === 'preview' && !review.value?.update)) return 'backImport'
  return 'overview'
})
function returnToMarketplace() {
  screen.value = 'marketplace'
  review.value = undefined
  selectedEntry.value = undefined
  error.value = ''
}
function back() {
  if (screen.value === 'marketplace') {
    market.value = undefined
    screen.value = 'import'
    notes.value = []
    error.value = ''
    return
  }
  if (screen.value === 'editor' && manual.value) {
    screen.value = 'import'
    error.value = ''
    return
  }
  if (screen.value === 'preview') resetAuthorization()
  if (screen.value === 'preview' && market.value) {
    returnToMarketplace()
    return
  }
  if (screen.value === 'preview' && !review.value?.update) {
    screen.value = 'import'
    error.value = ''
    return
  }
  if (screen.value === 'settings') settings.value = undefined
  if (['editor', 'preview', 'settings'].includes(screen.value) && current.value) {
    navigate('detail', current.value)
    return
  }
  navigate(originView.value)
}
const staged = ref(new Map<string, boolean>())
const changes = computed(() =>
  cat.value.plugins.filter((p) => staged.value.has(p.id) && staged.value.get(p.id) !== p.enabled),
)
function planned(p: Plugin) {
  return staged.value.get(p.id) ?? p.enabled
}
function switchHint(p: Plugin) {
  if (planned(p) !== p.enabled) return tr(planned(p) ? 'willEnable' : 'willDisable')
  if (p.pending) return tr('awaiting')
  if (!p.enabled) return tr('pausedHint')
  return tr(empty(p) ? 'emptySelection' : 'switchHint')
}
function stage(p: Plugin) {
  if (busy.value) return
  if (planned(p) === p.enabled) staged.value.set(p.id, !p.enabled)
  else staged.value.delete(p.id)
  error.value = ''
  notes.value = []
}
function discardSwitches() {
  staged.value.clear()
  error.value = ''
}
function applySwitches() {
  const targets = changes.value
  if (!targets.length) return
  void run(async () => {
    const result = await api.SwitchPlugins(Object.fromEntries(targets.map((p) => [p.id, planned(p)])))
    staged.value.clear()
    accept(result)
  })
}
onBeforeRouteLeave(() => !changes.value.length || (!busy.value && window.confirm(tr('discardSwitches'))))
function toggle(p: Plugin, r: Resource, on = !r.selected) {
  void run(async () => accept(await api.Switch(p.id, r.id, on)))
}
function editor(kind: string, r?: Resource, asManual = false) {
  const p = plugin.value
  void run(async () => {
    manual.value = asManual
    draft.value =
      r && p
        ? await api.Draft(p.id, r.id)
        : new Draft({
            selected: false,
            server: kind === 'mcp' ? new McpServer({ type: ServerType.ServerTypeHTTP }) : undefined,
          })
    screen.value = 'editor'
  })
}
function submit(v: Draft, name: string) {
  if (manual.value) {
    input.value.items.push(v)
    screen.value = 'import'
    return
  }
  void run(async () => {
    const result = await api.Save(current.value, name, v)
    accept(result, true)
    const owner = result.plugins.find((p) => p.id === result.focus)
    const r = owner?.resources.find((item) => item.id === v.resourceId) ?? owner?.resources.at(-1)
    const c = clients.find((c) => r?.status[c] === 'failed')
    if (owner && r && c && r.kind === 'skill' && r.selected) failed.value = { p: owner, r, c }
  })
}
function beginRename(p: Plugin) {
  newName.value = p.name
  editing.value = true
}
function actOn(p: Plugin, r: Resource, edit: boolean) {
  current.value = p.id
  if (edit) editor(r.kind, r)
  else remove(r)
}
function rename() {
  void run(async () => {
    accept(await api.Rename(current.value, newName.value))
    editing.value = false
  })
}
function toggleArchive(p: Plugin) {
  void run(async () => {
    accept(await api.SetArchived(p.id, !p.archived))
    showToast(t(p.archived ? 'plugins.restored' : 'plugins.archived', { name: p.name }), 'success')
  })
}
function scanSkills() {
  void run(async () => {
    scan.value = await api.ScanLocalSkills(current.value)
  })
}
function closeScan() {
  if (busy.value) return
  scan.value = undefined
  error.value = ''
}
function registerSkills() {
  const token = scan.value?.token
  if (!token || !eligible.value || scanConflict.value) return
  void run(async () => {
    accept(await api.RegisterLocalSkills(current.value, token))
    scan.value = undefined
  })
}
function remove(r?: Resource) {
  void run(async () => {
    removing.value = r
    removal.value = r ? undefined : await api.ReviewRemoval(current.value)
    confirm.value = true
  })
}
function cancelRemoval() {
  if (busy.value) return
  confirm.value = false
  removal.value = undefined
  error.value = ''
  if (screen.value !== 'detail') current.value = ''
}
function resume(p: Plugin) {
  if (!p.removing) return
  remove(p.resources.find((r) => r.id === p.removing?.resourceId))
}
function destroy() {
  if (blocked.value || (!removing.value && !removal.value?.token)) return
  void run(async () => {
    const result = await api.Remove(current.value, removing.value?.id || '', removal.value?.token || '')
    confirm.value = false
    removal.value = undefined
    accept(result, true)
  })
}
const outdated = ref(false)
const previewName = ref(false)
const changing = computed(
  () => review.value?.plugin.resources.filter((r) => ['add', 'update', 'remove'].includes(r.change)).length || 0,
)
const sourceLabel = (p: Plugin) =>
  [
    p.source.location.replace(/^https:\/\/github.com\//, '').replace(/\.git$/, ''),
    p.source.subdir,
    p.source.branch,
    p.version,
  ]
    .filter(Boolean)
    .join(' · ')

const isSkillConflict = (r: Resource) => r.kind === 'skill' && r.change.endsWith('Conflict')
const skillConflicts = computed(() =>
  review.value?.plugin.resources.filter(isSkillConflict) ?? [],
)
const updateRows = computed(() =>
  review.value?.plugin.resources.filter((r) => !isSkillConflict(r)) ?? [],
)
const actionable = computed(
  () =>
    !skillConflicts.value.some((r) => r.change === 'nameConflict') &&
    (!review.value?.update ||
      changing.value > 0 ||
      previousSource.value?.source.branch !== review.value.plugin.source.branch),
)
const { pending, start, cancel } = useDraftAuthorization()
const grants = ref<Record<string, string>>({})
const detecting = ref(new Set<string>())
const detectionErrors = ref<Record<string, string>>({})
const clientEditor = ref<{ resource: Resource; owner?: Plugin }>()
function editClient(resource: Resource, owner?: Plugin) {
  error.value = ''
  clientEditor.value = { resource, owner }
}
function saveClient(client: OAuthClient, secret: string, clear: boolean) {
  const target = clientEditor.value
  if (!target) return
  const { resource, owner } = target
  void run(async () => {
    if (owner) {
      accept(await api.SaveOAuthClient(owner.id, resource.id, client, secret, clear))
    } else {
      const saved = await api.SetPreviewOAuthClient(review.value!.token, resource.id, client, secret, clear)
      if (!saved) throw Error('invalid_target')
      delete grants.value[resource.id]
      resource.oauthClient = saved
    }
    clientEditor.value = undefined
  })
}
async function changeSelection(r: Resource) {
  delete detectionErrors.value[r.id]
  if (!targets.value[r.id]) {
    releaseGrant(r.id)
    return
  }
  const v = review.value
  if (!v || r.oauthState !== 'auto' || detecting.value.has(r.id)) return
  detecting.value.add(r.id)
  try {
    const required = await api.DetectPreviewOAuth(v.token, r.id)
    if (review.value === v && required) r.oauthState = 'needs_auth'
  } catch (e) {
    if (review.value !== v) return
    if (getErrorMessage(e, '') === 'stale') {
      outdated.value = true
      error.value = tr('stale')
    } else {
      detectionErrors.value[r.id] = oauthMessage(e, tr, 'oauthDetectionFailed')
    }
  } finally {
    if (review.value === v) detecting.value.delete(r.id)
  }
}
const checking = computed(() => [...detecting.value].some((rid) => targets.value[rid]))
function releaseGrant(rid: string) {
  if (pending.value === rid) cancel()
  if (grants.value[rid]) void api.CancelAuthorization(grants.value[rid])
  delete grants.value[rid]
}
function resetAuthorization() {
  cancel()
  for (const rid of Object.keys(grants.value)) releaseGrant(rid)
}
onUnmounted(resetAuthorization)
function authorizePreview(r: Resource) {
  const token = review.value?.token
  if (!token) return
  error.value = ''
  void start(
    r.id,
    () => api.AuthorizePreview(token, r.id),
    (ref) => {
      grants.value[r.id] = ref
    },
    (e) => {
      if (getErrorMessage(e, '') === 'stale') outdated.value = true
      error.value = outdated.value ? tr('stale') : oauthMessage(e, tr)
    },
  )
}
const unconfirmed = computed(() =>
  review.value?.plugin.resources.some((r) => r.overrideNotice === 'overrideConfirm' && !targets.value[r.id]),
)
function applyPreview() {
  void run(async () => {
    if (!review.value || unconfirmed.value || checking.value || pending.value || outdated.value || !actionable.value) return
    try {
      const result = await api.Apply(review.value.token, review.value.plugin.name, targets.value)
      accept(result, !market.value)
      if (market.value) returnToMarketplace()
      grants.value = {}
    } catch (e) {
      const key = getErrorMessage(e, '')
      if (key === 'stale') outdated.value = true
      if (outdated.value || key === 'needs_auth') resetAuthorization()
      throw e
    }
  })
}
function showPreview(v: Preview) {
  outdated.value = false
  previewName.value = false
  detecting.value.clear()
  detectionErrors.value = {}
  review.value = v
  targets.value = Object.fromEntries(v.plugin.resources.map((r) => [r.id, r.overrideNotice !== 'overrideConfirm' && r.selected]))
  screen.value = 'preview'
}
function preview(p?: Plugin, entry = selectedEntry.value) {
  void run(async () => {
    const request = p ? new Import({ updateId: p.id }) : input.value
    const v = await api.Preview(market.value ? new Import({ source: market.value.plugin.source, entry }) : request)
    if (v.marketplace?.length) {
      market.value = v
      screen.value = 'marketplace'
      return
    }
    selectedEntry.value = entry
    if (p) current.value = p.id
    showPreview(v)
  })
}
function resolveServers() {
  void run(async () => {
    const v = review.value
    if (!v?.serverChoices?.every((choice) => choice.selected)) return
    const selected = Object.fromEntries(v.serverChoices.map((choice) => [choice.name, choice.selected]))
    try {
      showPreview(await api.ResolveServers(v.token, selected))
    } catch (e) {
      if (getErrorMessage(e, '') === 'stale') outdated.value = true
      throw e
    }
  })
}
function act(key: string) {
  if (key === 'newSkill' || key === 'newMcp') editor(key === 'newSkill' ? 'skill' : 'mcp')
  else navigate(key)
}
const issues = ['failed', 'conflict', 'retry', 'needs_auth', 'gatewayConflict']
const hasIssue = (p: Plugin) =>
  p.resources.some(
    (r) =>
      (p.enabled && r.selected && r.oauthState === 'needs_auth') ||
      clients.some((c) => issues.includes(r.status[c] || '')),
  )
</script>

<template>
  <section class="cs-page pg" :inert="busy" :aria-busy="busy" @click="menu = ''" @keydown.esc="menu = ''">
    <button v-if="!tabs.includes(screen)" class="pg-link pg-row pg-back" @click="back">
      <ArrowLeft :size="15" />{{ tr(backLabel) }}
    </button>
    <p v-if="error && !confirm && !scan && !scope && !failed && !clientEditor" class="pg-alert" role="alert">{{ error }}</p>
    <div v-if="notes.length" class="pg-hint" role="status">
      <div v-for="(msg, index) in notes" :key="index">{{ explain(msg) }}</div>
    </div>
    <div v-if="busy" class="pg-loading">{{ tr('working') }}</div>
    <template v-if="tabs.includes(screen)">
      <header class="cs-page-head">
        <h1 class="cs-page-title">{{ tr('overview') }}</h1>
        <div class="pg-row pg-overview-actions">
          <button
            v-if="screen === 'mcp'"
            class="cs-btn"
            @click="router.push('/mcp/diagnostics?view=upstream')"
          >
            {{ tr('upstream') }}
          </button>
          <button v-if="screen === 'mcp'" class="cs-btn" @click="router.push('/mcp/diagnostics')">
            {{ tr('diagnostics') }}
          </button>
          <button v-if="screen === 'skill'" class="cs-btn pg-access" @click="openAccess">
            {{ tr('sync') }}
          </button>
          <button
            v-if="screen === 'mcp' || screen === 'skill'"
            class="cs-btn cs-btn--primary pg-create"
            @click="editor(screen)"
          >
            {{ tr(screen === 'mcp' ? 'newMcp' : 'newSkill') }}
          </button>
          <div v-else-if="screen === 'overview'" class="pg-menu">
            <button
              :disabled="changes.length > 0"
              class="cs-btn cs-btn--primary"
              :aria-expanded="!!menu"
              @click.stop="menu = menu ? '' : 'add'"
            >
              <Plus :size="16" />{{ tr('add') }}
            </button>
            <div v-if="menu" class="cs-card pg-pop">
              <button v-for="key in ['import', 'newMcp', 'newSkill']" :key="key" @click="act(key)">
                {{ tr(key) }}
              </button>
            </div>
          </div>
        </div>
      </header>
      <div class="pg-between">
        <div class="pg-filter">
          <button v-for="view in tabs" :key="view" :aria-pressed="screen === view" @click="tab(view)">
            {{ tr(view === 'overview' ? 'tab' : view + 'Tag') }}
            <span v-if="view === 'archived' && archived.length">({{ archived.length }})</span>
          </button>
        </div>
        <span v-if="screen !== 'overview'" class="pg-muted pg-scope">{{ tr(screen + 'Hint') }}</span>
        <div v-else class="pg-row">
          <span class="pg-muted">{{ tr('origin') }}</span>
          <div class="pg-filter">
            <button v-for="f in sources" :key="f" :aria-pressed="filter === f" @click="filter = f">
              {{ tr(f) }}
            </button>
          </div>
        </div>
      </div>
      <div v-if="screen === 'overview' || screen === 'archived'" class="cs-card pg-table pg-overview">
        <table>
          <thead>
            <tr>
              <th>{{ tr('name') }}</th>
              <th>{{ tr('origin') }}</th>
              <th>{{ tr('includes') }}</th>
              <th>{{ tr('enablePlugin') }}</th>
              <th>{{ tr('actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in shown" :key="p.id">
              <td>
                <button :aria-label="p.name" class="pg-ident" @click="navigate('detail', p.id)">
                  <img v-if="icon(p)" :src="'/plugins/' + icon(p)" alt="" /><span
                    v-else
                    class="pg-avatar"
                    :class="{ purple: p.resources[0]?.kind === 'skill' }"
                    >{{ p.name.slice(0, 1) }}</span
                  >{{ p.name }}
                </button>
              </td>
              <td>
                <span class="pg-badge" :class="p.kind">{{ tr(p.kind) }}</span>
              </td>
              <td>
                <span
                  v-for="kind in ['mcp', 'skill'].filter((k) => p.resources.some((r) => r.kind === k))"
                  :key="kind"
                  class="pg-badge"
                  :class="kind"
                  >{{ tr(kind + 'Tag') }}</span
                >
              </td>
              <td>
                <button v-if="p.pending" class="pg-link" :disabled="changes.length > 0" @click="askScope(p)">
                  {{ tr('confirmScope') }}
                </button>
                <span v-else class="pg-master">
                  <button
                    class="pg-switch"
                    role="switch"
                    :disabled="!!p.removing"
                    :aria-label="p.name"
                    :aria-checked="planned(p)"
                    :aria-description="switchHint(p)"
                    @click="stage(p)"
                  />
                  <small v-if="planned(p) !== p.enabled" class="pg-planned">{{ switchHint(p) }}</small>
                </span>
                <small v-if="empty(p)">{{ tr('emptySelection') }}</small>
                <button
                  v-if="!p.archived && p.resources.some((r) => clients.some((c) => skillConflict(r, c)))"
                  class="pg-link pg-danger pg-attention"
                  @click="tab('skill')"
                >
                  {{ tr('attention') }}
                </button>
                <small v-else-if="hasIssue(p)" class="pg-danger">{{
                  tr('attention')
                }}</small>
              </td>
              <td>
                <button
                  class="pg-link pg-archive"
                  :disabled="!!p.removing || changes.length > 0"
                  :title="tr(p.archived ? 'unarchive' : 'archivedHint')"
                  @click="toggleArchive(p)"
                >
                  {{ tr(p.archived ? 'unarchive' : 'archive') }}
                </button>
                <button v-if="!p.archived && showSkillLink(p)" class="pg-link" @click="tab('skill')">
                  {{ tr('viewSkills') }} <ChevronRight :size="13" />
                </button>
                <button v-else class="pg-link" @click="navigate('detail', p.id)">
                  {{ tr('detail') }} <ChevronRight :size="13" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-if="!shown.length && !busy" class="pg-empty">
          {{ tr(screen === 'archived' ? 'emptyArchive' : 'empty') }}
        </div>
      </div>
    </template>

    <template v-else-if="screen === 'detail' && plugin">
      <header class="cs-page-head">
        <div class="pg-row">
          <img v-if="icon(plugin)" width="46" :src="'/plugins/' + icon(plugin)" alt="" /><span
            v-else
            class="pg-avatar pg-lg"
            :class="{ purple: plugin.resources[0]?.kind === 'skill' }"
            >{{ plugin.name.slice(0, 1) }}</span
          >
          <div>
            <form v-if="editing" class="pg-row" @submit.prevent="rename" @keydown.esc="editing = false">
              <input v-model="newName" class="cs-input" autofocus required /><button
                class="cs-btn cs-btn--primary"
              >
                {{ tr('save') }}</button
              ><button type="button" class="cs-btn" @click="editing = false">{{ tr('cancel') }}</button>
            </form>
            <div v-else class="pg-row">
              <h1 class="cs-page-title">{{ plugin.name }}</h1>
              <span v-if="plugin.archived" class="pg-badge">{{ tr('archivedTag') }}</span>
              <span class="pg-badge" :class="plugin.kind">{{ tr(plugin.kind) }}</span
              ><button v-if="plugin.kind === 'custom'" class="pg-link" @click="beginRename(plugin)">
                {{ tr('rename') }}
              </button>
            </div>
            <p class="cs-page-sub">
              {{ sourceLabel(plugin) || tr('append') }}
            </p>
          </div>
        </div>
        <div class="pg-row" :inert="changes.length > 0">
          <button v-if="plugin.kind !== 'custom'" class="cs-btn" @click="preview(plugin)">
            {{ tr('check') }}</button
          ><button class="pg-link pg-danger" @click="remove()">{{ tr('uninstall') }}</button>
        </div>
      </header>
      <div v-if="plugin.removing" class="pg-alert">
        {{ tr('unfinished') }}
        <button class="pg-link" @click="resume(plugin)">{{ tr('retryAction') }}</button>
      </div>
      <div class="cs-card pg-box pg-between pg-masters" :inert="!!plugin.removing">
        <div>
          <h2 class="cs-section-title">{{ tr('enablePlugin') }}</h2>
          <p class="cs-page-sub">{{ switchHint(plugin) }}</p>
        </div>
        <button v-if="plugin.pending" class="pg-link" :disabled="changes.length > 0" @click="askScope(plugin)">
          {{ tr('confirmScope') }}
        </button>
        <button
          v-else
          class="pg-switch"
          role="switch"
          :aria-label="plugin.name"
          :aria-checked="planned(plugin)"
          @click="stage(plugin)"
        />
      </div>
    </template>

    <ServerSettingsEditor
      v-else-if="screen === 'settings' && settings"
      :settings="settings.data"
      :resource="settings.resource"
      :owner="current"
      :busy="busy"
      @cancel="back"
      @save="saveSettings"
    />
    <ResourceEditor
      v-else-if="screen === 'editor'"
      :draft="draft"
      :busy="busy"
      :parent="plugin"
      :manual="manual"
      @submit="submit"
      @cancel="back"
    />
    <template v-else-if="screen === 'import'">
      <h1 class="cs-page-title">{{ tr('import') }}</h1>
      <p class="pg-muted">{{ tr('importHint') }}</p>
      <div class="pg-columns">
        <div class="cs-card pg-box pg-stack">
          <div class="pg-filter">
            <button
              v-for="kind in ['github', 'config', 'manual']"
              :key="kind"
              :aria-pressed="
                input.source.kind === kind || (kind === 'github' && input.source.kind === 'local')
              "
              @click="changeInput(kind)"
            >
              {{ tr(kind) }}
            </button>
          </div>
          <form class="pg-stack" @submit.prevent="preview()">
            <template v-if="['github', 'local'].includes(input.source.kind)">
              <label
                ><input
                  type="checkbox"
                  :checked="input.source.kind === 'local'"
                  @change="
                    input.source = new Input({ kind: input.source.kind === 'local' ? 'github' : 'local' })
                  "
                />
                {{ tr('local') }}</label
              >
              <label
                >{{ tr(input.source.kind)
                }}<input
                  v-model="input.source.location"
                  required
                  class="cs-input"
                  :placeholder="
                    input.source.kind === 'github' ? 'https://github.com/owner/repo' : '/path/to/plugin'
                  "
              /></label>
              <button
                v-if="input.source.kind === 'local'"
                class="cs-btn"
                type="button"
                @click="
                  run(async () => {
                    input.source.location = await skills.ChooseDirectory()
                  })
                "
              >
                {{ tr('browse') }}
              </button>
              <div class="pg-pair">
                <label v-if="input.source.kind === 'github'"
                  >{{ tr('branch') }}<input class="cs-input" v-model="input.source.branch" /></label
                ><label>{{ tr('subdir') }}<input class="cs-input" v-model="input.source.subdir" /></label>
              </div>
            </template>
            <template v-else>
              <label>{{ tr('name') }}<input class="cs-input" v-model="input.name" /></label>
              <label v-if="input.source.kind === 'config'"
                >{{ tr('configPath')
                }}<input class="cs-input" :disabled="!!input.config" v-model="input.source.location"
              /></label>
              <label v-if="input.source.kind === 'config'"
                >{{ tr('config')
                }}<textarea
                  class="cs-textarea pg-code"
                  v-model="input.config"
                  :disabled="!!input.source.location"
                  :required="!input.source.location"
                  rows="12"
                  :placeholder="tr('sample')"
                />
              </label>
              <template v-else>
                <div v-for="(item, i) in input.items" :key="i" class="pg-between">
                  {{ item.title || item.server?.name || tr('skillTag')
                  }}<button type="button" class="pg-danger" @click="input.items.splice(i, 1)">
                    {{ tr('delete') }}
                  </button>
                </div>
                <div class="pg-row">
                  <button
                    v-for="kind in ['mcp', 'skill']"
                    :key="kind"
                    class="cs-btn"
                    type="button"
                    @click="editor(kind, undefined, true)"
                  >
                    ＋ {{ tr(kind + 'Tag') }}
                  </button>
                </div>
              </template>
            </template>
            <div class="pg-actions">
              <button type="button" class="cs-btn" @click="back">{{ tr('cancel') }}</button>
              <button class="cs-btn cs-btn--primary" :disabled="busy">{{ tr('preview') }}</button>
            </div>
          </form>
        </div>
        <aside class="cs-card pg-box pg-stack">
          <h2 class="cs-section-title">{{ tr('importMethod') }}</h2>
          <strong>{{ tr('github') }}</strong>
          <p>{{ tr('scanHint') }}</p>
          <strong>{{ tr('existing') }}</strong>
          <p>{{ tr('protect') }}</p>
          <strong>{{ tr('check') }}</strong>
          <p>{{ tr('updateHint') }}</p>
        </aside>
      </div>
    </template>

    <template v-else-if="screen === 'marketplace' && market">
      <h1 class="cs-page-title">{{ tr('choosePlugin') }}</h1>
      <p class="pg-muted">{{ tr('marketplaceHint') }}</p>
      <section class="cs-card pg-box pg-stack">
        <div>
          <h2 class="cs-section-title">{{ market.plugin.name }}</h2>
          <small>{{ sourceLabel(market.plugin) }}</small>
        </div>
        <div v-for="entry in market.marketplace" :key="entry.subdir" class="pg-between">
          <div>
            <strong>{{ entry.name }}</strong>
            <small>{{ entry.subdir }}</small>
          </div>
          <div class="pg-row">
            <span v-if="installedEntries.has(entry.subdir)" class="pg-badge">{{ tr('imported') }}</span>
            <button class="cs-btn" @click="preview(undefined, entry)">{{ tr('preview') }}</button>
          </div>
        </div>
        <div class="pg-actions">
          <button class="cs-btn cs-btn--primary" @click="navigate(originView)">{{ tr('finish') }}</button>
        </div>
      </section>
    </template>
    <template v-else-if="screen === 'preview' && review?.serverChoices?.length">
      <h1 class="cs-page-title">{{ tr('chooseServerConfig') }}</h1>
      <p class="pg-muted">{{ tr('serverConfigHint') }}</p>
      <form class="cs-card pg-box pg-stack" @submit.prevent="resolveServers">
        <div>
          <h2 class="cs-section-title">{{ review.plugin.name }}</h2>
          <small>{{ sourceLabel(review.plugin) }}</small>
        </div>
        <fieldset v-for="choice in review.serverChoices" :key="choice.name">
          <legend><strong>{{ choice.name }}</strong></legend>
          <div class="pg-pair">
            <label v-for="option in choice.options" :key="option.client" class="pg-check">
              <input
                v-model="choice.selected"
                type="radio"
                :name="choice.name"
                :value="option.client"
                required
              />
              <span>
                {{ option.client === 'codex' ? label.codex : label.claude }} · {{ option.endpoint }}
                <small v-if="option.needsPluginData" class="pg-danger">{{ tr('pluginDataHint') }}</small>
              </span>
            </label>
          </div>
        </fieldset>
        <div class="pg-actions">
          <button type="button" class="cs-btn" @click="back">{{ tr('cancel') }}</button>
          <button
            v-if="outdated"
            type="button"
            class="cs-btn cs-btn--primary"
            @click="preview(current ? plugin : undefined)"
          >
            {{ tr('recheck') }}
          </button>
          <button
            v-else
            type="submit"
            class="cs-btn cs-btn--primary"
            :disabled="busy || review.serverChoices.some((choice) => !choice.selected)"
          >
            {{ tr('preview') }}
          </button>
        </div>
      </form>
    </template>
    <template v-else-if="screen === 'preview' && review">
      <h1 class="cs-page-title">{{ tr(review.update ? 'check' : 'chooseItems') }}</h1>
      <p class="pg-muted">{{ tr(review.update ? 'updateHint' : 'previewHint') }}</p>
      <div class="cs-card pg-box pg-stack pg-review">
        <div class="pg-row">
          <img v-if="icon(review.plugin)" :src="'/plugins/' + icon(review.plugin)" width="44" alt="" />
          <span v-else class="pg-avatar pg-lg">{{ review.plugin.name.slice(0, 1) }}</span>
          <div class="pg-review-name">
            <div class="pg-row">
              <input
                v-if="previewName"
                v-model="review.plugin.name"
                class="cs-input"
                :aria-label="tr('name')"
              />
              <h2 v-else class="cs-section-title">{{ review.plugin.name }}</h2>
              <span class="pg-badge" :class="review.plugin.kind">{{ tr(review.plugin.kind) }}</span>
              <button v-if="!review.update && !previewName" class="pg-link" @click="previewName = true">
                {{ tr('rename') }}
              </button>
            </div>
            <small
              ><template v-if="review.update && previousSource"
                >{{ previousSource.source.branch || 'HEAD' }} · {{ previousSource.version }} → </template
              >{{ sourceLabel(review.plugin) }}</small
            >
          </div>
        </div>
        <section v-if="skillConflicts.length" class="pg-alert pg-skill-conflicts" role="alert">
          <strong>{{ t('plugins.conflictCount', { count: skillConflicts.length }) }}</strong>
          <ul>
            <li v-for="r in skillConflicts" :key="r.id">
              <b>{{ r.name }}</b> · {{ tr(r.change + 'Reason') }}
            </li>
          </ul>
        </section>
        <p v-if="!actionable && !skillConflicts.length" class="pg-hint">{{ tr('noChange') }}</p>
        <div v-if="review.update">
          <div v-for="r in updateRows" :key="r.id" class="pg-row pg-difference">
            <span class="pg-badge" :class="r.change">{{ tr(r.change === 'add' ? 'added' : r.change) }}</span>
            <div>
              <strong>{{ r.title }}</strong> · {{ tr(r.kind + 'Tag') }}
              <small v-if="r.overrideNotice === 'overrideConfirm'" class="pg-danger">
                <label><input v-model="targets[r.id]" type="checkbox" /> {{ tr(r.overrideNotice) }} · {{ r.endpoint }}</label>
              </small>
              <small v-else-if="r.overrideNotice">{{ tr(r.overrideNotice) }}</small>
              <small v-else>{{ tr(r.change + 'Reason') }}</small>
              <small v-if="r.oauthState">OAuth · {{ tr(r.oauthState) }}</small>
            </div>
          </div>
        </div>
        <table v-else class="pg-preview">
          <tbody>
            <template v-for="kind in ['mcp', 'skill']" :key="kind">
              <tr v-if="review.plugin.resources.some((r) => r.kind === kind)" class="pg-section">
                <th colspan="2">{{ tr(kind === 'mcp' ? 'mcp' : 'skillTag') }}</th>
              </tr>
              <tr v-for="r in review.plugin.resources.filter((item) => item.kind === kind)" :key="r.id">
                <td>
                  <strong>{{ r.title }}</strong
                  ><small>{{ tr(r.kind + 'Tag') }} · {{ r.name }} {{ r.endpoint }}</small>
                  <small v-if="r.oauthState === 'auto' && targets[r.id] && detecting.has(r.id)" role="status">
                    {{ tr('detectingAuth') }}
                  </small>
                  <small v-else-if="targets[r.id] && detectionErrors[r.id]" role="alert" class="pg-danger">
                    {{ detectionErrors[r.id] }}
                    <button class="pg-link" :disabled="outdated" @click="changeSelection(r)">
                      {{ tr('retryAction') }}
                    </button>
                  </small>
                  <small v-else-if="r.oauthState === 'needs_auth'">
                    OAuth · {{ tr(pending === r.id ? 'authorizing' : grants[r.id] ? 'authorized' : r.oauthState) }}
                    <button v-if="pending === r.id" class="pg-link" @click="releaseGrant(r.id)">
                      {{ tr('cancel') }}
                    </button>
                    <button
                      v-else-if="targets[r.id] && !grants[r.id] && !outdated"
                      class="pg-link"
                      :disabled="!!pending"
                      @click="authorizePreview(r)"
                    >
                      {{ tr('authorize') }}
                    </button>
                  </small>
                  <small v-if="r.oauthState === 'needs_auth' && !targets[r.id]">{{ tr('oauthImportHint') }}</small>
                  <small v-if="r.oauthClient && targets[r.id]">
                    <button class="pg-link" :disabled="!!pending || outdated || detecting.has(r.id)" @click="editClient(r)">
                      {{ tr('oauthSettings') }}
                    </button>
                  </small>
                  <small v-for="diff in r.diff" :key="diff">{{ diff }}</small>
                  <details v-if="r.files?.length">
                    <summary>{{ tr('assets') }} ({{ r.files.length }})</summary>
                    <small v-for="path in r.files" :key="path">{{ path }}</small>
                  </details>
                </td>
                <td>
                  <label
                    ><input
                      :aria-label="r.name"
                      type="checkbox"
                      v-model="targets[r.id]"
                      @change="changeSelection(r)"
                    />
                    {{ tr(r.kind === 'mcp' ? 'enableService' : 'enableSkill') }}</label
                  >
                  <small>{{ tr(r.kind + 'Scope') }}</small>
                  <small v-if="r.status?.claude === 'gatewayConflict'" class="pg-danger">{{
                    tr('gatewayConflict')
                  }}</small>
                  <template v-for="c in clients" :key="c">
                    <small v-if="r.status?.[c] === 'conflict'" class="pg-danger"
                      >{{ label[c] }} · {{ r.name }} ·
                      {{ tr(r.kind === 'mcp' ? 'gatewayCoexist' : 'skillConflict') }}</small
                    >
                  </template>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
        <div class="pg-actions">
          <button class="cs-btn" @click="back">{{ tr('cancel') }}</button
          ><button
            v-if="outdated"
            class="cs-btn cs-btn--primary"
            @click="preview(current ? plugin : undefined)"
          >
            {{ tr('recheck') }}
          </button>
          <button
            v-else
            class="cs-btn cs-btn--primary"
            :disabled="busy || !!pending || checking || unconfirmed || !actionable"
            @click="applyPreview"
          >
            {{ review.update ? t('plugins.applyCount', { count: changing }) : tr('import') }}
          </button>
        </div>
      </div>
    </template>

    <section
      v-if="['detail', 'mcp', 'skill'].includes(screen)"
      class="cs-card pg-table"
      :class="screen === 'detail' ? 'pg-inventory' : 'pg-resources'"
    >
      <div v-if="screen === 'detail'" class="pg-between pg-pad">
        <h2 class="cs-section-title">{{ tr('contents') }}</h2>
        <div v-if="screen === 'detail' && plugin" class="pg-row" :inert="planned(plugin) !== plugin.enabled">
          <button class="pg-link" :title="tr('refresh')" @click="refresh"><RefreshCw :size="16" /></button>
          <button class="cs-btn" :disabled="!!plugin.removing" @click="scanSkills">{{ tr('scanLocal') }}</button>
          <button v-if="plugin.kind === 'custom'" class="cs-btn" @click="editor('mcp')">
            ＋ {{ tr('newMcp') }}
          </button>
          <button class="cs-btn" @click="editor('skill')">
            ＋ {{ tr(plugin.kind === 'custom' ? 'newSkill' : 'newPersonal') }}
          </button>
        </div>
      </div>
      <table>
        <thead v-if="screen !== 'detail'">
          <tr>
            <th>{{ tr(screen + 'Name') }}</th>
            <th>{{ tr('owner') }}</th>
            <th>{{ tr('sharedSwitch') }}</th>
            <th>{{ tr('actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="kind in ['mcp', 'skill']" :key="kind">
            <tr v-if="screen === 'detail' && rows.some(({ r }) => r.kind === kind)" class="pg-section">
              <th>{{ tr(kind === 'mcp' ? 'mcp' : 'skillTag') }}</th>
              <th>{{ tr(kind + 'Scope') }}</th>
              <th>{{ tr('sharedSwitch') }}</th>
              <th>{{ tr('actions') }}</th>
            </tr>
            <tr
              v-for="{ p, r } in rows.filter((row) => row.r.kind === kind)"
              :key="r.id"
              :inert="planned(p) !== p.enabled"
            >
              <td v-if="screen === 'detail'">
                <span class="pg-badge" :class="kind">{{ tr(kind + 'Tag') }}</span>
              </td>
              <td>
                <strong>{{ r.title }}</strong>
                <span v-if="r.customized" class="pg-badge custom">{{ tr('customized') }}</span>
                <small v-if="screen === 'detail'"
                  >{{ r.endpoint || r.name }} {{ r.origin === 'personal' ? tr('personal') : '' }}</small
                >
                <small v-if="r.oauthState">
                  OAuth · {{ tr(r.oauthState) }}
                  <button
                    v-if="!p.removing && r.oauthState === 'needs_auth'"
                    class="pg-link"
                    @click="authorizeSaved(p, r)"
                  >
                    {{ tr('authorize') }}
                  </button>
                </small>
                <small v-else-if="r.checkingServer" role="status">{{ tr('detectingAuth') }}</small>
                <small v-if="r.oauthClient">
                  <button class="pg-link" @click="editClient(r, p)">{{ tr('oauthSettings') }}</button>
                </small>
              </td>
              <td v-if="screen !== 'detail'">
                <button class="pg-link" @click="navigate('detail', p.id)">{{ p.name }}</button>
                <span v-if="r.legacyId" class="pg-muted pg-legacy">{{ tr('legacy') }}</span>
              </td>
              <td :title="details(r)">
                <span v-if="p.pending || r.pending" class="pg-muted">{{ tr('awaiting') }}</span>
                <span v-else-if="r.legacyId && r.status.claude === 'conflict'">{{ tr('unknown') }}</span>
                <button
                  v-else
                  class="pg-switch"
                  role="switch"
                  :disabled="!p.enabled || !!p.removing"
                  :aria-checked="r.selected"
                  :aria-label="r.name"
                  :aria-description="details(r)"
                  @click="toggle(p, r)"
                />
                <small v-if="!p.enabled && !p.pending">{{ tr('paused') }}</small>
                <small v-if="r.status.claude === 'gatewayConflict'" class="pg-danger">
                  {{ tr('gatewayConflict') }}
                  <button v-if="!p.removing" class="pg-link" @click="toggle(p, r, true)">
                    {{ tr('retryAction') }}
                  </button>
                </small>
                <template v-else v-for="c in clients" :key="c">
                  <small
                    v-if="issues.includes(r.status[c] || '') && !(r.oauthState && r.status[c] === 'needs_auth')"
                    class="pg-danger"
                  >
                    {{ label[c] }} ·
                    {{ tr(skillConflict(r, c) ? 'skillConflict' : r.issues?.[c] || r.status[c] || 'failed') }}
                    <span v-if="r.written?.[c]"> · {{ tr('previous') }}</span>
                    <button
                      v-if="!p.removing && r.status[c] === 'needs_auth'"
                      class="pg-link"
                      @click="authorizeSaved(p, r)"
                    >
                      {{ tr('authorize') }}
                    </button>
                    <button
                      v-else-if="
                        !p.removing && !r.pending && !p.pending && !(r.legacyId && r.status[c] === 'conflict')
                      "
                      class="pg-link"
                      @click="retry(p, r, c)"
                    >
                      {{ tr('retryAction') }}
                    </button>
                  </small>
                  <small
                    v-else-if="
                      r.status[c] === 'disconnected' ||
                      (screen === 'detail' &&
                        r.status[c] &&
                        r.status[c] !== 'off' &&
                        r.status[c] !== 'needs_auth' &&
                        (c === 'claude' || r.status.claude !== r.status.codex))
                    "
                  >
                    <template v-if="r.status[c] === 'disconnected' || r.status.claude !== r.status.codex"
                      >{{ label[c] }} · </template
                    >{{ resultText(r, c) }}
                  </small>
                </template>
              </td>
              <td>
                <button
                  v-if="p.pending || r.pending"
                  class="pg-link"
                  @click="askScope(p, p.pending ? undefined : r)"
                >
                  {{ tr('confirmScope') }}
                </button>
                <button v-else-if="screen !== 'detail'" class="pg-link" @click="navigate('detail', p.id)">
                  {{ tr('viewOwner') }} <ChevronRight :size="13" />
                </button>
                <div v-else-if="r.origin !== 'source'" class="pg-row">
                  <button class="pg-link" @click="actOn(p, r, true)">
                    {{ tr('edit') }}
                  </button>
                  <button class="pg-link pg-danger" @click="actOn(p, r, false)">
                    {{ tr('delete') }}
                  </button>
                </div>
                <button
                  v-else-if="r.kind === 'mcp' && !r.legacyId"
                  class="pg-link"
                  :disabled="!!p.removing"
                  @click="configure(p, r)"
                >{{ tr('configure') }}</button>
                <div v-else class="pg-row">
                  <button class="pg-link" @click="showResource(p, r)">{{ tr('view') }}</button>
                  <button v-if="r.kind === 'skill'" class="pg-link" @click="actOn(p, r, true)">{{ tr('edit') }}</button>
                </div>
              </td>
            </tr>
          </template>
          <tr v-for="item in independent" :key="'existing-' + item.name">
            <td>{{ item.name }}</td>
            <td>{{ tr(item.configured.has('unknown') ? 'unknown' : 'external') }}</td>
            <td>
              <span class="pg-badge"
                >{{
                  clients
                    .filter((c) => item.configured.has(c))
                    .map((c) => label[c])
                    .join(' · ')
                }}
                {{ tr(item.configured.has('unknown') ? 'readOnly' : 'localResource') }}</span
              >
            </td>
            <td class="pg-muted">{{ tr('kept') }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="!rows.length && !independent.length" class="pg-empty">{{ tr('empty') }}</div>
    </section>
    <div
      v-if="changes.length && (tabs.includes(screen) || screen === 'detail')"
      class="cs-card pg-between pg-batch"
    >
      <span role="status">{{ t('plugins.switchCount', { count: changes.length }) }}</span>
      <div class="pg-row">
        <button class="cs-btn" @click="discardSwitches">{{ tr('cancel') }}</button>
        <button class="cs-btn cs-btn--primary" @click="applySwitches">{{ tr('applySwitches') }}</button>
      </div>
    </div>
    <BaseModal
      :open="!!scope"
      :width="590"
      :title="t('plugins.scopeTitle', { name: scope?.r?.title || scope?.p.name })"
      @close="scope = undefined"
    >
      <div v-if="scope" class="pg-stack">
        <p>
          {{
            t('plugins.oldScope', {
              claude: tr(scope.values.claude ? 'enabled' : 'off'),
              codex: tr(scope.values.codex ? 'enabled' : 'off'),
            })
          }}
        </p>
        <p>{{ tr((scope.r?.kind || 'plugin') + 'Impact') }} {{ tr('laterHint') }}</p>
        <p v-if="error" class="pg-danger">{{ error }}</p>
      </div>
      <template #footer>
        <button class="cs-btn" @click="scope = undefined">{{ tr('later') }}</button>
        <button class="cs-btn" :disabled="busy" @click="decide(false)">{{ tr('disableBoth') }}</button>
        <button class="cs-btn cs-btn--primary" :disabled="busy" @click="decide(true)">
          {{ tr('enableBoth') }}
        </button>
      </template>
    </BaseModal>
    <BaseModal
      :open="!!failed"
      :width="560"
      :title="t('plugins.failedTitle', { client: failed ? label[failed.c] : '' })"
      @close="failed = undefined"
    >
      <template v-if="failed"
        >{{ failed.r.title }} · {{ details(failed.r) }}
        <p>{{ tr('retryHint') }}</p>
        <p v-if="error">{{ error }}</p></template
      >
      <template #footer>
        <button class="cs-btn" @click="failed = undefined">{{ tr('defer') }}</button>
        <button
          v-if="failed"
          class="cs-btn cs-btn--primary"
          :disabled="busy"
          @click="retry(failed.p, failed.r, failed.c)"
        >
          {{ tr('retryAction') }} {{ label[failed.c] }}
        </button>
      </template>
    </BaseModal>
    <OAuthClientModal
      v-if="clientEditor"
      :resource="clientEditor.resource"
      :authorized="clientEditor.resource.oauthState === 'authorized' || !!grants[clientEditor.resource.id]"
      :busy="busy"
      :error="error"
      @save="saveClient"
      @close="clientEditor = undefined; error = ''"
    />
    <BaseModal :open="!!inspect" :title="inspect?.resource.title || ''" @close="inspect = undefined">
      <pre style="white-space: pre-wrap; max-height: 55vh; overflow: auto">{{ inspect?.content }}</pre>
      <p v-for="file in inspect?.resource.files" :key="file">{{ file }}</p>
    </BaseModal>
    <BaseModal :open="!!scan" :title="tr('scanLocal')" @close="closeScan">
      <div v-if="scan" class="pg-stack pg-local">
        <code>{{ scan.directory }}</code>
        <p>{{ tr(scan.items.length ? 'localScanHint' : 'scanEmpty') }}</p>
        <div v-for="item in scan.items" :key="item.name" class="pg-between">
          <strong>{{ item.name }}</strong>
          <span :class="item.issue ? 'pg-danger' : 'pg-muted'">{{ tr(item.issue || 'readyToRegister') }}</span>
        </div>
        <p v-if="error" role="alert" class="pg-danger">{{ error }}</p>
      </div>
      <template #footer>
        <button class="cs-btn" :disabled="busy" @click="closeScan">{{ tr('cancel') }}</button>
        <button class="cs-btn" :disabled="busy" @click="scanSkills">{{ tr('rescan') }}</button>
        <button
          class="cs-btn cs-btn--primary"
          :disabled="busy || !eligible || scanConflict"
          @click="registerSkills"
        >
          {{ t('plugins.registerCount', { count: eligible }) }}
        </button>
      </template>
    </BaseModal>
    <BaseModal
      :open="confirm"
      :title="tr(removing ? 'delete' : blocked ? 'blockedRemoval' : 'uninstall')"
      @close="cancelRemoval"
    >
      <div v-if="blocked && removal" class="pg-stack pg-local">
        <strong>{{ plugin?.name }}</strong>
        <p v-if="removal.personal.length">{{ tr('personal_skills') }} {{ removal.personal.join('、') }}</p>
        <p v-if="removal.unregistered.length">{{ tr('unregistered_skills') }} {{ removal.unregistered.join('、') }}</p>
      </div>
      <div v-else class="pg-stack pg-local">
        <section v-if="removal?.modified.length" class="pg-alert" role="alert">
          <strong>{{ tr('modified_skills') }}</strong>
          <ul>
            <li v-for="name in removal.modified" :key="name">{{ name }}</li>
          </ul>
          <p>{{ tr('discardWarning') }}</p>
        </section>
        <strong
          >{{ plugin?.name }} ·
          {{
            removing?.title ||
            plugin?.resources
              .filter((r) => r.origin !== 'personal')
              .map((r) => r.title)
              .join('、')
          }}</strong
        >
        <p>{{ tr('confirm') }}</p>
        <template v-for="c in clients" :key="c">
          <small v-if="plugin"
            >{{ label[c] }} ·
            {{
              plugin.resources
                .filter((r) => (removing ? r.id === removing.id : r.origin !== 'personal') && r.written?.[c])
                .map((r) => r.aliases?.[c] || r.name)
                .join('、') || '—'
            }}</small
          >
        </template>
        <p v-if="removing && plugin?.resources.length === 1">{{ tr('last') }}</p>
        <p v-if="error" role="alert" class="pg-danger">{{ error }}</p>
      </div>
      <template #footer
        ><button class="cs-btn" @click="cancelRemoval">{{ tr('cancel') }}</button
        ><button v-if="!blocked" class="cs-btn cs-btn--danger" :disabled="busy" @click="destroy">
          {{ tr(removing ? 'delete' : removal?.modified.length ? 'discardUninstall' : 'uninstall') }}
        </button></template
      >
    </BaseModal>
  </section>
</template>

<style scoped>
.pg-local {
  overflow-wrap: anywhere;
}
.pg-local code {
  user-select: text;
}

.pg-archive {
  margin-right: 16px;
}

.pg-archive:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

@media (max-width: 820px) {
  .pg .pg-scope {
    flex-basis: 100%;
    margin-left: 0;
  }

  .pg-archive {
    display: flex;
    margin: 0 auto 6px;
  }

  .pg-overview .pg-ident {
    gap: 8px;
    font-size: 14px;
  }
}

.pg-overview-actions {
  flex-wrap: wrap;
  justify-content: flex-end;
}

.pg-overview-actions .pg-access {
  min-width: 126px;
}

.pg-overview-actions .pg-create {
  min-width: 150px;
}
</style>
