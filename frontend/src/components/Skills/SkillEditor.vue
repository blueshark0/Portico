<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileText } from 'lucide-vue-next'
import { skills } from '../../services/skills'
import { clients, labels, type SkillsState } from './useSkills'
import Preview from './Preview.vue'
import BaseModal from '../common/BaseModal.vue'
const { s } = defineProps<{ s: SkillsState }>()
const { t } = useI18n()
const tab = ref<'body' | 'template'>('body')
const confirm = ref(false)
const preview = ref(false)
function save() {
  confirm.value = false
  void s.commit(() => skills.SaveDraft(s.draft), 'library')
}
function review() {
  if (!s.draft.name.trim() || !s.draft.description.trim() || !s.draft.body.trim()) {
    tab.value = 'body'
    s.error = t('skills.invalid_skill')
    return
  }
  confirm.value = true
}
</script>
<template>
  <div class="sk-grid editor">
    <aside class="cs-card sk-panel">
      <h2>{{ t('skills.files') }}</h2>
      <button
        v-for="key in ['body', 'template'] as const"
        :key="key"
        class="sk-file"
        :class="{ chosen: tab === key }"
        @click="tab = key"
      >
        <FileText :size="16" />{{ key === 'body' ? 'SKILL.md' : 'template.md' }}
      </button>
      <hr />
      <h3>{{ t('skills.clients') }}</h3>
      <div v-for="c in clients" :key="c" class="sk-line">
        {{ labels[c]
        }}<label class="cs-switch"><input type="checkbox" v-model="s.draft.clients[c]" /><span /></label>
      </div>
      <hr />
      <div class="sk-line">
        {{ t('skills.follow')
        }}<label class="cs-switch"><input type="checkbox" v-model="s.draft.follow" /><span /></label>
      </div>
      <small>{{ t('skills.followHint') }}</small>
    </aside>
    <article class="cs-card sk-panel">
      <div class="sk-line">
        <h2>{{ tab === 'body' ? 'SKILL.md' : 'template.md' }}</h2>
        <button
          class="cs-btn"
          style="margin-left: auto"
          :disabled="!s.draft.body && !s.draft.template"
          @click="preview = true"
        >
          {{ t('skills.live') }}</button
        ><button class="cs-btn cs-btn--primary" style="margin-left: 0" @click="review">
          {{ t('skills.review') }}
        </button>
      </div>
      <hr />
      <template v-if="tab === 'body'">
        <div class="sk-types">
          <label
            >{{ t('skills.titleField')
            }}<input class="cs-input" v-model.trim="s.draft.title" :placeholder="t('skills.prTitle')"
          /></label>
          <label
            >{{ t('skills.identifier')
            }}<input class="cs-input" v-model.trim="s.draft.name" maxlength="64" placeholder="create-pr"
          /></label>
        </div>
        <label
          >{{ t('skills.when')
          }}<textarea
            v-model="s.draft.description"
            rows="2"
            class="cs-textarea"
            :placeholder="t('skills.whenExample')"
          />
        </label>
        <label
          >{{ t('skills.steps')
          }}<textarea
            v-model="s.draft.body"
            rows="11"
            class="cs-textarea sk-code"
            :placeholder="t('skills.stepsExample')"
          />
        </label>
        <button class="sk-link" @click="tab = 'template'">{{ t('skills.template') }} →</button>
        <button
          v-if="!s.draft.id && !s.draft.body"
          class="sk-link"
          @click="
            Object.assign(s.draft, {
              name: 'create-pr',
              title: t('skills.prTitle'),
              description: t('skills.whenExample'),
              body: t('skills.stepsExample'),
              template: t('skills.templateExample'),
            })
          "
        >
          {{ t('skills.example') }}
        </button>
      </template>
      <template v-else>
        <p>{{ t('skills.templateHint') }}</p>
        <div class="sk-types">
          <label>Markdown<textarea class="cs-textarea sk-code" v-model="s.draft.template" rows="19" /></label>
          <div class="sk-markdown">
            <small>{{ t('skills.live') }}</small>
            <template v-for="(ln, i) in s.draft.template.split('\n')" :key="i"
              ><h3 v-if="/^#{1,6} /.test(ln)">{{ ln.replace(/^#+ /, '') }}</h3>
              <p v-else>{{ ln }}</p></template
            >
          </div>
        </div>
      </template>
    </article>
  </div>
  <Preview v-if="preview" :draft="s.draft" @close="preview = false" />
  <BaseModal :open="confirm" :title="t('skills.review')" width="wide" @close="confirm = false">
    <h3>{{ s.draft.title || s.draft.name }}</h3>
    <p>{{ s.draft.description }}</p>
    <pre class="sk-raw">{{ s.draft.body }}</pre>
    <pre v-if="s.draft.template" class="sk-raw">{{ s.draft.template }}</pre>
    <p v-for="c in clients" :key="c">
      {{ labels[c] }} ·
      {{ s.draft.clients[c] ? '~/.' + c + '/skills/' + s.draft.name : t('skills.disabled') }}
    </p>
    <p>{{ t('skills.conflictNote') }}</p>
    <template #footer
      ><button class="cs-btn" @click="save">{{ t('skills.cancel') }}</button
      ><button
        class="cs-btn cs-btn--primary"
        @click="save"
      >
        {{ t('skills.save') }}
      </button></template
    >
  </BaseModal>
</template>
