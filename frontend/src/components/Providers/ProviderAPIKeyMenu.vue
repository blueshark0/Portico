<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown } from 'lucide-vue-next'
import type { ProviderRecord } from '../../services/routing'
import { activeProviderAPIKey, providerAPIKeys, providerAPIKeyTail } from './providerAPIKeys'

const props = withDefaults(defineProps<{
  provider: ProviderRecord
  busy?: boolean
  disabled?: boolean
  variant?: 'field' | 'inline'
}>(), {
  busy: false,
  disabled: false,
  variant: 'field',
})

const emit = defineEmits<{
  (event: 'select', keyID: string): void
  (event: 'manage'): void
}>()

const { t } = useI18n()
const open = ref(false)
const trigger = ref<HTMLElement | null>(null)
const menuStyle = ref<Record<string, string>>({})
const keys = computed(() => providerAPIKeys(props.provider))
const active = computed(() => activeProviderAPIKey(props.provider))
const activeLabel = computed(() => {
  if (!active.value) return '—'
  return active.value.note?.trim() ||
    t('providersPage.keys.tail', { tail: providerAPIKeyTail(active.value) })
})
const labelFor = (keyID: string) => {
  const key = keys.value.find((item) => item.id === keyID)
  if (!key) return ''
  return key.note?.trim() || t('providersPage.keys.tail', { tail: providerAPIKeyTail(key) })
}

const close = () => {
  open.value = false
}

const onKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Escape') close()
}

const toggle = () => {
  if (props.disabled || props.busy) return
  if (open.value) {
    close()
    return
  }
  const rect = trigger.value?.getBoundingClientRect()
  if (!rect) return
  const width = Math.min(props.variant === 'inline' ? 292 : 358, window.innerWidth - 16)
  const height = Math.min(360, 92 + keys.value.length * 48)
  const openUpward = window.innerHeight - rect.bottom < height + 12 && rect.top > height + 12
  menuStyle.value = {
    width: `${width}px`,
    top: `${Math.max(8, openUpward ? rect.top - height - 6 : rect.bottom + 6)}px`,
    left: `${Math.max(8, Math.min(window.innerWidth - width - 8, rect.right - width))}px`,
  }
  open.value = true
}

const choose = (keyID: string) => {
  if (props.busy) return
  close()
  if (keyID !== active.value?.id) emit('select', keyID)
}

onMounted(() => {
  window.addEventListener('click', close)
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', close)
  window.addEventListener('scroll', close, true)
})

onBeforeUnmount(() => {
  window.removeEventListener('click', close)
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', close)
  window.removeEventListener('scroll', close, true)
})
</script>

<template>
  <span class="api-key-menu" :class="`api-key-menu--${variant}`" @click.stop>
    <button
      ref="trigger"
      type="button"
      class="api-key-trigger"
      :class="{ 'api-key-trigger--busy': busy }"
      :disabled="disabled || busy"
      :aria-expanded="open"
      :aria-label="t('providersPage.keys.switch')"
      @click="toggle"
    >
      <span v-if="variant === 'inline'" class="api-key-trigger-label">Key</span>
      <span class="api-key-trigger-value">{{ activeLabel }}</span>
      <span v-if="variant === 'field' && active" class="cs-pill cs-pill--success api-key-current-pill">
        {{ t('providersPage.keys.current') }}
      </span>
      <ChevronDown v-if="keys.length > 1" :size="variant === 'inline' ? 12 : 14" :stroke-width="2" />
    </button>

    <Teleport to="body">
      <div v-if="open" class="cs-menu api-key-popover" :style="menuStyle" @click.stop>
        <div class="api-key-popover-head">
          <strong>{{ t('providersPage.keys.switch') }}</strong>
          <span>{{ provider.name }}</span>
        </div>
        <div class="api-key-options">
          <button
            v-for="key in keys"
            :key="key.id"
            type="button"
            class="api-key-option"
            :class="{ active: key.id === active?.id }"
            :disabled="busy"
            @click="choose(key.id)"
          >
            <span class="api-key-option-copy">
              <strong>{{ labelFor(key.id) }}</strong>
              <small v-if="key.note?.trim()" class="cs-mono">
                {{ t('providersPage.keys.tail', { tail: providerAPIKeyTail(key) }) }}
              </small>
            </span>
            <span v-if="key.id === active?.id" class="cs-pill cs-pill--success">
              {{ t('providersPage.keys.current') }}
            </span>
          </button>
        </div>
        <hr class="cs-divider" />
        <div class="api-key-popover-foot">
          <button type="button" @click="close(); emit('manage')">{{ t('providersPage.keys.manage') }}</button>
          <span>{{ t('providersPage.keys.immediateHint') }}</span>
        </div>
      </div>
    </Teleport>
  </span>
</template>

<style scoped>
.api-key-menu {
  display: block;
  min-width: 0;
}

.api-key-trigger {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  min-width: 0;
  min-height: 37px;
  padding: 7px 10px;
  border: 1px solid var(--cs-border);
  border-radius: var(--cs-r-field);
  background: var(--cs-surface);
  color: var(--cs-text);
  font-family: inherit;
  text-align: left;
  cursor: pointer;
}

.api-key-trigger:hover:not(:disabled) {
  border-color: var(--cs-brand-tint-border);
}

.api-key-trigger:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.api-key-menu--inline .api-key-trigger {
  min-height: 39px;
  padding: 0;
  border: 0;
  border-left: 1px solid var(--cs-border);
  border-radius: 0;
  background: transparent;
  color: var(--cs-brand);
}

.api-key-trigger-label {
  padding-left: 10px;
  color: var(--cs-text-secondary);
  font-size: 11px;
}

.api-key-trigger-value {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  font-weight: 500;
}

.api-key-menu--inline .api-key-trigger-value {
  flex: 0 1 auto;
}

.api-key-menu--inline .api-key-trigger > svg {
  flex-shrink: 0;
}

.api-key-current-pill {
  flex-shrink: 0;
  font-size: 10px;
}

.api-key-popover {
  position: fixed;
  right: auto;
  bottom: auto;
  z-index: 2000;
  padding: 10px 6px 6px;
  overflow: hidden;
}

.api-key-popover-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 8px 9px;
  font-size: 12px;
  color: var(--cs-text);
}

.api-key-popover-head span {
  overflow: hidden;
  color: var(--cs-text-secondary);
  font-size: 10px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.api-key-options {
  max-height: 240px;
  overflow-y: auto;
}

.api-key-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  min-height: 44px;
  padding: 5px 9px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--cs-text);
  font-family: inherit;
  text-align: left;
  cursor: pointer;
}

.api-key-option:hover,
.api-key-option.active {
  background: var(--cs-brand-tint);
}

.api-key-option-copy {
  display: flex;
  flex: 1;
  min-width: 0;
  flex-direction: column;
  gap: 3px;
}

.api-key-option-copy strong {
  overflow: hidden;
  font-size: 12px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.api-key-option-copy small {
  color: var(--cs-text-secondary);
  font-size: 10px;
}

.api-key-option .cs-pill {
  flex-shrink: 0;
  font-size: 10px;
}

.api-key-popover-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 3px 7px 0;
}

.api-key-popover-foot button {
  padding: 5px 0;
  border: 0;
  background: transparent;
  color: var(--cs-brand);
  font-family: inherit;
  font-size: 11px;
  cursor: pointer;
}

.api-key-popover-foot span {
  color: var(--cs-text-secondary);
  font-size: 10px;
  text-align: right;
}
</style>
