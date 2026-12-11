import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive, ref } from 'vue'
import type { ProviderRecord, RouteProfile } from '../src/services/routing'

const routing = vi.hoisted(() => ({
  fetchAppPreferences: vi.fn(),
  saveAppPreferences: vi.fn(),
  fetchRouteProfile: vi.fn(),
  saveRouteProfile: vi.fn(),
}))
vi.mock('../src/services/routing', () => routing)
vi.mock('../src/utils/toast', () => ({ showToast: vi.fn() }))

import { useProviderEditor } from '../src/components/Providers/useProviderEditor'
import type { ProviderProfilesStore } from '../src/components/Providers/useProviderProfiles'
import { saveAppSettings } from '../src/services/appSettings'

const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value))

const alpha: ProviderRecord = {
  id: 'p-alpha',
  name: 'Alpha',
  apiUrl: 'https://alpha.example.com',
  apiKey: 'sk-alpha',
  officialSite: '',
  tint: '',
  accent: '',
  position: 1,
} as ProviderRecord

// 只保留编辑器用到的部分：落库时记录被提交的供应商列表。
const fakeStore = () => {
  const profiles = reactive<Record<string, RouteProfile | null>>({
    claude: { platform: 'claude', defaultProviderId: 'p-alpha', providers: [clone(alpha)] } as RouteProfile,
    codex: null,
    gemini: null,
  })
  const submitted: ProviderRecord[][] = []
  const store = {
    profiles,
    filter: ref('all'),
    findEntry: () => null,
    withPlatformMutation: vi.fn(async (platform: string, mutate: (providers: ProviderRecord[]) => boolean | void) => {
      const providers = clone(profiles[platform]!.providers)
      if (mutate(providers) === false) return false
      submitted.push(providers)
      return true
    }),
  } as unknown as ProviderProfilesStore
  return { store, submitted }
}

const t = ((key: string) => key) as never

beforeEach(() => {
  vi.clearAllMocks()
})

describe('provider identity in the editor', () => {
  // 名称只是展示属性：编辑时可以改名，提交的仍是原标识。
  it('submits a renamed provider under its existing id', async () => {
    const { store, submitted } = fakeStore()
    const editor = useProviderEditor(t, store)
    editor.openEdit({ platform: 'claude', platformLabel: 'Claude Code', provider: clone(alpha) })
    editor.editorState.form.name = '  Alpha Renamed  '
    await editor.submitEditor()

    expect(submitted).toHaveLength(1)
    expect(submitted[0]).toHaveLength(1)
    expect(submitted[0][0]).toMatchObject({ id: 'p-alpha', name: 'Alpha Renamed' })
  })

  // 标识只由后端分配：新建时提交空标识，删除后同名重建也不会复用旧标识。
  it('creates providers with an empty id for the backend to assign', async () => {
    const { store, submitted } = fakeStore()
    const editor = useProviderEditor(t, store)
    editor.openCreate('claude')
    editor.editorState.form.name = 'Beta'
    editor.editorState.form.apiUrl = 'https://beta.example.com'
    await editor.submitEditor()

    expect(submitted).toHaveLength(1)
    expect(submitted[0][0]).toMatchObject({ id: '', name: 'Beta' })
    expect(submitted[0][1]).toMatchObject({ id: 'p-alpha', name: 'Alpha' })
  })

  it('still rejects a rename that collides with another provider name', async () => {
    const { store, submitted } = fakeStore()
    store.profiles.claude!.providers.push({ ...clone(alpha), id: 'p-beta', name: 'Beta', position: 2 })
    const editor = useProviderEditor(t, store)
    editor.openEdit({ platform: 'claude', platformLabel: 'Claude Code', provider: clone(alpha) })
    editor.editorState.form.name = ' beta '
    await editor.submitEditor()

    expect(submitted).toHaveLength(0)
    expect(editor.editorState.errors.name).toBe('providersPage.form.errors.duplicateName')
  })
})

describe('official site in the editor', () => {
  const editAlpha = () => {
    const { store, submitted } = fakeStore()
    const editor = useProviderEditor(t, store)
    editor.openEdit({ platform: 'claude', platformLabel: 'Claude Code', provider: clone(alpha) })
    return { editor, submitted }
  }

  // 没写协议时按 https:// 补全后保存。
  it('saves a scheme-less official site with https://', async () => {
    const { editor, submitted } = editAlpha()
    editor.editorState.form.officialSite = '  console.anthropic.com  '
    await editor.submitEditor()

    expect(editor.editorState.errors.officialSite).toBe('')
    expect(submitted[0][0].officialSite).toBe('https://console.anthropic.com')
  })

  it('rejects an official site that is not an http(s) address', async () => {
    for (const value of ['console anthropic.com', 'ftp://example.com', 'javascript:alert(1)']) {
      const { editor, submitted } = editAlpha()
      editor.editorState.form.officialSite = value
      await editor.submitEditor()

      expect(editor.editorState.errors.officialSite).toBe('providersPage.form.errors.invalidUrl')
      expect(submitted).toHaveLength(0)
    }
  })

  it('keeps an empty official site empty', async () => {
    const { editor, submitted } = editAlpha()
    editor.editorState.form.officialSite = '   '
    await editor.submitEditor()

    expect(editor.editorState.errors.officialSite).toBe('')
    expect(submitted[0][0].officialSite).toBe('')
  })
})

describe('app settings', () => {
  // 默认供应商属于路由配置、按标识修改；保存偏好不能再按名称反查并改写它。
  it('saves preferences without reading or writing route profiles', async () => {
    const preferences = { show_heatmap: false, show_home_title: true, proxy_enabled: true, proxy_url: 'http://127.0.0.1:7890' }
    routing.saveAppPreferences.mockResolvedValue(preferences)
    routing.fetchAppPreferences.mockResolvedValue(preferences)

    const saved = await saveAppSettings(preferences)

    expect(routing.saveAppPreferences).toHaveBeenCalledWith(preferences)
    expect(routing.fetchRouteProfile).not.toHaveBeenCalled()
    expect(routing.saveRouteProfile).not.toHaveBeenCalled()
    expect(saved).toEqual(preferences)
  })
})
