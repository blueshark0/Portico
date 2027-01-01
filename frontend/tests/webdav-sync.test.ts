import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import WebDavSyncSection from '../src/components/General/WebDavSyncSection.vue'
import zh from '../src/locales/zh.json'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  fetchSyncSettings: vi.fn(),
  saveSyncSettings: vi.fn(),
  listSnapshots: vi.fn(),
  previewSync: vi.fn(),
  confirmSync: vi.fn(),
  testConnection: vi.fn(),
  syncTime: (value: string) => value,
}))
const ui = vi.hoisted(() => ({
  showToast: vi.fn(),
  setTheme: vi.fn(),
  getCurrentTheme: vi.fn(),
  setupI18n: vi.fn(),
  i18n: { global: { locale: { value: 'zh' } } },
}))
vi.mock('../src/services/configSync', () => api)
vi.mock('../src/utils/ThemeManager', () => ui)
vi.mock('../src/utils/i18n', () => ui)
vi.mock('../src/utils/toast', () => ui)

const settings = {
  endpoint: 'https://example.test',
  username: 'user',
  appPassword: 'app',
  remotePath: '/Portico',
  syncPassphrase: 'saved',
}
const latest = {
  id: 'new', exists: true, deviceName: 'Laptop', appVersion: '2', schemaVersion: 3, updatedAt: '2027-01-01',
}
const old = { ...latest, id: 'old', deviceName: 'Desktop', updatedAt: '2026-12-01' }
const preview = {
  token: 'review',
  remote: old,
  conflict: true,
  workspace: true,
  pluginConflicts: [],
  commands: ['docs · stdio · npx'],
  changes: [
    { group: 'codex', before: 1, after: 2, added: ['Beta'], changed: ['Alpha'] },
    { group: 'plugins', before: 1, after: 0, removed: ['Example'] },
    { group: 'gateway', before: 0, after: 1, added: ['codex'] },
  ],
}
let section: VueWrapper
const mountSection = async () => {
  section = mount(WebDavSyncSection, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { teleport: true },
    },
  })
  await flushPromises()
}
const button = (label: string) => {
  const el = section.findAll('button').find(button => button.text() === label)
  if (!el) throw new Error('No button ' + label)
  return el
}
const click = async (label: string) => {
  await button(label).trigger('click')
  await flushPromises()
}
const checkboxes = () => section.findAll<HTMLInputElement>('input[type="checkbox"]')

beforeEach(() => {
  vi.resetAllMocks()
  api.fetchSyncSettings.mockResolvedValue(settings)
  api.listSnapshots.mockResolvedValue([latest, old])
  api.previewSync.mockResolvedValue(preview)
  api.confirmSync.mockResolvedValue({ ui: { theme: 'dark', locale: 'en' }, version: latest, warnings: [] })
  ui.getCurrentTheme.mockReturnValue('light')
})
afterEach(() => section?.unmount())

