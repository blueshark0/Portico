import { reactive } from 'vue'
import { showToast } from '../../utils/toast'
import type { TranslateFn } from '../../types/i18n'
import { entryKey, type DirectoryEntry } from './directoryEntry'
import { emptyProviderForm, formToProviderPatch, providerToForm } from './providerForm'
import type { ProviderProfilesStore } from './useProviderProfiles'

// 高级配置：在草稿上编辑，保存时整体写回。
export const useProviderAdvanced = (t: TranslateFn, store: ProviderProfilesStore) => {
  const { findEntry, withPlatformMutation } = store

  const advancedState = reactive({
    open: false,
    entryKey: '',
    tab: 'connection' as 'connection' | 'body',
    draft: emptyProviderForm(),
    saving: false,
  })

  const openAdvanced = (entry: DirectoryEntry, tab: 'connection' | 'body' = 'connection') => {
    advancedState.open = true
    advancedState.entryKey = entryKey(entry)
    advancedState.tab = tab
    advancedState.draft = providerToForm(entry.provider)
  }

  const submitAdvanced = async () => {
    const entry = findEntry(advancedState.entryKey)
    if (!entry) return
    advancedState.saving = true
    const patch = formToProviderPatch(advancedState.draft)
    try {
      const ok = await withPlatformMutation(
        entry.platform,
        (providers) => {
          const index = providers.findIndex((p) => p.id === entry.provider.id)
          if (index < 0) return false
          providers.splice(index, 1, { ...providers[index], ...patch })
          return true
        },
        'providersPage.messages.saveFailed',
      )
      if (ok) {
        advancedState.open = false
        showToast(t('providersPage.messages.saved'), 'success', { tag: t('common.toast.saved') })
      }
    } finally {
      advancedState.saving = false
    }
  }

  return { advancedState, openAdvanced, submitAdvanced }
}
