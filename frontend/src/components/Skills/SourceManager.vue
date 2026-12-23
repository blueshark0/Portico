<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Github,
  Folder,
  GitBranch,
  CheckCircle2,
  RefreshCw,
  Layers,
  Search,
  FileText,
  ChevronRight,
} from 'lucide-vue-next'
import { skills, type Source, type Skill } from '../../services/skills'
import { clients, labels, titleOf, type SkillsState, type Client } from './useSkills'

const { s } = defineProps<{ s: SkillsState }>()
defineEmits<{ remove: [Source] }>()
const { t } = useI18n()
const sources = computed(() => s.catalog.sources.filter((v) => v.kind !== 'manual'))
const selected = computed(() => sources.value.find((v) => v.id === s.sourceId) ?? sources.value[0])
const src = computed(() => (s.screen === 'manage' ? s.current : s.preview?.source))
const selectedCount = computed(() => Object.values(s.targets).filter((v) => v.claude || v.codex).length)
function toggleGroup(list: Skill[], c: Client, event: Event) {
  for (const v of list) if (v.supported[c]) s.targets[v.name][c] = (event.target as HTMLInputElement).checked
}
const checked = (list: Skill[], c: Client) => list.every((v) => !v.supported[c] || s.targets[v.name][c])
function toggleDaily(src: Source) {
  void s.commit(() => skills.Configure(src.id, {}, {}, !src.daily))
}
watch(
  () => [s.input.kind, s.input.location, s.input.subdir, s.input.branch, s.input.daily],
  () => {
    if (s.screen === 'add') s.preview = undefined
  },
  { flush: 'sync' },
)
</script>
<template>
  <div v-if="s.screen === 'sources'" class="sk-grid">
    <article class="cs-card sk-panel">
      <div class="sk-line">
        <h2>{{ t('skills.connected') }}</h2>
        <span class="cs-pill cs-pill--muted">{{ sources.length }}</span>
      </div>
      <button
        v-for="item in sources"
        :key="item.id"
        class="sk-tile selectable"
        :class="{ chosen: selected?.id === item.id }"
        @click="s.sourceId = item.id"
      >
        <div class="sk-line">
          <span class="sk-icon"><component :is="item.kind === 'github' ? Github : Folder" :size="19" /></span>
          <div>
            <strong>{{ titleOf(item) }}</strong
            ><small>{{ t('skills.' + item.kind) }} · {{ item.skills.length }} {{ t('skills.total') }}</small>
          </div>
          <span v-if="item.available || item.problem" class="cs-pill cs-pill--warning">{{
            t(item.problem ? 'skills.failed' : 'skills.available')
          }}</span
          ><ChevronRight v-else :size="17" />
        </div>
        <div class="sk-line">
          <code>{{ item.location }}</code
          ><small>{{ item.branch }} {{ item.revision.slice(0, 7) }}</small>
        </div>
      </button>
      <div v-if="!sources.length" class="sk-empty">
        <Folder :size="32" />
        <h2>{{ t('skills.noSources') }}</h2>
        <p>{{ t('skills.intro') }}</p>
      </div>
      <div class="sk-foot">
        <button class="cs-btn" @click="s.add('local')"><Folder :size="16" />{{ t('skills.local') }}</button
        ><button class="cs-btn" @click="s.add()"><Github :size="16" />{{ t('skills.github') }}</button>
      </div>
    </article>
    <aside v-if="selected" class="cs-card sk-panel">
      <div class="sk-line">
        <h2>{{ titleOf(selected) }}</h2>
        <span class="cs-pill cs-pill--brand">{{ t('skills.' + selected.kind) }}</span>
      </div>
      <p>{{ selected.remote || selected.location }}</p>
      <code v-if="selected.subdir">{{ selected.subdir }}</code>
      <div v-if="selected.branch" class="sk-line">
        <GitBranch :size="16" /><code>{{ selected.branch }}</code
        ><small>{{ selected.revision.slice(0, 7) }}</small>
      </div>
      <hr />
      <div class="sk-line">
        <h3>{{ t('skills.installed') }}</h3>
        <button class="sk-link" @click="s.manage(selected)">{{ t('skills.manage') }}</button>
      </div>
      <div v-for="sk in selected.skills" :key="sk.name" class="sk-line">
        <div>
          <strong>{{ sk.plugin || sk.name }}</strong
          ><small v-if="sk.plugin">{{ sk.name }}</small>
        </div>
        <span>{{ sk.version }}</span
        ><small>{{
          clients
            .filter((c) => sk.clients[c])
            .map((c) => labels[c])
            .join(', ') || '—'
        }}</small>
      </div>
      <hr />
      <div class="sk-line">
        {{ t('skills.daily')
        }}<label class="cs-switch"
          ><input type="checkbox" :checked="selected.daily" @click.prevent="toggleDaily(selected)" /><span
        /></label>
      </div>
      <small
        >{{ t('skills.checked') }} ·
        {{ selected.checked ? new Date(selected.checked * 1000).toLocaleString() : '—' }}</small
      >
      <p class="sk-note warn" v-if="selected.problem">{{ s.message(selected.problem) }}</p>
      <button
        class="sk-link"
        v-if="s.catalog.backups.includes(selected.id)"
        @click="s.update(selected, true)"
      >
        {{ t('skills.restore') }}
      </button>
      <div class="sk-foot">
        <button class="sk-link danger" @click="$emit('remove', selected)">{{ t('skills.remove') }}</button>
        <button class="cs-btn cs-btn--primary" @click="s.update(selected)">
          <RefreshCw :size="15" />{{ t('skills.check') }}
        </button>
      </div>
    </aside>
    <aside v-else class="cs-card sk-panel">
      <h2>{{ t('skills.scanTitle') }}</h2>
      <p>{{ t('skills.scanNote') }}</p>
      <p class="sk-note">{{ t('skills.localNote') }}</p>
    </aside>
  </div>
  <div v-else-if="s.screen === 'add'" class="sk-grid">
    <form class="cs-card sk-panel" @submit.prevent="s.preview ? s.selectPlugins() : s.scan()">
      <h2>{{ t('skills.sourceType') }}</h2>
      <div class="sk-types">
        <button
          type="button"
          v-for="kind in ['github', 'local']"
          :key="kind"
          class="sk-tile selectable"
          :class="{ chosen: s.input.kind === kind }"
          @click="s.add(kind)"
        >
          <div class="sk-line">
            <component :is="kind === 'github' ? Github : Folder" :size="20" /><strong>{{
              t('skills.' + kind)
            }}</strong
            ><CheckCircle2 v-if="s.input.kind === kind" :size="18" />
          </div>
          <small>{{ t('skills.' + kind + 'Hint') }}</small>
        </button>
      </div>
      <label
        >{{ t(s.input.kind === 'github' ? 'skills.address' : 'skills.path') }}
        <div class="sk-line">
          <input
            v-model.trim="s.input.location"
            class="cs-input"
            required
            :placeholder="s.input.kind === 'github' ? 'owner/repo' : '/path/to/repo'"
          />
          <button type="button" class="cs-btn" v-if="s.input.kind === 'local'" @click="s.pick()">
            <Folder :size="16" />{{ t('skills.browse') }}
          </button>
          <button type="button" class="cs-btn" v-else :disabled="!s.input.location" @click="s.scan()">
            <Search :size="15" />{{ t('skills.scan') }}
          </button>
        </div></label
      >
      <p>{{ t(s.input.kind === 'github' ? 'skills.auth' : 'skills.localNote') }}</p>
      <label v-if="s.input.kind === 'github'"
        >{{ t('skills.branch')
        }}<input class="cs-input" v-model.trim="s.input.branch" :placeholder="t('skills.defaultBranch')"
      /></label>
      <label
        >{{ t('skills.subdir')
        }}<input class="cs-input" v-model.trim="s.input.subdir" :placeholder="t('skills.root')"
      /></label>
      <label class="sk-line"
        ><input type="checkbox" v-model="s.input.daily" />{{ t('skills.dailyHint') }}</label
      >
      <div class="sk-foot">
        <button type="button" class="cs-btn" @click="s.go('sources')">{{ t('skills.cancel') }}</button>
        <button class="cs-btn cs-btn--primary" type="submit" :disabled="!s.input.location">
          {{ t(s.preview ? 'skills.select' : 'skills.scan') }}
        </button>
      </div>
    </form>
    <aside class="cs-card sk-panel">
      <template v-if="src">
        <div class="sk-line">
          <h2>{{ titleOf(src) }}</h2>
          <span class="cs-pill cs-pill--success">{{ t('skills.' + src.kind) }}</span>
        </div>
        <p>{{ src.remote || src.location }}</p>
        <hr />
        <div class="sk-line" v-if="src.branch">
          <GitBranch :size="17" /><code>{{ src.branch }}</code
          ><strong>{{ src.revision.slice(0, 7) }}</strong>
        </div>
        <div class="sk-line">
          {{ t('skills.found')
          }}<strong
            >{{ s.groups.filter(([, v]) => v[0].plugin).length }} {{ t('skills.plugins') }} ·
            {{ src.skills.length }} {{ t('skills.total') }}</strong
          >
        </div>
        <hr />
        <div v-for="m in src.markets" :key="m" class="sk-line">
          <CheckCircle2 :size="16" /><code>{{ m }}</code>
        </div>
        <p class="sk-note">
          {{ t(src.kind === 'clone' ? 'skills.cloneHint' : 'skills.scanNote') }}
        </p> </template
      ><template v-else
        ><h2>{{ t('skills.scanTitle') }}</h2>
        <p>{{ t('skills.scanNote') }}</p>
        <p class="sk-note">{{ t('skills.importNote') }}</p></template
      >
    </aside>
  </div>
  <div v-else-if="src" class="sk-grid">
    <article class="cs-card sk-panel">
      <h2>{{ titleOf(src) }}</h2>
      <code>{{ src.branch }} {{ src.revision.slice(0, 7) }}</code>
      <template v-if="s.screen === 'update'">
        <div class="sk-line">
          <h3>{{ t('skills.diff') }}</h3>
          <span class="cs-pill cs-pill--warning"
            >{{ s.current?.revision.slice(0, 7) }} → {{ src.revision.slice(0, 7) }}</span
          >
        </div>
        <pre
          class="sk-raw sk-diff"
        ><span v-for="(line,i) in (s.preview?.diff||t('skills.noContent')).split('\n')" :key="i" :class="{added:line.startsWith('+'),removed:line.startsWith('-')}">{{line}}{{'\n'}}</span></pre>
      </template>
      <p v-if="src.skills.some((v) => v.files.some((f) => f.startsWith('scripts/')))" class="sk-note warn">
        {{ t('skills.scriptNotice') }}
      </p>
      <div class="sk-group-head">
        <span>{{ t('skills.pluginsAndSkills') }}</span
        ><span>Claude Code</span><span>Codex</span>
      </div>
      <div v-for="[key, list] in s.groups" :key="key" class="sk-group">
        <div class="sk-group-head">
          <strong><Layers :size="16" /> {{ key }} {{ list[0].version }}</strong>
          <input
            v-for="c in clients"
            type="checkbox"
            :key="c"
            :aria-label="key + ' ' + labels[c]"
            :disabled="!list.some((v) => v.supported[c])"
            :checked="list.some((v) => v.supported[c]) && checked(list, c)"
            :indeterminate="!checked(list, c) && list.some((v) => s.targets[v.name][c])"
            @change="toggleGroup(list, c, $event)"
          />
        </div>
        <details v-for="v in list" :key="v.name">
          <summary>
            <FileText :size="15" /> {{ v.name }} · {{ v.files.length }} {{ t('skills.files') }}
          </summary>
          <p>{{ v.description }}</p>
          <code v-for="file in v.files" :key="file">{{ file }}</code>
        </details>
      </div>
    </article>
    <aside class="cs-card sk-panel">
      <h2>{{ t('skills.scope') }}</h2>
      <div class="sk-line" v-for="c in clients" :key="c">
        {{ labels[c]
        }}<strong>{{ Object.values(s.targets).filter((v) => v[c]).length }} {{ t('skills.total') }}</strong>
      </div>
      <hr />
      <p>{{ t('skills.importNote') }}</p>
      <p>{{ t('skills.conflictNote') }}</p>
      <p v-if="s.preview?.fastForward && s.screen === 'update'" class="sk-note warn">
        {{ t('skills.ff') }} {{ src.location }} · {{ src.branch }}
      </p>
      <p v-else class="sk-note">
        {{ t(s.restore && s.screen === 'update' ? 'skills.restoreHint' : 'skills.syncHint') }}
      </p>
      <div class="sk-foot">
        <button class="cs-btn" @click="s.go(s.screen === 'select' ? 'add' : 'sources')">
          {{ t('skills.cancel') }}
        </button>
        <button
          v-if="s.screen === 'manage'"
          class="cs-btn cs-btn--primary"
          @click="s.commit(() => skills.Configure(src!.id, s.targets, {}, src!.daily), 'sources')"
        >
          {{ t('skills.save') }}
        </button>
        <button
          v-else
          class="cs-btn cs-btn--primary"
          :disabled="s.screen === 'select' && !selectedCount"
          @click="s.apply()"
        >
          {{
            t(
              s.screen === 'select'
                ? 'skills.install'
                : s.restore
                  ? 'skills.restore'
                  : s.preview?.fastForward
                    ? 'skills.advance'
                    : 'skills.apply',
            )
          }}
        </button>
      </div>
    </aside>
  </div>
</template>
