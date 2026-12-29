<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Plus, ChevronRight, RefreshCw } from 'lucide-vue-next'
import {
  api,
  Catalog,
  Clients,
  Draft,
  Import,
  Input,
  clients,
  label,
  type Plugin,
  type Resource,
  type Preview,
  type Client,
} from '../../services/plugins'
import { McpServer, ServerType, fetchMcpServers } from '../../services/mcp'
import { skills } from '../../services/skills'
import { openExternal } from '../../utils/openExternal'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import BaseModal from '../common/BaseModal.vue'
import ResourceEditor from './ResourceEditor.vue'
import './plugins.css'

const { t, te } = useI18n(),
  router = useRouter(),
  route = useRoute()
const tr = (key: string) => t('plugins.' + key)
const cat = ref(new Catalog()),
  busy = ref(false),
  error = ref(''),
  notes = ref<string[]>([])
const tabs = ['overview', 'mcp', 'skill']
const sources = ['all', 'official', 'custom', 'third']
const menu = ref(''),
  filter = ref(sources.find((source) => source === route.query.source) ?? 'all'),
  screen = ref(tabs.find((view) => view === route.query.view) ?? 'overview')
const originView = ref(screen.value)
const local = ref<McpServer[]>([])
const inspect = ref<{ resource: Resource; content: string }>()
async function showResource(p: Plugin, r: Resource) {
  await run(async () => {
    inspect.value = { resource: r, content: await api.Inspect(p.id, r.id) }
  })
}
function tab(view: string) {
  navigate(view)
  originView.value = view
  if (view === 'mcp')
    void run(async () => {
      local.value = (await fetchMcpServers()) || []
    })
}
function openAccess() {
  const query: Record<string, string> = {}
  if (screen.value !== 'overview') query.view = screen.value
  if (filter.value !== 'all') query.source = filter.value
  void router.push({ path: '/plugins/access', query })
}
const current = ref(''),
  editing = ref(false),
  newName = ref(''),
  choice = ref('')
const plugin = computed(() => cat.value.plugins.find((p) => p.id === current.value))
const shown = computed(() =>
  cat.value.plugins.filter((p) => filter.value === 'all' || filter.value === p.kind),
)
// 仅汇总本地记录的展示，插件资源和网关服务各自保留独立行。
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
function authorizeSaved(p: Plugin, r: Resource) {
  void run(async () => {
    await openExternal(await api.AuthorizeSaved(p.id, r.id))
    notes.value = [tr('authorizing')]
  })
}
const rows = computed(() =>
  cat.value.plugins
    .flatMap((p) =>
      p.resources
        .filter((r) => ['sync', 'detail'].includes(screen.value) || r.kind === screen.value)
        .map((r) => ({ p, r })),
    )
    .filter(({ p }) => screen.value !== 'detail' || p.id === plugin.value?.id),
)
const draft = ref(new Draft()),
  manual = ref(false)
const input = ref(new Import({ source: new Input({ kind: 'github' }) })),
  review = ref<Preview>(),
  targets = ref<Record<string, Clients>>({})
const previousSource = computed(() => cat.value.plugins.find((p) => p.id === review.value?.plugin.id))
const alias = ref<{ owner?: Plugin; r: Resource; c: Client; name: string }>()
function cancelAlias() {
  alias.value = undefined
  error.value = ''
}
function changeInput(kind: string) {
  input.value.source = new Input({ kind })
  input.value.config = ''
}
function saveAlias() {
  const a = alias.value
  if (!a) return
  void run(async () => {
    if (a.owner) accept(await api.Alias(a.owner.id, a.r.id, a.c, a.name))
    else if (review.value) {
      const name = review.value.plugin.name
      review.value = await api.PreviewAlias(review.value.token, a.r.id, a.c, a.name)
      review.value.plugin.name = name
      targets.value[a.r.id][a.c] = true
    }
    alias.value = undefined
  })
}
const confirm = ref(false),
  removing = ref<Resource>(),
  localName = ref('')