describe('WebDAV 工作配置', () => {
  it('手动触发上传并逐次确认冲突，取消预览没有副作用', async () => {
    await mountSection()
    expect(api.listSnapshots).not.toHaveBeenCalled()
    expect(api.previewSync).not.toHaveBeenCalled()
    await click('预览上传')
    expect(section.text()).toContain('Beta')
    expect(section.text()).toContain('Alpha')
    expect(section.text()).toContain('Example')
    expect(button('上传新版本').attributes('disabled')).toBeDefined()
    await checkboxes()[0].setValue(true)
    await click('取消')
    expect(api.confirmSync).not.toHaveBeenCalled()
    await click('预览上传')
    expect(checkboxes()[0].element.checked).toBe(false)
    await checkboxes()[0].setValue(true)
    await click('上传新版本')
    expect(api.confirmSync).toHaveBeenCalledExactlyOnceWith({
      request: { action: 'upload', version: '', passphrase: '', ui: { theme: 'light', locale: 'zh' } },
      token: 'review', acceptConflict: true, restorePlugins: false, restoreClients: false,
    })
    expect(ui.setTheme).not.toHaveBeenCalled()
  })

  it('按选中历史版本预览，临时口令不保存，插件和客户端分别选择', async () => {
    await mountSection()
    await click('查看云端版本')
    expect(api.listSnapshots).toHaveBeenCalledWith(false)
    await section.findAll('.version button')[1].trigger('click')
    expect(section.get('[role="dialog"]').text()).toContain(old.updatedAt)
    const pass = section.get('[role="dialog"] input')
    await pass.setValue('temporary')
    api.previewSync.mockRejectedValueOnce(new Error('sync_passphrase'))
    await click('预览恢复')
    expect(section.get('[role="alert"]').text()).toContain('口令错误')
    expect(api.confirmSync).not.toHaveBeenCalled()
    await click('预览恢复')
    expect(api.previewSync).toHaveBeenCalledWith(expect.objectContaining({ action: 'restore', version: 'old', passphrase: 'temporary' }))
    expect(checkboxes().map(c => c.element.checked)).toEqual([false, false, false])
    expect(section.get('[role="dialog"]').text()).toContain('npx')
    await checkboxes()[0].setValue(true)
    await checkboxes()[2].setValue(true)
    await click('备份并恢复')
    expect(api.confirmSync).toHaveBeenCalledWith(expect.objectContaining({
      request: api.previewSync.mock.calls[1][0], restorePlugins: true, restoreClients: false,
    }))
    expect(api.saveSyncSettings).not.toHaveBeenCalled()
    expect(ui.setTheme).toHaveBeenCalledWith('dark')
    expect(ui.setupI18n).toHaveBeenCalledWith('en')
    expect(section.emitted('restored')).toHaveLength(1)
  })

  it('没有 WebDAV 连接也能从本机备份恢复，旧格式不显示插件或客户端选项', async () => {
    api.fetchSyncSettings.mockResolvedValue({ ...settings, endpoint: '', syncPassphrase: '' })
    api.previewSync.mockResolvedValue({ ...preview, workspace: false, conflict: false, changes: preview.changes.slice(0, 1) })
    await mountSection()
    expect(button('恢复云端最新版').attributes('disabled')).toBeDefined()
    await click('本机备份')
    expect(api.listSnapshots).toHaveBeenCalledExactlyOnceWith(true)
    await section.get('.version button').trigger('click')
    await section.get('[role="dialog"] input').setValue('local')
    await click('预览恢复')
    expect(section.text()).toContain('旧版快照')
    expect(checkboxes()).toHaveLength(0)
    await click('备份并恢复')
    expect(api.confirmSync.mock.calls[0][0].request).toMatchObject({ action: 'rollback', version: 'new' })
  })

  it('同名冲突阻止写入插件，预览失效不应用界面设置', async () => {
    api.previewSync.mockResolvedValue({ ...preview, pluginConflicts: ['codex / writer'] })
    api.confirmSync.mockRejectedValue(new Error('sync_stale'))
    await mountSection()
    await click('恢复云端最新版')
    await click('预览恢复')
    expect(checkboxes()[0].element.disabled).toBe(true)
    expect(section.text()).toContain('codex / writer')
    await checkboxes()[2].setValue(true)
    await click('备份并恢复')
    expect(ui.showToast).toHaveBeenCalledWith(zh.settingsPage.syncErrors.sync_stale, 'error')
    expect(ui.setTheme).not.toHaveBeenCalled()
    expect(section.emitted('restored')).toBeUndefined()
    expect(section.find('[role="dialog"]').exists()).toBe(false)
  })

  it('中英文同步提示一一对应', () => {
    const keys = (object: object): string[] => Object.entries(object).flatMap(([key, value]) =>
      typeof value === 'object' ? keys(value).map(k => key + '.' + k) : [key],
    )
    expect(keys(zh.settingsPage).sort()).toEqual(keys(en.settingsPage).sort())
    expect(keys(zh.components.general.sync).sort()).toEqual(keys(en.components.general.sync).sort())
  })

  it('跳过不可用的接入并保留其他恢复选项', async () => {
    api.previewSync.mockResolvedValue({
      ...preview, conflict: false, clientIssues: ['relay/claude', 'gateway/codex'],
      changes: preview.changes.slice(0, 2),
    })
    await mountSection()
    await click('恢复云端最新版')
    await click('预览恢复')
    const dialog = section.get('[role="dialog"]').text()
    expect(dialog).toContain('本次将跳过')
    expect(dialog).toContain('中继接入 · Claude Code')
    expect(dialog).toContain('MCP 网关接入 · Codex')
    expect(checkboxes()).toHaveLength(1)
    await click('备份并恢复')
    expect(api.confirmSync).toHaveBeenCalledWith(expect.objectContaining({ restoreClients: false }))
  })
})
