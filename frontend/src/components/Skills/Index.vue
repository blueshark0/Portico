<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  ArrowLeft,
  BookOpen,
  ListChecks,
  Monitor,
  Folder,
  Plus,
  RefreshCw,
  AlertCircle,
  X,
  GitBranch,
  FileText,
  Layers,
  Pencil,
  Search,
  Settings2,
} from 'lucide-vue-next'
import { useSkills, clients, labels, titleOf } from './useSkills'
import { skills, type Source } from '../../services/skills'
import SourceManager from './SourceManager.vue'
import SkillEditor from './SkillEditor.vue'
import BaseModal from '../common/BaseModal.vue'
import './skills.css'

const { t } = useI18n()
const s = useSkills()
const tabs = [
  ['library', BookOpen],
  ['rules', ListChecks],
  ['sync', Monitor],
] as const
const main = computed(() => tabs.some(([id]) => id === s.screen))
const current = computed(() => s.active)
const modal = ref<'rules' | 'delete' | ''>('')
const deleting = ref<Source>()
function remove(source: Source) {
  deleting.value = source
  modal.value = 'delete'
}
function confirm() {
  if (modal.value === 'rules') void s.commit(() => skills.SaveInstructions(s.rules), 'rules')
  if (modal.value === 'delete' && deleting.value) void s.commit(() => skills.Remove(deleting.value!.id))
  modal.value = ''
}
const back = () =>
  s.go(s.screen === 'select' ? 'add' : ['update', 'manage'].includes(s.screen) ? 'sources' : 'library')
</script>

