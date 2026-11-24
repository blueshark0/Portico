<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from 'lucide-vue-next'
import type { ToolInfo } from '../../services/mcp'

// 工具视图：按上游或下游视角浏览工具目录与单个工具的详情。
const props = defineProps<{
  tools: ToolInfo[]
  perspective: 'upstream' | 'downstream'
  keyword: string
  source: string
  selected: ToolInfo | null
}>()
const emit = defineEmits<{
  (event: 'navigate', query: Record<string, string>): void
  (event: 'update:keyword', value: string): void
  (event: 'update:source', value: string): void
  (event: 'update:selected', value: ToolInfo | null): void
}>()

const { t } = useI18n()

// 筛选条件与选中项由页面持有：切到别的视图再回来时要保留，这里只通过 v-model 回写。
const toolKeyword = computed({
  get: () => props.keyword,
  set: (value: string) => emit('update:keyword', value),
})
const toolSource = computed({
  get: () => props.source,
  set: (value: string) => emit('update:source', value),
})
const selectedTool = computed({
  get: () => props.selected,
  set: (value: ToolInfo | null) => emit('update:selected', value),
})

const go = (query: Record<string, string>) => emit('navigate', query)

const toolSources = computed(() => [...new Set(props.tools.map((tool) => tool.serverName))])

const filteredTools = computed(() => {
  const query = toolKeyword.value.trim().toLowerCase()
  return props.tools.filter((tool) => {
    if (toolSource.value && tool.serverName !== toolSource.value) return false
    if (!query) return true
    return `${tool.publicName} ${tool.upstreamName} ${tool.description}`.toLowerCase().includes(query)
  })
})

const visibleTool = computed(
  () => selectedTool.value ?? filteredTools.value[0] ?? null,
)

const formatSchema = (raw: string) => {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}
</script>

<template>
  <div class="cs-page-head">
    <div>
      <h1 class="cs-page-title">{{ t('mcpDiag.tools.title') }}</h1>
      <p class="cs-page-sub">{{ t('mcpDiag.tools.subtitle') }}</p>
    </div>
    <div class="cs-page-actions">
      <div class="cs-seg">
        <button type="button" :class="{ active: perspective === 'upstream' }" @click="go({ view: 'tools', perspective: 'upstream' })">
          {{ t('mcpDiag.tools.upstream') }}
        </button>
        <button type="button" :class="{ active: perspective === 'downstream' }" @click="go({ view: 'tools', perspective: 'downstream' })">
          {{ t('mcpDiag.tools.downstream') }}
        </button>
      </div>
      <button type="button" class="cs-btn" @click="go({})">{{ t('mcpDiag.tools.backToGateway') }}</button>
    </div>
  </div>

  <div class="cs-filterbar">
    <span class="diag-tool-search-wrap">
      <Search :size="13" :stroke-width="2" class="diag-tool-search-icon" />
      <input v-model="toolKeyword" class="diag-tool-search" :placeholder="t('mcpDiag.tools.searchPlaceholder')" />
    </span>
    <select v-model="toolSource" class="cs-select diag-tool-source">
      <option value="">{{ t('mcpDiag.tools.allSources') }}</option>
      <option v-for="source in toolSources" :key="source" :value="source">{{ source }}</option>
    </select>
    <span class="cs-filter-count">{{ t('mcpDiag.tools.count', { count: filteredTools.length }) }}</span>
  </div>

  <div class="diag-tools-grid">
    <div class="cs-card cs-card-pad diag-tools-list">
      <h2 class="cs-card-title">
        {{ perspective === 'upstream' ? t('mcpDiag.tools.upstreamList', { count: filteredTools.length }) : t('mcpDiag.tools.downstreamList', { count: filteredTools.length }) }}
      </h2>
      <div v-if="filteredTools.length === 0" class="cs-empty">{{ t('mcpDiag.tools.empty') }}</div>
      <button
        v-for="tool in filteredTools"
        :key="tool.publicName"
        type="button"
        class="diag-tool-item"
        :class="{ selected: visibleTool?.publicName === tool.publicName }"
        @click="selectedTool = tool"
      >
        <span class="cs-mono diag-tool-item-name">
          {{ perspective === 'upstream' ? tool.upstreamName : tool.publicName }}
        </span>
        <span class="diag-tool-item-desc">{{ tool.description || tool.serverName }}</span>
        <span v-if="visibleTool?.publicName === tool.publicName" class="cs-pill cs-pill--brand">
          {{ t('mcpDiag.tools.selected') }}
        </span>
      </button>
    </div>

    <div v-if="visibleTool" class="cs-card cs-card-pad diag-tool-detail">
      <div class="diag-tool-detail-head">
        <div>
          <h2 class="diag-tool-name cs-mono">
            {{ perspective === 'upstream' ? visibleTool.upstreamName : visibleTool.publicName }}
          </h2>
          <p class="cs-section-sub">{{ visibleTool.description || t('mcpDiag.tools.noDescription') }}</p>
        </div>
        <span class="cs-pill cs-pill--success">{{ t('mcpDiag.tools.available') }}</span>
      </div>
      <hr class="cs-divider" />
      <h3 class="diag-tool-section">{{ t('mcpDiag.tools.infoTitle') }}</h3>
      <dl class="diag-kv diag-kv--2col">
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.tools.kv.upstreamName') }}</dt><dd class="cs-mono">{{ visibleTool.upstreamName }}</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.tools.kv.publicName') }}</dt><dd class="cs-mono">{{ visibleTool.publicName }}</dd></div>
        <div class="diag-kv-row"><dt>{{ t('mcpDiag.tools.kv.server') }}</dt><dd class="cs-mono">{{ visibleTool.serverName }}</dd></div>
        <div class="diag-kv-row">
          <dt>{{ t('mcpDiag.tools.kv.rw') }}</dt>
          <dd>{{ visibleTool.readOnly ? t('mcpDiag.tools.kv.readOnly') : t('mcpDiag.tools.kv.writable') }}{{ visibleTool.destructive ? ` · ${t('mcpDiag.tools.kv.destructive')}` : '' }}</dd>
        </div>
      </dl>
      <hr class="cs-divider" />
      <h3 class="diag-tool-section">{{ t('mcpDiag.tools.schemaTitle') }}</h3>
      <pre class="cs-code-box diag-schema">{{ formatSchema(visibleTool.inputSchema) || t('mcpDiag.tools.noSchema') }}</pre>
    </div>
    <div v-else class="cs-card cs-card-pad">
      <div class="cs-empty">{{ t('mcpDiag.tools.empty') }}</div>
    </div>
  </div>
