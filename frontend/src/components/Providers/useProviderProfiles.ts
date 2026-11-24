import { computed, reactive, ref } from 'vue'
import { providerTabIds, providerTabs, type ProviderTab } from '../../constants/platforms'
import { fetchRouteProfile, saveRouteProfile, type RouteProfile } from '../../services/routing'
import type { ProviderRecord } from '../../services/providers'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import type { TranslateFn } from '../../types/i18n'
import { entryKey, type DirectoryEntry, type ProviderDirectoryView } from './directoryEntry'

// 供应商目录的数据源：持有三个平台的 profile、筛选与选中状态，负责加载与落库。
// 其余子 composable 只依赖这里的返回值，彼此之间不互相引用。
export const useProviderProfiles = (t: TranslateFn, view: ProviderDirectoryView) => {
  const profiles = reactive<Record<ProviderTab, RouteProfile | null>>({
    claude: null,
    codex: null,
    gemini: null,
  })
  const loading = ref(false)
  const filter = ref<'all' | ProviderTab>('all')
  const selectedKey = ref('')

  const entries = computed<DirectoryEntry[]>(() => {
    const list: DirectoryEntry[] = []
    for (const tab of providerTabs) {
      const profile = profiles[tab.id]
      for (const provider of profile?.providers ?? []) {
        list.push({ platform: tab.id, platformLabel: tab.label, provider })
      }
    }
    return list
  })

  const activeEntries = computed(() => entries.value.filter((e) => !e.provider.archived))
  const archivedEntries = computed(() => entries.value.filter((e) => e.provider.archived))
  const viewEntries = computed(() => (view === 'archived' ? archivedEntries.value : activeEntries.value))

  const filteredEntries = computed(() => {
    if (filter.value === 'all') return viewEntries.value
    return viewEntries.value.filter((e) => e.platform === filter.value)
  })

  const findEntry = (key: string): DirectoryEntry | null => {
    return entries.value.find((e) => entryKey(e) === key) ?? null
  }

  const selectedEntry = computed(() => {
    const selected = filteredEntries.value.find((entry) => entryKey(entry) === selectedKey.value)
    return selected ?? filteredEntries.value[0] ?? null
  })

  const isDefault = (entry: DirectoryEntry) =>
    profiles[entry.platform]?.defaultProviderId === entry.provider.id

  const loadAll = async () => {
    loading.value = true
    try {
      await Promise.all(
        providerTabIds.map(async (tab) => {
          profiles[tab] = await fetchRouteProfile(tab)
        }),
      )
    } catch (error) {
      showToast(getErrorMessage(error, t('providersPage.messages.loadFailed')), 'error')
    } finally {
      loading.value = false
    }
  }

  // 单平台落库：position 统一重排，保持与旧实现一致。
  const persistPlatform = async (platform: ProviderTab) => {
    const profile = profiles[platform]
    if (!profile) return
    profile.providers = profile.providers.map((p, index) => ({ ...p, position: index + 1 }))
    const saved = await saveRouteProfile(profile)
    profiles[platform] = saved
  }

  const withPlatformMutation = async (
    platform: ProviderTab,
    mutate: (providers: ProviderRecord[]) => boolean | void,
    failKey: string,
  ) => {
    const profile = profiles[platform]
    if (!profile) return false
    const snapshot = JSON.parse(JSON.stringify(profile.providers)) as ProviderRecord[]
    if (mutate(profile.providers) === false) return false
    try {
      await persistPlatform(platform)
      return true
    } catch (error) {
      profile.providers = snapshot
      showToast(getErrorMessage(error, t(failKey)), 'error')
      return false
    }
  }

  return {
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
    withPlatformMutation,
  }
}

export type ProviderProfilesStore = ReturnType<typeof useProviderProfiles>
