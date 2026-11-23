import { reactive, ref } from 'vue'
import { showToast } from '../../utils/toast'
import type { TranslateFn } from '../../types/i18n'
import { entryKey, type DirectoryEntry } from './directoryEntry'
import type { ProviderProfilesStore } from './useProviderProfiles'

// 删除、归档与恢复。
export const useProviderLifecycle = (t: TranslateFn, store: ProviderProfilesStore) => {
  const { findEntry, isDefault, withPlatformMutation } = store

  const deleteState = reactive({ open: false, entryKey: '', busy: false })
  const archiveState = reactive({ open: false, entryKey: '', busy: false })
  const restoringKey = ref('')

  const requestDelete = (entry: DirectoryEntry) => {
    deleteState.open = true
    deleteState.entryKey = entryKey(entry)
  }

  const confirmDelete = async () => {
    const entry = findEntry(deleteState.entryKey)
    if (!entry) return
    deleteState.busy = true
    try {
      const ok = await withPlatformMutation(
        entry.platform,
        (providers) => {
          const index = providers.findIndex((p) => p.id === entry.provider.id)
          if (index < 0) return false
          providers.splice(index, 1)
          return true
        },
        'providersPage.messages.deleteFailed',
      )
      if (ok) {
        deleteState.open = false
        showToast(t('providersPage.messages.deleted'))
      }
    } finally {
      deleteState.busy = false
    }
  }

  const closeArchive = () => {
    if (archiveState.busy) return
    archiveState.open = false
    archiveState.entryKey = ''
  }

  const requestArchive = (entry: DirectoryEntry) => {
    if (entry.provider.archived) return
    if (isDefault(entry)) {
      showToast(t('providersPage.messages.archiveBlockedBecauseDefault'), 'error')
      return
    }
    archiveState.open = true
    archiveState.entryKey = entryKey(entry)
    archiveState.busy = false
  }

  const confirmArchive = async () => {
    const entry = findEntry(archiveState.entryKey)
    if (!entry || entry.provider.archived) {
      archiveState.open = false
      archiveState.entryKey = ''
      return false
    }
    if (isDefault(entry)) {
      showToast(t('providersPage.messages.archiveBlockedBecauseDefault'), 'error')
      archiveState.open = false
      archiveState.entryKey = ''
      return false
    }
    if (archiveState.busy) return false
    archiveState.busy = true
    try {
      const ok = await withPlatformMutation(
        entry.platform,
        (providers) => {
          const target = providers.find((p) => p.id === entry.provider.id)
          if (!target) return false
          target.archived = true
          target.archivedAt = null
          return true
        },
        'providersPage.messages.saveFailed',
      )
      if (ok) {
        archiveState.open = false
        archiveState.entryKey = ''
        showToast(t('providersPage.messages.archived', { name: entry.provider.name }))
      }
      return ok
    } finally {
      archiveState.busy = false
    }
  }

  const restoreProvider = async (entry: DirectoryEntry) => {
    if (!entry.provider.archived || restoringKey.value) return false
    restoringKey.value = entryKey(entry)
    try {
      const ok = await withPlatformMutation(
        entry.platform,
        (providers) => {
          const target = providers.find((p) => p.id === entry.provider.id)
          if (!target) return false
          target.archived = false
          target.archivedAt = null
          return true
        },
        'providersPage.messages.saveFailed',
      )
      if (ok) {
        showToast(t('providersPage.messages.restored', { name: entry.provider.name }))
      }
      return ok
    } finally {
      restoringKey.value = ''
    }
  }

  return {
    deleteState,
    archiveState,
    restoringKey,
    requestDelete,
    confirmDelete,
    closeArchive,
    requestArchive,
    confirmArchive,
    restoreProvider,
  }
}
