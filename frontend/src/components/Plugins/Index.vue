<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, ChevronDown, Plus, ChevronRight, RefreshCw } from 'lucide-vue-next'
import {
  api,
  Catalog,
  Clients,
  Draft,
  Import,
  Input,
  Instructions,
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
const menu = ref(''),
  filter = ref('all'),
  screen = ref(route.query.view === 'skill' ? 'skill' : 'overview')
const current = ref(''),
  editing = ref(false),
  newName = ref(''),
  choice = ref('')
const plugin = computed(() => cat.value.plugins.find((p) => p.id === current.value))
const shown = computed(() =>
  cat.value.plugins.filter((p) => filter.value === 'all' || filter.value === p.kind),
)
const rows = computed(() =>
  cat.value.plugins
    .flatMap((p) =>
      p.resources
        .filter((r) => ['sync', 'detail'].includes(screen.value) || r.kind === screen.value)
        .map((r) => ({ p, r })),
    )
    .filter(({ p }) => screen.value !== 'detail' || p.id === plugin.value?.id),
)
const rules = ref(new Instructions()),
  draft = ref(new Draft()),
  manual = ref(false)
const input = ref(new Import({ source: new Input({ kind: 'github' }) })),
  review = ref<Preview>(),
  targets = ref<Record<string, Clients>>({})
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
async function run(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notes.value = []
  menu.value = ''
  try {
    await fn()
  } catch (e) {
    const key = getErrorMessage(e, 'failed')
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
  if (view === 'instructions') rules.value = Instructions.createFrom(JSON.stringify(cat.value.instructions))
}
function accept(result: Catalog, focus = false) {
  cat.value = result
  if (focus) {
    filter.value = 'all'
    navigate(result.focus ? 'detail' : 'overview', result.focus)
  }
  notes.value = result.notices || []
}
function refresh() {
  return run(async () => accept(await api.List()))
}
onMounted(refresh)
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
  navigate('overview')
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
function destroy() {
  void run(async () => {
    const result = await api.Remove(current.value, removing.value?.id || '', localName.value)
    confirm.value = false
    accept(result, true)
  })
}
function preview(p?: Plugin) {
  void run(async () => {
    const v = await api.Preview(p ? new Import({ updateId: p.id }) : input.value)
    review.value = v
    targets.value = Object.fromEntries(v.plugin.resources.map((r) => [r.id, new Clients(r.selected)]))
    if (p) current.value = p.id
    screen.value = 'preview'
  })
}
function act(key: string) {
  if (key === 'newSkill' || key === 'newMcp') editor(key === 'newSkill' ? 'skill' : 'mcp')
  else if (key === 'diagnostics') void router.push('/mcp/diagnostics')
  else if (key === 'independent') void router.push('/mcp')
  else navigate(key)
}
const more = ['mcp', 'skill', 'sources', 'instructions', 'sync', 'diagnostics', 'independent']
const issues = ['failed', 'conflict', 'retry', 'needs_auth']
const hasIssue = (p: Plugin, c: Client) => p.resources.some((r) => issues.includes(r.status[c] || ''))
</script>

<template>
  <section class="cs-page pg" :inert="busy" :aria-busy="busy" @click="menu = ''" @keydown.esc="menu = ''">
    <button v-if="screen !== 'overview'" class="pg-link pg-row pg-back" @click="back">
      <ArrowLeft :size="15" />{{ tr(screen === 'preview' && !review?.update ? 'import' : 'overview') }}
    </button>
    <p v-if="error && !confirm" class="pg-alert" role="alert">{{ error }}</p>
    <div v-if="notes.length" class="pg-hint" role="status">
      <div v-for="msg in notes" :key="msg">{{ explain(msg) }}</div>
    </div>
    <div v-if="busy" class="pg-loading">{{ tr('working') }}</div>
    <template v-if="screen === 'overview'">
      <header class="cs-page-head">
        <h1 class="cs-page-title">{{ tr('overview') }}</h1>
        <div class="pg-row">
          <div v-for="m in ['more', 'add']" :key="m" class="pg-menu">
            <button
              class="cs-btn"
              :class="{ 'cs-btn--primary': m === 'add' }"
              :aria-expanded="menu === m"
              @click.stop="menu = menu === m ? '' : m"
            >
              <Plus v-if="m === 'add'" :size="16" />{{ tr(m) }}<ChevronDown v-if="m === 'more'" :size="14" />
            </button>
            <div v-if="menu === m" class="cs-card pg-pop">
              <button
                v-for="key in m === 'more' ? more : ['import', 'newMcp', 'newSkill']"
                :key="key"
                @click="act(key)"
              >
                {{ tr(key) }}
              </button>
            </div>
          </div>
        </div>
      </header>
      <div class="pg-filter">
        <button
          v-for="f in ['all', 'official', 'custom', 'third']"
          :key="f"
          :aria-pressed="filter === f"
          @click="filter = f"
        >
          {{ tr(f) }}
        </button>
      </div>
      <div class="cs-card pg-table">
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
                <button class="pg-ident" @click="navigate('detail', p.id)">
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
                <small v-if="hasIssue(p, c)" class="pg-danger">{{ tr('attention') }}</small>
              </td>
              <td>
                <button class="pg-link" @click="navigate('detail', p.id)">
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
              ><button class="pg-link" @click="beginRename(plugin)">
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
      <div class="cs-card pg-box pg-between pg-masters">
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

    <template v-else-if="['mcp', 'skill', 'sync', 'sources', 'instructions'].includes(screen)">
      <div class="pg-between">
        <h1 class="cs-page-title">{{ tr(screen) }}</h1>
        <button v-if="screen === 'mcp'" class="cs-btn" @click="act('independent')">
          {{ tr('independent') }}
        </button>
        <button v-if="screen === 'sync'" class="cs-btn" @click="refresh">
          <RefreshCw :size="14" />{{ tr('refresh') }}
        </button>
      </div>
      <div v-if="screen === 'sources'" class="cs-card pg-box pg-stack">
        <div v-for="p in cat.plugins.filter((i) => i.kind !== 'custom')" :key="p.id" class="pg-between">
          <div>
            <button class="pg-link" @click="navigate('detail', p.id)">{{ p.name }}</button
            ><small
              >{{ p.source.location }} {{ p.source.branch }} {{ p.source.subdir }} {{ p.version }}</small
            >
          </div>
          <button class="cs-btn" @click="preview(p)">{{ tr('check') }}</button>
        </div>
        <p v-if="!cat.plugins.some((p) => p.kind !== 'custom')">{{ tr('emptySources') }}</p>
      </div>
      <form
        v-if="screen === 'instructions'"
        class="cs-card pg-box pg-stack"
        @submit.prevent="
          run(async () => {
            await api.Instructions(rules)
            accept(await api.List())
            navigate('overview')
          })
        "
      >
        <textarea v-model="rules.text" class="cs-textarea" rows="14" />
        <label v-for="c in clients" :key="c"
          ><input type="checkbox" v-model="rules.clients[c]" /> {{ label[c] }}</label
        >
        <button class="cs-btn cs-btn--primary">{{ tr('save') }}</button>
      </form>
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
      <div class="pg-filter">
        <button
          v-for="kind in ['github', 'local', 'config', 'manual']"
          :key="kind"
          :aria-pressed="input.source.kind === kind"
          @click="input.source.kind = kind"
        >
          {{ tr(kind) }}
        </button>
      </div>
      <form class="cs-card pg-box pg-stack" @submit.prevent="preview()">
        <template v-if="['github', 'local'].includes(input.source.kind)">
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
            >{{ tr('config')
            }}<textarea
              class="cs-textarea pg-code"
              v-model="input.config"
              required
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
          <button class="cs-btn cs-btn--primary" :disabled="busy">{{ tr('preview') }}</button>
        </div>
      </form>
    </template>

    <template v-else-if="screen === 'preview' && review">
      <h1 class="cs-page-title">{{ tr(review.update ? 'review' : 'chooseItems') }}</h1>
      <p class="pg-muted">{{ tr(review.update ? 'updateHint' : 'previewHint') }}</p>
      <div class="cs-card pg-box pg-stack">
        <label
          >{{ tr('name') }}<input class="cs-input" v-model="review.plugin.name" :disabled="review.update"
        /></label>
        <small
          >{{ review.plugin.source.location }} {{ review.plugin.source.subdir }}
          {{ review.plugin.source.branch }} {{ review.plugin.version }}</small
        >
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
                /><small v-if="r.status?.[c] === 'conflict'" class="pg-danger">{{ tr('conflict') }}</small>
              </td>
            </tr>
          </tbody>
        </table>
        <div class="pg-actions">
          <button class="cs-btn" @click="back">{{ tr('cancel') }}</button
          ><button
            class="cs-btn cs-btn--primary"
            :disabled="busy"
            @click="
              run(async () => accept(await api.Apply(review!.token, review!.plugin.name, targets), true))
            "
          >
            {{ tr(review.update ? 'apply' : 'import') }}
          </button>
        </div>
      </div>
    </template>

    <section v-if="['detail', 'mcp', 'skill', 'sync'].includes(screen)" class="cs-card pg-table pg-inventory">
      <div class="pg-between pg-pad">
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
            <th>{{ tr('type') }}</th>
            <th>{{ tr('resource') }}</th>
            <th v-if="screen !== 'detail'">{{ tr('owner') }}</th>
            <th v-for="c in clients" :key="c" :class="{ highlight: choice === c }">{{ label[c] }}</th>
            <th>{{ tr('actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-if="
              screen === 'detail' &&
              plugin?.kind === 'custom' &&
              !plugin.resources.some((r) => r.kind === 'mcp')
            "
          >
            <td colspan="4" class="pg-muted">{{ tr('noMcp') }}</td>
            <td>
              <button class="pg-link" @click="editor('mcp')">{{ tr('newMcp') }}</button>
            </td>
          </tr>
          <tr v-for="{ p, r } in rows" :key="r.id">
            <td>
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
            <td v-for="c in clients" :key="c" :class="{ highlight: choice === c }">
              <button
                class="pg-switch"
                role="switch"
                :aria-checked="r.selected[c]"
                :aria-label="r.name + ' ' + label[c]"
                @click="toggle(p, c, r)"
              />
              <small
                v-if="r.selected[c] || r.status[c] !== 'off'"
                :class="{ 'pg-danger': issues.includes(r.status[c] || '') }"
                >{{ tr(r.status[c] || 'off') }}</small
              >
              <button
                v-if="issues.includes(r.status[c] || '')"
                class="pg-link"
                @click="run(async () => accept(await api.Retry(p.id, r.id, c)))"
              >
                {{ tr('retryAction') }}
              </button>
            </td>
            <td>
              <div v-if="r.origin !== 'source'" class="pg-row">
                <button class="pg-link" @click="actOn(p, r, true)">
                  {{ tr('edit') }}
                </button>
                <button class="pg-link pg-danger" @click="actOn(p, r, false)">
                  {{ tr('delete') }}
                </button>
              </div>
              <span v-else>{{ tr('sourceItem') }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!rows.length" class="pg-empty">{{ tr('empty') }}</div>
    </section>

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