const personal = computed(() => plugin.value?.resources.filter((r) => r.origin === 'personal') || [])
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
function selected(p: Plugin, c: Client) {
  return p.resources.some((r) => r.selected[c])
}
function explain(note: string) {
  const [item, code] = note.split(' · ')
  return code && te('plugins.' + code) ? item + ' · ' + tr(code) : note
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
    if (location && te('plugins.' + key)) {
      error.value = tr(key) + ' · ' + location
      return
    }
    error.value = te('plugins.' + key) ? tr(key) : key.endsWith(' · retry') ? explain(key) : tr('failed')
  } finally {
    busy.value = false
  }
}
function navigate(view: string, id = '') {
  screen.value = view
  current.value = id
  editing.value = false
  menu.value = ''
  error.value = ''
  choice.value = ''
  notes.value = []
  if (view === 'import') input.value = new Import({ source: new Input({ kind: 'github' }) })
}
function accept(result: Catalog, focus = false) {
  cat.value = result
  if (focus) {
    navigate(result.focus ? 'detail' : originView.value, result.focus)
  }
  // 保留导入、更新和卸载的明细。启停和重试时，冲突提示不占据页头。
  notes.value = []
  const owner = result.plugins.find((p) => p.id === result.focus)
  for (const note of result.notices || []) {
    if (!focus && notifyConflict(note, owner)) continue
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
function back() {
  if (screen.value === 'editor' && manual.value) {
    screen.value = 'import'
    error.value = ''
    return
  }
  if (screen.value === 'preview' && !review.value?.update) {
    screen.value = 'import'
    error.value = ''
    return
  }
  if (['editor', 'preview'].includes(screen.value) && current.value) {
    navigate('detail', current.value)
    return
  }
  navigate(originView.value)
}
function toggle(p: Plugin, c: Client, r?: Resource) {
  if (!r && !selected(p, c)) {
    navigate('detail', p.id)
    choice.value = c
    return
  }
  void run(async () => accept(await api.Switch(p.id, r?.id || '', c, !(r ? r.selected[c] : p.enabled[c]))))
}
function editor(kind: string, r?: Resource, asManual = false) {
  const p = plugin.value
  void run(async () => {
    manual.value = asManual
    draft.value =
      r && p
        ? await api.Draft(p.id, r.id)
        : new Draft({
            clients: new Clients(p?.enabled),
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
  void run(async () => accept(await api.Save(current.value, name, v), true))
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
function remove(r?: Resource) {
  removing.value = r
  confirm.value = true
  localName.value = (plugin.value?.name || '') + tr('localSuffix')
  error.value = ''
}
function cancelRemoval() {
  confirm.value = false
  if (screen.value !== 'detail') current.value = ''
}
function resume(p: Plugin) {
  const pending = p.removing
  if (!pending) return
  run(async () => accept(await api.Remove(p.id, pending.resourceId, pending.localName), true))
}
function destroy() {
  void run(async () => {
    const result = await api.Remove(current.value, removing.value?.id || '', localName.value)
    confirm.value = false
    accept(result, true)
  })
}
const outdated = ref(false)
const mixed = computed(() =>
  review.value?.plugin.resources.some((r) => r.diff?.some((line) => line.startsWith('! '))),
)
const actionable = computed(
  () =>
    !review.value?.update ||
    review.value.plugin.resources.some((r) => ['add', 'update'].includes(r.change)) ||
    previousSource.value?.source.branch !== review.value.plugin.source.branch,
)
function applyPreview() {
  void run(async () => {
    if (!review.value || outdated.value || !actionable.value) return
    try {
      accept(await api.Apply(review.value.token, review.value.plugin.name, targets.value), true)
    } catch (e) {
      if (getErrorMessage(e, '') === 'stale') outdated.value = true
      throw e
    }
  })
}
function preview(p?: Plugin) {
  void run(async () => {
    const v = await api.Preview(p ? new Import({ updateId: p.id }) : input.value)
    outdated.value = false
    review.value = v
    targets.value = Object.fromEntries(v.plugin.resources.map((r) => [r.id, new Clients(r.selected)]))
    if (p) current.value = p.id
    screen.value = 'preview'
  })
}
function act(key: string) {
  if (key === 'newSkill' || key === 'newMcp') editor(key === 'newSkill' ? 'skill' : 'mcp')
  else navigate(key)
}
const issues = ['failed', 'conflict', 'retry', 'needs_auth']
const hasIssue = (p: Plugin, c: Client) => p.resources.some((r) => issues.includes(r.status[c] || ''))
</script>

<template>
  <section class="cs-page pg" :inert="busy" :aria-busy="busy" @click="menu = ''" @keydown.esc="menu = ''">
    <button v-if="!tabs.includes(screen)" class="pg-link pg-row pg-back" @click="back">
      <ArrowLeft :size="15" />{{ tr(screen === 'preview' && !review?.update ? 'import' : 'overview') }}
    </button>
    <p v-if="error && !confirm && !alias" class="pg-alert" role="alert">{{ error }}</p>
    <div v-if="notes.length" class="pg-hint" role="status">
      <div v-for="msg in notes" :key="msg">{{ explain(msg) }}</div>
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
          <button class="cs-btn pg-access" @click="openAccess">{{ tr('access') }}</button>
          <button v-if="screen !== 'overview'" class="cs-btn cs-btn--primary pg-create" @click="editor(screen)">
            {{ tr(screen === 'mcp' ? 'newMcp' : 'newSkill') }}
          </button>
          <div v-else class="pg-menu">
            <button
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
          </button>
        </div>
        <div v-if="screen === 'overview'" class="pg-row">
          <span class="pg-muted">{{ tr('origin') }}</span>
          <div class="pg-filter">
            <button
              v-for="f in sources"
              :key="f"
              :aria-pressed="filter === f"
              @click="filter = f"
            >
              {{ tr(f) }}
            </button>
          </div>
        </div>
      </div>
      <div v-if="screen === 'overview'" class="cs-card pg-table">
        <table>
          <thead>
            <tr>
              <th>{{ tr('name') }}</th>
              <th>{{ tr('origin') }}</th>
              <th>{{ tr('includes') }}</th>
              <th v-for="c in clients" :key="c">{{ label[c] }}</th>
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
              <td v-for="c in clients" :key="c">
                <button
                  v-if="selected(p, c)"
                  class="pg-switch"
                  role="switch"
                  :aria-label="p.name + ' ' + label[c]"
                  :aria-checked="p.enabled[c]"
                  @click="toggle(p, c)"
                />
                <button v-else class="pg-link" @click="toggle(p, c)">{{ tr('choose') }}</button>
                <button
                  v-if="p.resources.some((r) => skillConflict(r, c))"
                  class="pg-link pg-danger pg-attention"
                  @click="tab('skill')"
                >
                  {{ tr('attention') }}
                </button>
                <small v-else-if="hasIssue(p, c)" class="pg-danger">{{ tr('attention') }}</small>
              </td>
              <td>
                <button v-if="showSkillLink(p)" class="pg-link" @click="tab('skill')">
                  {{ tr('viewSkills') }} <ChevronRight :size="13" />
                </button>
                <button v-else class="pg-link" @click="navigate('detail', p.id)">
                  {{ tr('detail') }} <ChevronRight :size="13" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-if="!shown.length && !busy" class="pg-empty">{{ tr('empty') }}</div>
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
              <span class="pg-badge">{{ tr(plugin.kind) }}</span
              ><button v-if="plugin.kind === 'custom'" class="pg-link" @click="beginRename(plugin)">
                {{ tr('rename') }}
              </button>
            </div>
            <p class="cs-page-sub">
              {{ plugin.source.location || tr('append') }} {{ plugin.source.subdir }} {{ plugin.version }}
            </p>
          </div>
        </div>
        <div class="pg-row">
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
          <h2 class="cs-section-title">{{ tr('byClient') }}</h2>
          <p class="cs-page-sub">{{ tr('switchHint') }}</p>
        </div>
        <div v-for="c in clients" :key="c" class="pg-row">
          {{ label[c] }}
          <button
            v-if="selected(plugin, c)"
            class="pg-switch"
            role="switch"
            :aria-label="plugin.name + ' ' + label[c]"
            :aria-checked="plugin.enabled[c]"
            @click="toggle(plugin, c)"
          />
          <button v-else class="pg-link" @click="choice = c">{{ tr('chooseItems') }}</button>
        </div>
      </div>
    </template>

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

    <template v-else-if="screen === 'preview' && review">
      <h1 class="cs-page-title">{{ tr(review.update ? 'review' : 'chooseItems') }}</h1>
      <p class="pg-muted">{{ tr(review.update ? 'updateHint' : 'previewHint') }}</p>
      <div class="cs-card pg-box pg-stack">
        <label
          >{{ tr('name') }}<input class="cs-input" v-model="review.plugin.name" :disabled="review.update"
        /></label>
        <small v-if="review.update && previousSource"
          >{{ previousSource.source.branch || 'HEAD' }} · {{ previousSource.version }} →</small
        >
        <small
          >{{ review.plugin.source.location }} {{ review.plugin.source.subdir }}
          {{ review.plugin.source.branch }} {{ review.plugin.version }}</small
        >
        <p v-if="mixed" class="pg-alert">{{ tr('mixed') }}</p>
        <p v-if="!actionable" class="pg-hint">{{ tr('noChange') }}</p>
        <table class="pg-preview">
          <thead>
            <tr>
              <th>{{ tr('resource') }}</th>
              <th v-if="review.update">{{ tr('change') }}</th>
              <th v-for="c in clients" :key="c">{{ label[c] }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in review.plugin.resources" :key="r.id">
              <td>
                <strong>{{ r.title }}</strong
                ><small>{{ tr(r.kind + 'Tag') }} · {{ r.name }} {{ r.endpoint }}</small>
                <small v-for="diff in r.diff" :key="diff">{{ diff }}</small>
                <details v-if="r.files?.length">
                  <summary>{{ tr('assets') }} ({{ r.files.length }})</summary>
                  <small v-for="path in r.files" :key="path">{{ path }}</small>
                </details>
              </td>
              <td v-if="review.update">{{ tr(r.change === 'add' ? 'added' : r.change) }}</td>
              <td v-for="c in clients" :key="c">
                <input
                  :aria-label="r.name + ' ' + label[c]"
                  type="checkbox"
                  v-model="targets[r.id][c]"
                  :disabled="review.update || r.status?.[c] === 'conflict'"
                /><small v-if="r.aliases?.[c]">{{ r.aliases[c] }}</small>
                <button
                  v-if="!review.update && r.kind === 'mcp' && r.status?.[c] === 'conflict'"
                  class="pg-link"
                  @click="alias = { r, c, name: '' }"
                >
                  {{ tr('alias') }}
                </button>
                <small v-if="r.status?.[c] === 'conflict'" class="pg-danger">{{ tr('conflict') }}</small>
              </td>
            </tr>
          </tbody>
        </table>
        <div class="pg-actions">
          <button class="cs-btn" @click="back">{{ tr('cancel') }}</button
          ><button v-if="outdated" class="cs-btn cs-btn--primary" @click="preview(plugin)">
            {{ tr('recheck') }}
          </button>
          <button v-else class="cs-btn cs-btn--primary" :disabled="busy || !actionable" @click="applyPreview">
            {{ tr(review.update ? 'apply' : 'import') }}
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
        <div v-if="screen === 'detail' && plugin" class="pg-row">
          <button class="pg-link" :title="tr('refresh')" @click="refresh"><RefreshCw :size="16" /></button>
          <button v-if="plugin.kind === 'custom'" class="cs-btn" @click="editor('mcp')">
            ＋ {{ tr('newMcp') }}
          </button>
          <button class="cs-btn" @click="editor('skill')">＋ {{ tr('newSkill') }}</button>
        </div>
      </div>
      <table>
        <thead>
          <tr>
            <th v-if="screen === 'detail'">{{ tr('type') }}</th>
            <th>{{ tr(screen === 'detail' ? 'resource' : screen + 'Name') }}</th>
            <th v-if="screen !== 'detail'">{{ tr('owner') }}</th>
            <th v-for="c in clients" :key="c" :class="{ highlight: choice === c }">{{ label[c] }}</th>
            <th>{{ tr('actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="{ p, r } in rows" :key="r.id">
            <td v-if="screen === 'detail'">
              <span class="pg-badge" :class="r.kind">{{ tr(r.kind + 'Tag') }}</span>
            </td>
            <td>
              <strong>{{ r.title }}</strong
              ><small
                >{{ r.name }} {{ r.endpoint }} {{ r.origin === 'personal' ? tr('personal') : '' }}</small
              >
            </td>
            <td v-if="screen !== 'detail'">
              <button class="pg-link" @click="navigate('detail', p.id)">{{ p.name }}</button>
            </td>
            <td
              v-for="c in clients"
              :key="c"
              :class="{
                highlight: choice === c,
                'pg-skill-conflict': screen === 'skill' && skillConflict(r, c),
              }"
            >
              <small v-if="selected(p, c) && !p.enabled[c]">{{
                tr(r.selected[c] ? 'pausedYes' : 'pausedNo')
              }}</small>
              <button
                v-else
                class="pg-switch"
                role="switch"
                :disabled="!!p.removing"
                :aria-checked="r.selected[c]"
                :aria-label="r.name + ' ' + label[c]"
                @click="toggle(p, c, r)"
              />
              <small v-if="screen === 'skill' && skillConflict(r, c)" class="pg-danger">
                {{ tr('skillConflict') }}
              </small>
              <small
                v-else-if="r.status[c] !== 'off'"
                :class="{ 'pg-danger': issues.includes(r.status[c] || '') }"
                >{{ tr(r.issues?.[c] || r.status[c] || 'off') }}</small
              >
              <button
                v-if="r.kind === 'mcp' && r.status[c] === 'conflict'"
                class="pg-link"
                @click="alias = { owner: p, r, c, name: '' }"
              >
                {{ tr('alias') }}
              </button>
              <small v-if="r.aliases?.[c]">{{ r.aliases[c] }}</small>
              <small v-if="r.issues?.[c] && !(screen === 'skill' && skillConflict(r, c))"
                >{{ r.aliases?.[c] || r.name }} · {{ tr(r.written?.[c] ? 'previous' : 'unwritten') }}</small
              >
              <button
                v-if="!p.removing && r.status[c] === 'needs_auth'"
                class="pg-link"
                @click="authorizeSaved(p, r)"
              >
                {{ tr('authorize') }}
              </button>
              <button
                v-else-if="!p.removing && issues.includes(r.status[c] || '')"
                class="pg-link"
                @click="run(async () => accept(await api.Retry(p.id, r.id, c)))"
              >
                {{ tr('retryAction') }}
              </button>
            </td>
            <td>
              <button v-if="screen !== 'detail'" class="pg-link" @click="navigate('detail', p.id)">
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
              <button class="pg-link" v-else @click="showResource(p, r)">{{ tr('view') }}</button>
            </td>
          </tr>
          <tr v-for="item in independent" :key="'existing-' + item.name">
            <td>{{ item.name }}</td>
            <td>
              <span class="pg-badge">{{ tr('localResource') }}</span>
            </td>
            <td v-for="c in clients" :key="c">
              <span v-if="item.configured.has(c)">{{ tr('configured') }}</span>
              <span v-else class="pg-dash">—</span>
            </td>
            <td class="pg-dash">—</td>
          </tr>
          <template v-if="screen === 'mcp'">
            <tr v-for="srv in local" :key="'local-' + srv.id">
              <td>{{ srv.name }}</td>
              <td>
                <span class="pg-badge">{{ tr('independentGateway') }}</span>
              </td>
              <td v-for="c in clients" :key="c" class="pg-dash">—</td>
              <td>
                <button
                  class="pg-link"
                  @click="router.push('/mcp/diagnostics?view=upstream&server=' + srv.id)"
                >
                  {{ tr('upstream') }} <ChevronRight :size="13" />
                </button>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
      <div v-if="!rows.length && !independent.length && !(screen === 'mcp' && local.length)" class="pg-empty">
        {{ tr('empty') }}
      </div>
    </section>

    <BaseModal :open="!!alias" :title="tr('alias')" @close="cancelAlias">
      <form v-if="alias" class="pg-stack" @submit.prevent="saveAlias">
        <label
          >{{ label[alias.c] }} · {{ alias.r.name }}<input v-model="alias.name" class="cs-input" required
        /></label>
        <p v-if="error" class="pg-danger" role="alert">{{ error }}</p>
        <div class="pg-actions">
          <button type="button" class="cs-btn" @click="cancelAlias">
            {{ tr('cancel') }}
          </button>
          <button class="cs-btn cs-btn--primary" :disabled="busy">{{ tr('save') }}</button>
        </div>
      </form>
    </BaseModal>
    <BaseModal :open="!!inspect" :title="inspect?.resource.title || ''" @close="inspect = undefined">
      <pre style="white-space: pre-wrap; max-height: 55vh; overflow: auto">{{ inspect?.content }}</pre>
      <p v-for="file in inspect?.resource.files" :key="file">{{ file }}</p>
    </BaseModal>
    <BaseModal :open="confirm" :title="tr(removing ? 'delete' : 'uninstall')" @close="cancelRemoval">
      <div class="pg-stack">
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
        <label v-if="!removing && personal.length"
          >{{ tr('move') }} · {{ personal.map((r) => r.title).join('、')
          }}<input class="cs-input" v-model="localName"
        /></label>
        <p v-if="error" role="alert" class="pg-danger">{{ error }}</p>
      </div>
      <template #footer
        ><button class="cs-btn" @click="cancelRemoval">{{ tr('cancel') }}</button
        ><button class="cs-btn cs-btn--danger" :disabled="busy" @click="destroy">
          {{ tr(removing ? 'delete' : 'uninstall') }}
        </button></template
      >
    </BaseModal>
  </section>
</template>

<style scoped>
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
