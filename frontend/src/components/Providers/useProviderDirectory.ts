import { providerTabIds, type ProviderTab } from '../../constants/platforms'
import type { RouteProfile } from '../../services/routing'
import type { TranslateFn } from '../../types/i18n'
import { entryKey, type ProviderDirectoryView } from './directoryEntry'
import { providerToForm } from './providerForm'
import { useProviderAdvanced } from './useProviderAdvanced'
import { useProviderEditor } from './useProviderEditor'
import { useProviderLifecycle } from './useProviderLifecycle'
import { useProviderProfiles } from './useProviderProfiles'
import { useProviderSwitching } from './useProviderSwitching'

// 保留原有导入路径，兼容现有调用方。
export { entrySubtitle, formatArchivedAt, hostOf, modelOf } from './directoryEntry'
export type { DirectoryEntry, ProviderDirectoryView } from './directoryEntry'
export { emptyProviderForm, formToProviderPatch, providerToForm } from './providerForm'
export type { ProviderForm } from './providerForm'

// 目录页和各编辑器共享响应式状态，直接返回原引用。
export const useProviderDirectory = (t: TranslateFn, view: ProviderDirectoryView = 'active') => {
  const store = useProviderProfiles(t, view)
  const {
    profiles,
    loading,
    filter,
    selectedKey,
    filteredEntries,
    archivedEntries,
    selectedEntry,
    findEntry,
    isDefault,
    loadAll,
  } = store
  const {
    editorState,
    copyState,
    openCreate,
    openEdit,
    submitEditor,
    requestCopy,
    confirmCopy,
  } = useProviderEditor(t, store)
  const { advancedState, openAdvanced, submitAdvanced } = useProviderAdvanced(t, store)

  const applyMappingProfile = (saved: RouteProfile) => {
    const platform = saved.platform as ProviderTab
    if (!providerTabIds.includes(platform)) return
    profiles[platform] = saved

    // 高级配置会保存整个草稿。只同步映射字段，保留其他未保存的改动。
    const entry = findEntry(advancedState.entryKey)
    if (!advancedState.open || !entry || entry.platform !== platform) return
    const savedProvider = saved.providers.find((provider) => provider.id === entry.provider.id)
    if (!savedProvider) return
    const mappingForm = providerToForm(savedProvider)
    advancedState.draft.modelMapping = mappingForm.modelMapping
    advancedState.draft.modelMappingSchemes = mappingForm.modelMappingSchemes
    advancedState.draft.activeModelMappingScheme = mappingForm.activeModelMappingScheme
  }

  const {
    switchingKey,
    switchingMappingKey,
    setDefault,
    setActiveMappingScheme,
    setActiveAPIKey,
  } = useProviderSwitching(t, store, applyMappingProfile)
  const {
    deleteState,
    archiveState,
    restoringKey,
    requestDelete,
    confirmDelete,
    closeArchive,
    requestArchive,
    confirmArchive,
    restoreProvider,
  } = useProviderLifecycle(t, store)

  return {
    profiles,
    loading,
    filter,
    switchingKey,
    switchingMappingKey,
    editorState,
    advancedState,
    deleteState,
    copyState,
    archiveState,
    restoringKey,
    filteredEntries,
    archivedEntries,
    selectedEntry,
    selectedKey,
    entryKey,
    findEntry,
    isDefault,
    loadAll,
    applyMappingProfile,
    openCreate,
    openEdit,
    submitEditor,
    openAdvanced,
    submitAdvanced,
    setDefault,
    setActiveMappingScheme,
    setActiveAPIKey,
    requestDelete,
    confirmDelete,
    closeArchive,
    requestArchive,
    confirmArchive,
    restoreProvider,
    requestCopy,
    confirmCopy,
  }
}
