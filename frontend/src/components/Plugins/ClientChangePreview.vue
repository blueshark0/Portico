<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, GitPullRequest, Info } from 'lucide-vue-next'
import { label, type Catalog, type Client, type Clients } from '../../services/plugins'

const props = defineProps<{
  instructions: boolean
  changed: Client[]
  files: Record<Client, string>
  sections: Catalog['sections']
  text: string
  gateway: Clients
  emptyReason: string
}>()
defineEmits<{ back: []; commit: [] }>()
const { t } = useI18n()
const tr = (key: string) => t('plugins.' + key)
const summary = computed(() =>
  props.instructions
    ? [
        ['writeScope', 'selectedClients'],
        ['projectScope', 'allProjects'],
        ['personalInstructions', 'keepText'],
        ['starts', 'newSessions'],
      ]
    : [
        ['changeScope', 'changedClients'],
        ['otherMcp', 'unchanged'],
        ['skillsAndRules', 'keepFiles'],
        ['verification', 'restartClient'],
      ],
)

// 两端原文相同才合并展示，差异区保留前后各一行上下文。
const diffs = computed(() => {
  if (!props.instructions || !props.changed.length) return []
  const before = (c: Client) => props.sections?.[c] ?? ''
  const shared =
    props.changed.length > 1 && props.changed.every((c) => before(c) === before(props.changed[0]))
  return (shared ? props.changed.slice(0, 1) : props.changed).map((c) => {
    const oldLines = before(c) ? before(c).split('\n') : []
    const newLines = props.text.split('\n')
    const limit = Math.min(oldLines.length, newLines.length)
    let start = 0
    let end = 0
    while (start < limit && oldLines[start] === newLines[start]) start++
    while (end < limit - start && oldLines.at(-end - 1) === newLines.at(-end - 1)) end++
    return {
      title: shared ? tr('sameContent') : label[c],
      previous: start ? oldLines[start - 1] : undefined,
      removed: oldLines.slice(start, oldLines.length - end),
      added: newLines.slice(start, newLines.length - end),
      next: end ? oldLines[oldLines.length - end] : undefined,
    }
  })
})
</script>

<template>
  <div class="pg-columns review">
    <section class="cs-card pg-stack pg-box">
      <h2 class="cs-section-title">{{ tr(instructions ? 'instructionFiles' : 'gatewayAccess') }}</h2>
      <p v-if="!changed.length" class="pg-hint" role="status">{{ tr(emptyReason) }}</p>
      <div v-else class="pg-stack files">
        <article v-for="c in changed" :key="c">
          <h3>{{ label[c] }}</h3>
          <template v-if="instructions">
            <p>{{ files[c] }}</p>
            <p class="muted">{{ tr('managedChanges') }}</p>
          </template>
          <template v-else>
            <p :class="gateway[c] ? 'enable' : 'disable'">
              {{ tr(gateway[c] ? 'gatewayAdd' : 'gatewayRemove') }}
            </p>
            <p class="muted">{{ files[c] }}</p>
          </template>
        </article>
      </div>
      <template v-for="diff in diffs" :key="diff.title">
        <div class="pg-row">
          <h3 class="cs-card-title">{{ tr('managedDiff') }}</h3>
          <span class="muted">{{ diff.title }}</span>
        </div>
        <div class="diff">
          <p v-if="diff.previous !== undefined">{{ diff.previous }}</p>
          <p v-for="(line, i) in diff.removed" :key="'-' + i" class="removed">− {{ line }}</p>
          <p v-for="(line, i) in diff.added" :key="'+' + i" class="added">+ {{ line }}</p>
          <p v-if="diff.next !== undefined">{{ diff.next }}</p>
        </div>
      </template>
      <p v-if="instructions && changed.length" class="muted">{{ tr('rulesAfterWrite') }}</p>
      <div v-if="!instructions && changed.length" class="pg-hint pg-row">
        <Info :size="16" />
        <div>
          <strong>{{ tr('verifyAfterRestart') }}</strong>
          <p>{{ tr('verifyGateway') }}</p>
        </div>
      </div>
    </section>

    <aside class="cs-card pg-stack pg-box">
      <h2 class="cs-section-title">{{ tr('summary') }}</h2>
      <div class="pg-row">
        <span class="icon"><GitPullRequest :size="20" /></span>
        <div>
          <h3 class="cs-section-title">{{ tr(instructions ? 'instructions' : 'gatewayAccess') }}</h3>
          <span class="cs-mono muted">{{ instructions ? 'Markdown' : 'Portico MCP' }}</span>
        </div>
      </div>
      <dl>
        <div v-for="[term, value] in summary" :key="term" class="pg-between">
          <dt>{{ tr(term) }}</dt>
          <dd>{{ tr(value) }}</dd>
        </div>
      </dl>
      <template v-if="instructions">
        <h3 class="cs-card-title">{{ tr('verifyRules') }}</h3>
        <p class="muted">{{ tr('checkRules') }}</p>
      </template>
      <p class="pg-row muted note">
        <Info :size="16" />{{ tr(instructions ? 'onlySelected' : 'proxyUnchanged') }}
      </p>
      <div class="pg-actions">
        <button class="cs-btn" @click="$emit('back')">{{ tr('backEdit') }}</button>
        <button class="cs-btn cs-btn--primary" :disabled="!changed.length" @click="$emit('commit')">
          <Check :size="16" />{{ tr('write') }}
        </button>
      </div>
    </aside>
  </div>
