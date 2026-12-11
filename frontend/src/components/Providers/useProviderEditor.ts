import { reactive } from 'vue'
import { providerTabs, type ProviderTab } from '../../constants/platforms'
import type { ProviderRecord } from '../../services/providers'
import type { ProviderID } from '../../services/routing'
import { isWebUrl, normalizeWebUrl } from '../../utils/externalUrl'
import { showToast } from '../../utils/toast'
import type { TranslateFn } from '../../types/i18n'
import { entryKey, type DirectoryEntry } from './directoryEntry'
import { emptyProviderForm, formToProviderPatch, providerToForm } from './providerForm'
import type { ProviderProfilesStore } from './useProviderProfiles'

const emptyProviderErrors = () => ({ name: '', apiUrl: '', officialSite: '', proxyUrl: '', apiKeys: '' })

const PROXY_PREFIXES = ['http://', 'https://', 'socks5://', 'socks5h://']

// 新建、编辑与跨平台复制。复制只是预填表单后以创建模式打开编辑器，所以归在这里。
export const useProviderEditor = (t: TranslateFn, store: ProviderProfilesStore) => {
  const { profiles, filter, findEntry, withPlatformMutation } = store

  const editorState = reactive({
    open: false,
    editing: false,
    platform: 'claude' as ProviderTab,
    providerId: '' as ProviderID,
    form: emptyProviderForm(),
    errors: emptyProviderErrors(),
    saving: false,
  })

  const copyState = reactive({ open: false, entryKey: '' })

  const openCreate = (platform?: ProviderTab) => {
    editorState.open = true
    editorState.editing = false
    editorState.platform = platform ?? (filter.value === 'all' ? 'claude' : filter.value)
    editorState.providerId = ''
    editorState.form = emptyProviderForm()
    editorState.errors = emptyProviderErrors()
  }

  const openEdit = (entry: DirectoryEntry) => {
    editorState.open = true
    editorState.editing = true
    editorState.platform = entry.platform
    editorState.providerId = entry.provider.id
    editorState.form = providerToForm(entry.provider)
    editorState.errors = emptyProviderErrors()
  }

  const validateForm = (): boolean => {
    const form = editorState.form
    const name = form.name.trim()
    editorState.errors.name = ''
    editorState.errors.apiUrl = ''
    editorState.errors.officialSite = ''
    editorState.errors.proxyUrl = ''
    editorState.errors.apiKeys = ''

    let ok = true
    if (!name) {
      editorState.errors.name = t('providersPage.form.errors.nameRequired')
      ok = false
    } else {
      const dup = (profiles[editorState.platform]?.providers ?? []).some(
        (p) =>
          p.name.trim().toLowerCase() === name.toLowerCase() &&
          (!editorState.editing || p.id !== editorState.providerId),
      )
      if (dup) {
        editorState.errors.name = t('providersPage.form.errors.duplicateName')
        ok = false
      }
    }

    try {
      const parsed = new URL(form.apiUrl.trim())
      if (!/^https?:/.test(parsed.protocol)) throw new Error('protocol')
    } catch {
      editorState.errors.apiUrl = t('providersPage.form.errors.invalidUrl')
      ok = false
    }

    // 官网可选；按保存时的补全规则（缺协议补 https://）校验。
    const officialSite = normalizeWebUrl(form.officialSite)
    if (officialSite && !isWebUrl(officialSite)) {
      editorState.errors.officialSite = t('providersPage.form.errors.invalidUrl')
      ok = false
    }

    if (form.apiKeys.some((key) => !key.value.trim() && key.note?.trim())) {
      editorState.errors.apiKeys = t('providersPage.form.errors.keyRequired')
      ok = false
    }

    if (form.proxyMode === 'custom') {
      const proxyUrl = form.proxyUrl.trim()
      if (!proxyUrl) {
        editorState.errors.proxyUrl = t('providersPage.form.errors.proxyUrlRequired')
        ok = false
      } else if (!PROXY_PREFIXES.some((p) => proxyUrl.startsWith(p))) {
        editorState.errors.proxyUrl = t('providersPage.form.errors.invalidProxyUrl')
        ok = false
      }
    }
    return ok
  }

  const submitEditor = async () => {
    if (!validateForm()) return
    editorState.saving = true
    const platform = editorState.platform
    const patch = formToProviderPatch(editorState.form)
    try {
      const ok = await withPlatformMutation(
        platform,
        (providers) => {
          if (editorState.editing) {
            const index = providers.findIndex((p) => p.id === editorState.providerId)
            if (index < 0) return false
            // 名称只是展示属性，可以修改：会话绑定、默认供应商与历史用量都只认标识。
            providers.splice(index, 1, { ...providers[index], ...patch, name: editorState.form.name.trim() })
            return true
          }
          // 标识由后端在保存时分配（UUID，永不复用）；前端不生成标识，
          // 否则删除后重建会复用旧标识，让旧会话绑定与历史用量串到新供应商上。
          providers.unshift({
            id: '',
            name: editorState.form.name.trim(),
            tint: '',
            accent: '',
            position: 0,
            archived: false,
            ...patch,
          } as ProviderRecord)
          return true
        },
        'providersPage.messages.saveFailed',
      )
      if (ok) {
        editorState.open = false
        showToast(t('providersPage.messages.savedWithKeys', { count: patch.apiKeys.length }), 'success', {
          tag: t('common.toast.saved'),
        })
      }
    } finally {
      editorState.saving = false
    }
  }

  // ---- 跨 CLI 快速复制 ----

  const requestCopy = (entry: DirectoryEntry) => {
    copyState.open = true
    copyState.entryKey = entryKey(entry)
  }

  // 生成目标平台草稿：预填编辑器（创建模式），名称冲突时追加后缀；
  // 请求体改写仅 claude 平台支持，复制到其他平台时清空。
  const confirmCopy = (targetPlatform: ProviderTab) => {
    const source = findEntry(copyState.entryKey)
    if (!source) return
    const form = providerToForm(source.provider)
    const siblings = profiles[targetPlatform]?.providers ?? []
    let name = form.name.trim()
    if (siblings.some((p) => p.name.trim().toLowerCase() === name.toLowerCase())) {
      name = `${name} (${providerTabs.find((tab) => tab.id === targetPlatform)?.label})`
    }
    form.name = name
    if (targetPlatform !== 'claude') {
      form.requestBodyReplacements = []
    }
    copyState.open = false
    editorState.open = true
    editorState.editing = false
    editorState.platform = targetPlatform
    editorState.providerId = ''
    editorState.form = form
    editorState.errors = emptyProviderErrors()
  }

  return {
    editorState,
    copyState,
    openCreate,
    openEdit,
    submitEditor,
    requestCopy,
    confirmCopy,
  }
}
