import { ref } from 'vue'
import {
  saveRouteProfile,
  setActiveModelMappingScheme,
  type RouteProfile,
} from '../../services/routing'
import { saveActiveProviderAPIKey } from '../../services/providers'
import { activeSchemeOf } from '../../utils/modelMapping'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import type { TranslateFn } from '../../types/i18n'
import { useQuickSwitch } from '../../composables/useQuickSwitch'
import { activeProviderAPIKey, providerAPIKeyTail } from './providerAPIKeys'
import { entryKey, type DirectoryEntry } from './directoryEntry'
import type { ProviderProfilesStore } from './useProviderProfiles'

// 即时生效的切换：默认供应商、映射方案、API key。
// applyMappingProfile 由外壳注入：它还要同步高级配置的草稿，不属于这里。
export const useProviderSwitching = (
  t: TranslateFn,
  store: ProviderProfilesStore,
  applyMappingProfile: (saved: RouteProfile) => void,
) => {
  const { profiles, isDefault } = store
  const switchingKey = ref('')
  const switchingMappingKey = ref('')
  const { notifyProfileChanged } = useQuickSwitch()

  const setDefault = async (entry: DirectoryEntry) => {
    const profile = profiles[entry.platform]
    if (!profile || isDefault(entry)) return
    const previous = profile.defaultProviderId ?? null
    profile.defaultProviderId = entry.provider.id
    try {
      const saved = await saveRouteProfile(profile)
      profiles[entry.platform] = saved
      showToast(t('providersPage.messages.applied', { name: entry.provider.name }), 'success', { tag: t('common.toast.applied') })
    } catch (error) {
      profile.defaultProviderId = previous
      showToast(getErrorMessage(error, t('providersPage.messages.saveFailed')), 'error')
    }
  }

  const setActiveMappingScheme = async (entry: DirectoryEntry, name: string) => {
    const profile = profiles[entry.platform]
    if (!profile || entry.provider.archived || switchingKey.value || switchingMappingKey.value) return false
    const currentName = activeSchemeOf(entry.provider)?.name ?? ''
    if (currentName === name) return true

    switchingMappingKey.value = entryKey(entry)
    try {
      const saved = await setActiveModelMappingScheme(entry.platform, entry.provider.id, name)
      applyMappingProfile(saved)
      showToast(name ? t('modelMapping.activated', { name }) : t('modelMapping.deactivated'))
      notifyProfileChanged()
      return true
    } catch (error) {
      showToast(getErrorMessage(error, t('modelMapping.switchFailedHint')), 'error')
      return false
    } finally {
      switchingMappingKey.value = ''
    }
  }

  const setActiveAPIKey = async (entry: DirectoryEntry, keyID: string) => {
    const profile = profiles[entry.platform]
    if (!profile || switchingKey.value || switchingMappingKey.value) return false
    const currentID = activeProviderAPIKey(entry.provider)?.id ?? ''
    if (currentID === keyID) return true

    switchingKey.value = entryKey(entry)
    try {
      const saved = await saveActiveProviderAPIKey(entry.platform, entry.provider.id, keyID)
      profiles[entry.platform] = saved
      const provider = saved.providers.find((item) => item.id === entry.provider.id)
      const selected = provider ? activeProviderAPIKey(provider) : null
      const label = selected?.note?.trim() ||
        t('providersPage.keys.tail', { tail: providerAPIKeyTail(selected) })
      showToast(t('providersPage.messages.keyApplied', { name: label }), 'success', { tag: t('common.toast.applied') })
      notifyProfileChanged()
      return true
    } catch (error) {
      showToast(getErrorMessage(error, t('providersPage.messages.keyApplyFailed')), 'error')
      return false
    } finally {
      switchingKey.value = ''
    }
  }

  return {
    switchingKey,
    switchingMappingKey,
    setDefault,
    setActiveMappingScheme,
    setActiveAPIKey,
  }
}