<template>
  <section class="cs-page skills-page" :aria-busy="s.busy">
    <button v-if="!main" class="sk-link" @click="back"><ArrowLeft :size="16" />{{ t('skills.back') }}</button>
    <header class="cs-page-head">
      <div>
        <h1 class="cs-page-title">{{ t(main ? 'skills.title' : 'skills.' + s.screen) }}</h1>
        <p class="cs-page-sub">{{ t('skills.' + s.screen + 'Hint') }}</p>
      </div>
      <div class="cs-page-actions">
        <template v-if="s.screen === 'library'">
          <button class="cs-btn" @click="s.go('sources')">
            <Settings2 :size="15" />{{ t('skills.sources')
            }}<b v-if="s.catalog.sources.some((x) => x.available)">•</b>
          </button>
          <button class="cs-btn" @click="s.add()"><Folder :size="16" />{{ t('skills.import') }}</button>
          <button class="cs-btn cs-btn--primary" @click="s.edit()">
            <Plus :size="16" />{{ t('skills.new') }}
          </button>
        </template>
        <button v-if="s.screen === 'sources'" class="cs-btn cs-btn--primary" @click="s.add()">
          <Plus :size="16" />{{ t('skills.add') }}
        </button>
        <button v-if="s.screen === 'sync'" class="cs-btn cs-btn--primary" @click="s.commit(skills.Sync)">
          <RefreshCw :size="15" />{{ t('skills.resync') }}
        </button>
        <button v-if="s.screen === 'rules'" class="cs-btn cs-btn--primary" @click="modal = 'rules'">
          {{ t('skills.review') }}
        </button>
      </div>
    </header>
    <nav v-if="main" class="cs-card sk-tabs">
      <button v-for="[id, icon] in tabs" :key="id" :class="{ chosen: s.screen === id }" @click="s.go(id)">
        <component :is="icon" :size="17" />{{ t('skills.' + id) }}
      </button>
    </nav>
    <div v-if="s.busy" role="status" class="sk-note">{{ t('skills.working') }}</div>
    <div v-if="s.error" role="alert" class="sk-note warn">
      <AlertCircle :size="17" />{{ s.error
      }}<button class="sk-link" :aria-label="t('skills.close')" @click="s.error = ''">
        <X :size="16" />
      </button>
    </div>
    <div v-if="s.screen === 'library'" class="sk-grid">
      <article class="cs-card sk-panel">
        <div class="sk-line">
          <h2>{{ t('skills.directory') }}</h2>
          <span class="cs-pill cs-pill--muted">{{ s.matches.length }}</span>
        </div>
        <div class="sk-filters">
          <label
            ><Search :size="16" /><input v-model="s.query" class="cs-input" :placeholder="t('skills.search')"
          /></label>
          <select class="cs-select" v-model="s.client">
            <option value="">{{ t('skills.allClients') }}</option>
            <option v-for="c in clients" :key="c" :value="c">{{ labels[c] }}</option>
          </select>
          <select class="cs-select" v-model="s.status">
            <option value="">{{ t('skills.allStates') }}</option>
            <option value="on">{{ t('skills.enabled') }}</option>
            <option value="off">{{ t('skills.disabled') }}</option>
          </select>
        </div>
        <div class="sk-row sk-heading">
          <span>{{ t('skills.purpose') }}</span
          ><span>{{ t('skills.source') }}</span
          ><span>Claude Code</span><span>Codex</span>
        </div>
        <div
          v-for="{ skill, src, key } in s.matches"
          :key="key"
          class="sk-row"
          :class="{ chosen: current?.key === key }"
        >
          <button class="sk-name" @click="s.selected = key">
            <GitBranch :size="18" /><span
              ><strong>{{ skill.title }}</strong
              ><small :title="skill.description">{{ skill.description }}</small></span
            >
          </button>
          <button class="sk-origin" @click="s.selected = key" :title="src.location">
            {{ src.kind === 'manual' ? t('skills.manual') : titleOf(src) }}
          </button>
          <label class="cs-switch" v-for="c in clients" :key="c"
            ><input
              type="checkbox"
              :aria-label="skill.name + ' ' + labels[c]"
              :checked="skill.clients[c]"
              :disabled="!skill.supported[c] || s.busy"
              @click.prevent="s.configure(src, skill, c)" /><span
          /></label>
        </div>
        <div v-if="!s.matches.length" class="sk-empty">
          <BookOpen :size="32" />
          <h2>{{ t(s.rows.length ? 'skills.noMatch' : 'skills.empty') }}</h2>
          <p>{{ t(s.rows.length ? 'skills.resetHint' : 'skills.emptyHint') }}</p>
          <button class="cs-btn cs-btn--primary" v-if="!s.rows.length" @click="s.add()">
            {{ t('skills.add') }}
          </button>
        </div>
        <div class="sk-foot">
          <span>{{ s.rows.length }} {{ t('skills.total') }}</span
          ><small
            >Claude Code · {{ s.rows.filter((r) => r.skill.clients.claude).length }}　Codex ·
            {{ s.rows.filter((r) => r.skill.clients.codex).length }}</small
          >
        </div>
      </article>
      <aside v-if="current" class="cs-card sk-panel">
        <div class="sk-line">
          <span class="sk-icon"><GitBranch :size="21" /></span>
          <div>
            <h2>{{ current.skill.title }}</h2>
            <small>{{ current.skill.plugin || current.skill.name }} {{ current.skill.version }}</small>
          </div>
        </div>
        <hr />
        <h3>{{ t('skills.when') }}</h3>
        <p>{{ current.skill.description }}</p>
        <hr />
        <h3>{{ t('skills.files') }}</h3>
        <button
          v-for="file in current.skill.files"
          :key="file"
          class="sk-link"
          @click="s.openFile(current.src, current.skill, file)"
        >
          <FileText :size="16" />{{ file }}
        </button>
        <hr />
        <div class="sk-line">
          {{ t('skills.follow')
          }}<label class="cs-switch"
            ><input
              type="checkbox"
              :checked="current.skill.follow"
              @click.prevent="s.configure(current.src, current.skill)" /><span
          /></label>
        </div>
        <p>{{ t('skills.followHint') }}</p>
        <div v-for="c in clients" :key="c" class="sk-line">
          {{ labels[c]
          }}<span
            class="cs-pill"
            :class="s.catalog.synced[c + '/' + current.skill.name] ? 'cs-pill--success' : 'cs-pill--muted'"
            >{{
              t(
                'skills.' +
                  (!current.skill.clients[c]
                    ? 'disabled'
                    : s.catalog.issues[c + '/' + current.skill.name] ||
                      (s.catalog.synced[c + '/' + current.skill.name] ? 'synced' : 'waiting')),
              )
            }}</span
          >
        </div>
        <div class="sk-foot">
          <button class="sk-link" @click="s.go('sync')">{{ t('skills.sync') }}</button>
          <button
            class="cs-btn"
            v-if="current.src.kind === 'manual'"
            @click="remove(current.src)"
          >
            {{ t('skills.remove') }}
          </button>
          <button
            v-if="current.src.kind === 'manual'"
            class="cs-btn cs-btn--primary"
            @click="s.edit(current.src, current.skill)"
          >
            <Pencil :size="14" />{{ t('skills.edit') }}
          </button>
          <button v-else class="cs-btn cs-btn--primary" @click="s.manage(current.src)">
            {{ t('skills.manage') }}
          </button>
        </div>
      </aside>
      <aside v-else class="cs-card sk-panel">
        <div class="sk-line">
          <span class="sk-icon"><Layers :size="20" /></span>
          <h2>{{ t('skills.getStarted') }}</h2>
        </div>
        <p>{{ t('skills.intro') }}</p>
        <hr />
        <button class="sk-link" @click="s.add()">GitHub →</button
        ><button class="sk-link" @click="s.add('local')">{{ t('skills.local') }} →</button
        ><button class="sk-link" @click="s.edit()">{{ t('skills.new') }} →</button>
      </aside>
    </div>
    <div v-else-if="s.screen === 'rules'" class="sk-grid">
      <article class="cs-card sk-panel">
        <h2>{{ t('skills.rules') }}</h2>
        <textarea
          class="cs-textarea sk-code"
          v-model="s.rules.text"
          rows="15"
          :placeholder="t('skills.rulesExample')"
        />
        <p>{{ t('skills.managedBlock') }}</p>
      </article>
      <aside class="cs-card sk-panel">
        <h2>{{ t('skills.paths') }}</h2>
        <template v-for="c in clients" :key="c"
          ><div class="sk-line">
            {{ labels[c]
            }}<label class="cs-switch"><input type="checkbox" v-model="s.rules.clients[c]" /><span /></label>
          </div>
          <code>{{ c === 'claude' ? '~/.claude/CLAUDE.md' : '~/.codex/AGENTS.md' }}</code>
          <hr
        /></template>
        <h3>{{ t('skills.insert') }}</h3>
        <button
          v-for="{ skill, key } in s.rows"
          :key="key"
          class="sk-link"
          @click="s.rules.text += '\n' + t('skills.reference', { name: skill.name })"
        >
          {{ skill.name }} <Plus :size="15" />
        </button>
        <p class="sk-note">{{ t('skills.rulesNote') }}</p>
      </aside>
    </div>
    <div v-else-if="s.screen === 'sync'" class="sk-grid">
      <article class="cs-card sk-panel">
        <h2>{{ t('skills.sync') }}</h2>
        <div v-for="c in clients" :key="c" class="sk-tile">
          <h3>{{ labels[c] }}</h3>
          <hr />
          <div class="sk-line">
            <code>~/.{{ c }}/skills/</code
            ><span
              >{{ Object.keys(s.catalog.synced).filter((k) => k.startsWith(c + '/')).length }}
              {{ t('skills.total') }}</span
            >
          </div>
          <div class="sk-line">
            <code>{{ c === 'claude' ? '~/.claude/CLAUDE.md' : '~/.codex/AGENTS.md' }}</code
            >{{ t(s.catalog.instructions.clients[c] ? 'skills.enabled' : 'skills.disabled') }}
          </div>
        </div>
        <p v-for="(issue, key) in s.catalog.issues" :key="key" class="sk-note warn">
          {{ key }} · {{ t('skills.' + issue) }}
        </p>
        <p class="sk-note">{{ t('skills.syncHint') }}</p>
      </article>
      <aside class="cs-card sk-panel">
        <h2>{{ t('skills.distribution') }}</h2>
        <div v-for="{ skill, key } in s.rows" :key="key" class="sk-line">
          <strong>{{ skill.name }}</strong
          ><small>{{
            clients
              .filter((c) => s.catalog.synced[c + '/' + skill.name] === skill.digest)
              .map((c) => labels[c])
              .join(', ') || '—'
          }}</small>
        </div>
      </aside>
    </div>
    <SkillEditor v-else-if="s.screen === 'editor'" :s="s" />
    <SourceManager
      v-else
      :s="s"
      @remove="remove"
    />
    <BaseModal :open="!!s.viewFile" :title="s.viewFile" width="wide" @close="s.viewFile = ''">
      <pre class="sk-raw">{{ s.content }}</pre>
    </BaseModal>
    <BaseModal
      :open="!!modal"
      :title="t(modal === 'delete' ? 'skills.remove' : 'skills.review')"
      @close="modal = ''"
    >
      <p v-if="modal === 'delete'">{{ t('skills.removeHint', { name: deleting?.location }) }}</p>
      <template v-else
        ><p>{{ t('skills.managedBlock') }}</p>
        <p v-for="c in clients" :key="c">
          {{ labels[c] }} · {{ t(s.rules.clients[c] ? 'skills.enabled' : 'skills.disabled') }}
        </p>
        <pre class="sk-raw">{{ s.rules.text }}</pre>
      </template>
      <template #footer
        ><button class="cs-btn" @click="modal = ''">{{ t('skills.cancel') }}</button
        ><button
          class="cs-btn"
          :class="modal === 'delete' ? 'cs-btn--danger' : 'cs-btn--primary'"
          @click="confirm"
        >
          {{ t('skills.confirm') }}
        </button></template
      >
    </BaseModal>
  </section>
</template>