</template>

<style scoped>
.review {
  gap: 20px;
}
.pg-box {
  padding: 24px;
  gap: 26px;
}
.muted,
dt,
.diff {
  color: var(--cs-info-text);
}
.muted,
.pg-hint {
  font-size: 13px;
  line-height: 1.8;
}
.files {
  gap: 14px;
}
article,
.diff {
  background: var(--cs-field);
  border-radius: 10px;
}
article {
  padding: 20px 22px;
}
article h3 {
  margin-bottom: 16px;
  font-size: 17px;
}
article p + p {
  margin-top: 10px;
}
.enable,
.disable {
  white-space: pre-wrap;
}
.enable,
.added {
  color: var(--cs-success);
}
.disable {
  color: var(--cs-warning);
}
.diff {
  border: 1px solid var(--cs-border);
  overflow: auto;
  max-height: 44vh;
  padding-block: 6px;
}
.diff p {
  padding: 10px 18px;
  white-space: pre-wrap;
  font: 13px/1.6 var(--cs-font-mono);
}
.added {
  background: var(--cs-success-tint);
}
.removed {
  background: var(--cs-danger-tint);
  color: var(--cs-danger);
}
.pg-hint.pg-row {
  align-items: flex-start;
  margin-top: auto;
}
.pg-hint strong {
  color: var(--cs-text);
}
.icon {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  background: var(--cs-brand-tint);
  border-radius: 10px;
}
svg {
  flex-shrink: 0;
}
.icon,
.note svg,
.pg-hint svg {
  color: var(--cs-brand);
}
.pg-hint svg {
  margin-top: 3px;
}
dl {
  border-top: 1px solid var(--cs-border);
}
dl > div {
  padding-block: 17px;
  border-bottom: 1px solid var(--cs-border);
}
dd {
  font-weight: 500;
  margin-left: auto;
}
.note {
  margin-top: auto;
}
.pg-actions {
  margin-top: 0;
  flex-wrap: wrap;
}
.pg-actions .cs-btn--primary {
  min-width: 146px;
}
@media (max-width: 1150px) {
  .pg-box {
    padding: 16px;
    gap: 18px;
  }
  .pg-actions {
    gap: 8px;
  }
  .pg-actions .cs-btn {
    min-width: 0;
    padding-inline: 9px;
    font-size: 13px;
  }
}
</style>