</template>

<style scoped src="./diagnostics-shared.css"></style>
<style scoped>
.diag-kv--2col .diag-kv-row {
  grid-template-columns: 140px minmax(0, 1fr);
}

.diag-tool-search-wrap {
  flex: 1;
  position: relative;
  display: flex;
  align-items: center;
}

.diag-tool-search-icon {
  position: absolute;
  left: 0;
  color: var(--cs-text-secondary);
  pointer-events: none;
}

.diag-tool-search {
  width: 100%;
  border: none;
  background: transparent;
  outline: none;
  font-size: 11px;
  color: var(--cs-text);
  font-family: inherit;
  padding-left: 20px;
}

.diag-tool-search::placeholder {
  color: var(--cs-text-secondary);
}

.diag-tool-source {
  width: auto;
  min-width: 150px;
  min-height: 32px;
  border-color: transparent;
  background-color: transparent;
}

.diag-tools-grid {
  display: grid;
  grid-template-columns: minmax(260px, 330px) minmax(0, 1fr);
  gap: 18px;
  align-items: start;
}

.diag-tools-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 70vh;
  overflow-y: auto;
}

.diag-tool-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 9px 11px;
  border: 1px solid var(--cs-border);
  border-radius: 8px;
  background: var(--cs-surface);
  font-family: inherit;
  text-align: left;
  cursor: pointer;
  position: relative;
}

.diag-tool-item.selected {
  background: var(--cs-brand-tint);
  border-color: var(--cs-brand-tint-border);
}

.diag-tool-item-name {
  font-size: 11px;
  font-weight: 500;
  color: var(--cs-text);
  word-break: break-all;
}

.diag-tool-item.selected .diag-tool-item-name {
  color: var(--cs-brand);
}

.diag-tool-item-desc {
  font-size: 10px;
  color: var(--cs-text-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.diag-tool-item .cs-pill {
  position: absolute;
  top: 8px;
  right: 8px;
}

.diag-tool-detail {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.diag-tool-detail-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.diag-tool-name {
  margin: 0;
  font-size: 16px;
  font-weight: 500;
  color: var(--cs-text);
  word-break: break-all;
}

.diag-tool-section {
  margin: 6px 0 0;
  font-size: 13px;
  font-weight: 700;
  color: var(--cs-text);
}

.diag-schema {
  max-height: 300px;
  margin: 0;
}

/* 必须排在上面的 .diag-tools-grid 基础规则之后，窄屏下的单列才不会被它覆盖。 */
@media (max-width: 1100px) {
  .diag-tools-grid {
    grid-template-columns: 1fr;
  }
}
</style>
