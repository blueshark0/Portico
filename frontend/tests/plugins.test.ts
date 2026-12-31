import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { it, describe, expect, vi, beforeEach } from 'vitest'
import { openExternal } from '../src/utils/openExternal'
import Index from '../src/components/Plugins/Index.vue'
import { Catalog, Plugin, Resource, Clients, Input, Preview, OAuthClient, ServerSettings, ServerOverride, SettingEntry } from '../src/services/plugins'
import zh from '../src/locales/zh.json'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  List: vi.fn(),
  Rename: vi.fn(),
  SetArchived: vi.fn(),
  Switch: vi.fn(),
  SwitchPlugins: vi.fn(),
  ConfirmScope: vi.fn(),
  Retry: vi.fn(),
  Remove: vi.fn(),
  ScanLocalSkills: vi.fn(),
  RegisterLocalSkills: vi.fn(),
  ReviewRemoval: vi.fn(),
  Preview: vi.fn(),
  ResolveServers: vi.fn(),
  Apply: vi.fn(),
  Save: vi.fn(),
  ServerSettings: vi.fn(),
  SaveSettings: vi.fn(),
  TestSettings: vi.fn(),
  Convert: vi.fn(),
  CheckDraft: vi.fn(),
  Authorize: vi.fn(),
  DetectPreviewOAuth: vi.fn(),
  SetPreviewOAuthClient: vi.fn(),
  SaveOAuthClient: vi.fn(),
  AuthorizePreview: vi.fn(),
  AuthorizeSaved: vi.fn(),
  AuthorizationState: vi.fn(),
  CancelAuthorization: vi.fn(),
}))
vi.mock('../bindings/portico/internal/interfaces/wails/pluginsfacade', () => api)
const ui = vi.hoisted(() => ({ push: vi.fn(), toast: vi.fn(), listServers: vi.fn(), statuses: vi.fn() }))
const useRoute = vi.hoisted(() => vi.fn(() => ({ query: {} })))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn(), useRoute, useRouter: () => ({ push: ui.push }) }))
vi.mock('../src/utils/toast', () => ({ showToast: ui.toast }))
vi.mock('../bindings/portico/internal/interfaces/wails/mcpgatewayfacade', () => ({ List: ui.listServers, Statuses: ui.statuses }))
const fixture = () => {
  const r = new Resource({
    id: 'r',
    kind: 'skill',
    title: '变更摘要',
    name: 'changes',
    origin: 'custom',
    selected: true,
    status: { claude: 'pending', codex: 'off' },
  })
  return new Plugin({
    id: 'p',
    name: '助手',
    enabled: true,
    kind: 'custom',
    resources: [r],
  })
}
async function render(plugin = fixture(), existing: Catalog['existing'] = []) {
  api.List.mockResolvedValue(new Catalog({ plugins: [plugin], existing }))
  const wrapper = mount(Index, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { teleport: true },
    },
  })
  await flushPromises()
  const click = async (name: string) => {
    const button = wrapper.findAll('button').find((b) => b.text() === name)
    expect(button, name).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
  }
  return { wrapper, click }
}
beforeEach(() => vi.resetAllMocks())
describe('plugin management', () => {
  it('archives plugins across lists and restores them without changing resource switches', async () => {
    const p = fixture()
    p.resources.push(new Resource({ id: 'm', kind: 'mcp', title: '文档', name: 'docs', selected: true }))
    const existing = [{ kind: 'skill', name: 'local', client: 'claude' }]
    api.SetArchived
      .mockResolvedValueOnce(new Catalog({ plugins: [new Plugin({ ...p, archived: true })], existing }))
      .mockResolvedValueOnce(new Catalog({ plugins: [p], existing }))
    const { wrapper, click } = await render(p, existing)
    await click('自建')
    await click('归档')
    expect(api.SetArchived).toHaveBeenCalledWith('p', true)
    expect(wrapper.find('tbody tr').exists()).toBe(false)
    await click('MCP')
    expect(wrapper.find('tbody tr').exists()).toBe(false)
    await click('技能')
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(wrapper.get('tbody').text()).toContain('local')
    await click('已归档 (1)')
    expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('true')
    await click('详情')
    expect(wrapper.get('tbody').text()).toContain('变更摘要')
    expect(wrapper.get('tbody').text()).toContain('文档')
    await wrapper.get('.pg-back').trigger('click')
    await click('取消归档')
    expect(api.SetArchived).toHaveBeenLastCalledWith('p', false)
    expect(wrapper.text()).toContain('暂无已归档插件')
    await click('插件')
    expect(wrapper.get('tbody').text()).toContain('助手')
    expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('true')
    expect(wrapper.findAll('[aria-pressed=true]').map((b) => b.text())).toEqual(['插件', '自建'])
    expect(api.Switch).not.toHaveBeenCalled()
    expect(api.SwitchPlugins).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('protects pending switches and keeps a failed archive visible', async () => {
    const { wrapper, click } = await render()
    await wrapper.get('[role=switch]').trigger('click')
    expect(wrapper.get('.pg-archive').attributes('disabled')).toBeDefined()
    await click('取消')
    api.SetArchived.mockRejectedValueOnce(Error('invalid_target'))
    await click('归档')
    expect(wrapper.get('[role=alert]').text()).toBe(zh.plugins.invalid_target)
    expect(wrapper.get('tbody').text()).toContain('助手')
    wrapper.unmount()
  })
  it.each([
    ['MCP', '添加 MCP'],
    ['技能', '新建技能'],
  ])('opens the existing editor straight from %s and cancels back to the same tab', async (tab, action) => {
    const { wrapper, click } = await render()
    await click(tab)
    await click(action)
    expect(wrapper.get('h1').text()).toBe(action)
    expect(wrapper.find('input[type=url]').exists()).toBe(tab === 'MCP')
    await click('取消')
    expect(wrapper.get('[aria-pressed=true]').text()).toBe(tab)
    expect(api.Save).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('returns from client sync with its original source filter', async () => {
    const first = await render()
    await first.click('官方')
    await first.click('技能')
    await first.click('客户端同步')
    const query = { source: 'official', view: 'skill' }
    expect(ui.push).toHaveBeenCalledExactlyOnceWith({ path: '/plugins/access', query })
    first.wrapper.unmount()
    useRoute.mockReturnValueOnce({ query })
    const { wrapper, click } = await render()
    expect(wrapper.get('[aria-pressed=true]').text()).toBe('技能')
    await click('插件')
    expect(wrapper.findAll('[aria-pressed=true]').map((b) => b.text())).toEqual(['插件', '官方'])
    expect(api.Switch).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it.each([
    { view: 'editor', source: 'unknown' },
    { view: ['mcp'], source: ['official'] },
  ])('rejects invalid return parameters and opens the unfiltered overview', async (query) => {
    useRoute.mockReturnValueOnce({ query })
    const { wrapper, click } = await render()
    expect(wrapper.findAll('[aria-pressed="true"]').map((button) => button.text())).toEqual([
      '插件',
      '全部插件',
    ])
    expect(wrapper.text()).toContain('助手')
    expect(wrapper.text()).not.toContain('接入与同步')
    wrapper.unmount()
  })
  it('groups local entries by exact name within a view and keeps gateway diagnostics separate', async () => {
    ui.listServers.mockResolvedValue([{ id: 42, name: 'context7' }])
    const { wrapper, click } = await render(fixture(), [
      { name: 'context7', kind: 'mcp', client: 'claude' },
      { name: 'context7', kind: 'mcp', client: 'codex' },
      { name: 'Context7', kind: 'mcp', client: 'codex' },
      { name: 'context7', kind: 'skill', client: 'codex' },
      { name: 'changes', kind: 'skill', client: 'claude' },
      { name: 'changes', kind: 'skill', client: 'codex' },
    ])
    const cells = () => wrapper.findAll('tbody tr').map((row) => row.findAll('td').map((td) => td.text()))
    await click('MCP')
    expect(cells()).toEqual([
      ['context7', '外部配置', 'Claude Code · Codex 本地已有', '原配置保留'],
      ['Context7', '外部配置', 'Codex 本地已有', '原配置保留'],
    ])
    expect(ui.listServers).not.toHaveBeenCalled()
    expect(wrapper.find('tbody [role=switch]').exists()).toBe(false)
    await click('服务诊断')
    expect(ui.push).toHaveBeenCalledWith('/mcp/diagnostics?view=upstream')
    await click('技能')
    expect(cells().slice(1)).toEqual([
      ['context7', '外部配置', 'Codex 本地已有', '原配置保留'],
      ['changes', '外部配置', 'Claude Code · Codex 本地已有', '原配置保留'],
    ])
    expect(wrapper.findAll('tbody [role=switch]')).toHaveLength(1)
    expect(api.Switch).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('stages plugin switches across filters and sends only final changes once', async () => {
    const p = fixture()
    const q = new Plugin({ ...fixture(), id: 'q', name: '工具', kind: 'official', enabled: false })
    const r = new Plugin({ ...fixture(), id: 'r', name: '报表' })
    api.List.mockResolvedValueOnce(new Catalog({ plugins: [p, q, r] }))
    const { wrapper, click } = await render()
    const toggle = (name: string) => wrapper.get('[role=switch][aria-label="' + name + '"]').trigger('click')
    await toggle('助手')
    expect(wrapper.text()).toContain('待停用')
    await toggle('助手')
    expect(wrapper.find('.pg-batch').exists()).toBe(false)
    await toggle('报表')
    await click('取消')
    expect(wrapper.find('.pg-batch').exists()).toBe(false)
    await toggle('助手')
    await toggle('报表')
    await toggle('报表')
    await click('官方')
    await toggle('工具')
    expect(wrapper.text()).toContain('2 个插件')
    expect(api.Switch).not.toHaveBeenCalled()
    expect(api.SwitchPlugins).not.toHaveBeenCalled()
    api.SwitchPlugins.mockRejectedValueOnce(Error('failed')).mockResolvedValueOnce(
      new Catalog({ plugins: [new Plugin({ ...p, enabled: false }), new Plugin({ ...q, enabled: true }), r] }),
    )
    await click('应用更改')
    expect(wrapper.find('[role=alert]').exists()).toBe(true)
    expect(wrapper.text()).toContain('待启用')
    expect(api.SwitchPlugins).toHaveBeenCalledExactlyOnceWith({ p: false, q: true })
    await click('应用更改')
    expect(wrapper.find('.pg-batch').exists()).toBe(false)
    expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('true')
    expect(api.List).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
  it('shares the staged plugin switch between details and overview', async () => {
    const { wrapper, click } = await render()
    await click('详情')
    await wrapper.get('.pg-masters [role=switch]').trigger('click')
    expect(wrapper.text()).toContain('待停用')
    await wrapper.get('.pg-back').trigger('click')
    expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('false')
    await click('取消')
    expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('true')
    expect(api.SwitchPlugins).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('shows a transient conflict notice and keeps the affected skill accessible', async () => {
    const initial = fixture()
    initial.enabled = false
    initial.resources[0].status.claude = 'off'
    const { wrapper, click } = await render(initial)
    const p = fixture()
    p.resources[0].status.claude = 'conflict'
    p.resources[0].issues.claude = 'conflict'
    api.SwitchPlugins.mockResolvedValue(
      new Catalog({ plugins: [p], focus: p.id, notices: ['claude/changes · conflict'] }),
    )
    await wrapper.get('[role=switch]').trigger('click')
    await click('应用更改')
    expect(ui.toast).toHaveBeenCalledWith('Claude Code 中已有同名技能 changes，已保留本地配置。', 'error', {
      tag: '未写入',
    })
    expect(wrapper.find('.pg-hint').exists()).toBe(false)
    expect(wrapper.text()).toContain('需处理')
    await click('查看技能')
    expect(wrapper.text()).toContain('同名技能未写入')
    expect(wrapper.text()).toContain(zh.plugins.retryAction)
    expect(api.SwitchPlugins).toHaveBeenCalledTimes(1)
    expect(api.SwitchPlugins).toHaveBeenCalledWith({ p: true })
    wrapper.unmount()
  })
  it('distinguishes local edits to a previously written skill from a name collision', async () => {
    const { wrapper, click } = await render()
    const p = fixture()
    p.enabled = false
    p.resources[0].written.claude = true
    p.resources[0].status.claude = 'conflict'
    api.SwitchPlugins.mockResolvedValue(
      new Catalog({ plugins: [p], focus: p.id, notices: ['claude/changes · conflict'] }),
    )
    await wrapper.get('[role=switch]').trigger('click')
    await click('应用更改')
    expect(ui.toast).toHaveBeenCalledWith('Claude Code 中的 changes 存在冲突，已保留本地配置。', 'error', {
      tag: '未写入',
    })
    expect(wrapper.text()).toContain('详情')
    expect(wrapper.text()).not.toContain('查看技能')
    wrapper.unmount()
  })
  it('keeps locale keys symmetric', () =>
    expect(Object.keys(en.plugins).sort()).toEqual(Object.keys(zh.plugins).sort()))
  it('renames with Enter, keeps resource identity and cancels deletion without a write', async () => {
    const { wrapper, click } = await render()
    await click('详情')
    await click('改名')
    await wrapper.get('header input').trigger('keydown.esc')
    expect(api.Rename).not.toHaveBeenCalled()
    await click('改名')
    api.Rename.mockResolvedValue(
      new Catalog({ plugins: [new Plugin({ ...fixture(), name: '版本发布助手' })] }),
    )
    await wrapper.get('header input').setValue('版本发布助手')
    await wrapper.get('header form').trigger('submit')
    await flushPromises()
    expect(api.Rename).toHaveBeenCalledWith('p', '版本发布助手')
    expect(wrapper.text()).toContain('变更摘要')
    await click('删除')
    expect(wrapper.text()).toContain(zh.plugins.last)
    await click('取消')
    expect(api.Remove).not.toHaveBeenCalled()
    await click('插件管理')
    expect(wrapper.text()).not.toContain('更多')
    await click('技能')
    expect(wrapper.text()).toContain('版本发布助手')
    wrapper.unmount()
  })
  it('defaults the shared choice to off when appending a personal skill and protects imported resources', async () => {
    const p = fixture()
    p.kind = 'official'
    p.resources[0].origin = 'source'
    const { wrapper, click } = await render(p)
    await click('详情')
    expect(wrapper.text()).not.toContain('删除')
    await click('＋ 新建个人技能')
    const checks = wrapper.findAll<HTMLInputElement>('input[type=checkbox]')
    expect(checks.map((i) => i.element.checked)).toEqual([false])
    await click('取消')
    expect(api.Save).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('resolves conflicting manifest entries before asking which resources to enable', async () => {
    const { wrapper, click } = await render()
    const p = new Plugin({ name: 'chrome-devtools-mcp', kind: 'official' })
    api.Preview.mockResolvedValue(new Preview({
      token: 'choose',
      plugin: p,
      serverChoices: [{
        name: 'chrome-devtools',
        selected: '',
        options: [
          { client: 'claude', endpoint: 'stdio · npx', needsPluginData: true },
          { client: 'codex', endpoint: 'stdio · npx', needsPluginData: false },
        ],
      }],
    }))
    await click('添加')
    await click('导入插件')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(zh.plugins.pluginDataHint)
    expect(wrapper.get<HTMLButtonElement>('button[type=submit]').element.disabled).toBe(true)
    expect(wrapper.find('input[type=checkbox]').exists()).toBe(false)
    await wrapper.get('input[value=codex]').setValue()
    const r = new Resource({ id: 'mcp/chrome-devtools', name: 'chrome-devtools', kind: 'mcp' })
    api.ResolveServers.mockResolvedValue(new Preview({ token: 'resolved', plugin: new Plugin({ ...p, resources: [r] }) }))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.ResolveServers).toHaveBeenCalledWith('choose', { 'chrome-devtools': 'codex' })
    expect(api.Apply).not.toHaveBeenCalled()
    expect(api.DetectPreviewOAuth).not.toHaveBeenCalled()
    await wrapper.get('input[type=checkbox]').setValue(true)
    api.Apply.mockResolvedValue(new Catalog())
    await click('导入插件')
    expect(api.Apply).toHaveBeenCalledWith('resolved', p.name, { 'mcp/chrome-devtools': true })
    wrapper.unmount()
  })
  it('previews marketplace entries separately and returns to the list after import or cancellation', async () => {
    const { wrapper, click } = await render()
    const source = new Input({ kind: 'local', location: '/work/toolkit' })
    const marketplace = [
      { name: 'dev', subdir: 'plugins/dev' },
      { name: 'team', subdir: 'plugins/team' },
    ]
    const dev = new Plugin({
      name: 'dev',
      source: new Input({ ...source, subdir: marketplace[0].subdir }),
      resources: [new Resource({ id: 'skill/task', name: 'task', kind: 'skill' })],
    })
    api.Preview
      .mockResolvedValueOnce(new Preview({ marketplace, plugin: new Plugin({ name: 'toolkit', source }) }))
      .mockResolvedValueOnce(new Preview({ token: 'dev', plugin: dev }))
      .mockResolvedValueOnce(new Preview({ token: 'team', plugin: new Plugin({ name: 'team' }), update: true }))
    await click('添加')
    await click('导入插件')
    await wrapper.get('form input[type=checkbox]').setValue(true)
    await wrapper.get('input[placeholder="/path/to/plugin"]').setValue(source.location)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('plugins/dev')
    expect(wrapper.text()).toContain('plugins/team')
    expect(api.Apply).not.toHaveBeenCalled()
    await click(zh.plugins.preview)
    expect(api.Preview.mock.calls[1][0]).toMatchObject({ source, entry: marketplace[0] })
    await wrapper.get('input[aria-label="task"]').setValue(true)
    api.Apply.mockResolvedValue(new Catalog({ plugins: [dev] }))
    await click('导入插件')
    expect(api.Apply).toHaveBeenCalledWith('dev', 'dev', { 'skill/task': true })
    expect(wrapper.text()).toContain(zh.plugins.imported)
    await wrapper.findAll('button').filter((b) => b.text() === zh.plugins.preview)[1].trigger('click')
    await flushPromises()
    expect(api.Preview.mock.calls[2][0]).toMatchObject({ source, entry: marketplace[1] })
    await click(zh.plugins.backMarketplace)
    await click(zh.plugins.backImport)
    expect(wrapper.get<HTMLInputElement>('input[placeholder="/path/to/plugin"]').element.value).toBe(source.location)
    expect(api.Apply).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
  it('keeps preview separate from commit and explains conflicts without client selectors', async () => {
    const { wrapper, click } = await render()
    const p = fixture()
    p.resources[0].status = { codex: 'conflict' }
    p.resources[0].selected = false
    api.Preview.mockResolvedValue(new Preview({ token: 'reviewed', plugin: p }))
    await click('添加')
    await click('导入插件')
    await click('JSON 或 YAML 配置')
    await wrapper.get('textarea').setValue('{}')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="changes"]').element.disabled).toBe(false)
    await click('取消')
    expect(api.Apply).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})

it('keeps the overview filter and returns to the originating list', async () => {
  const { wrapper, click } = await render()
  await click('官方')
  await click('技能')
  await click('查看插件')
  expect(wrapper.text()).not.toContain(zh.plugins.noMcp)
  await click('插件管理')
  expect(wrapper.text()).toContain('查看插件')
  await click('插件')
  expect(wrapper.text()).not.toContain('助手')
  expect(api.Save).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('keeps HTTP fields in the draft but saves just the active transport', async () => {
  const { wrapper, click } = await render()
  await click('添加')
  await click('添加 MCP')
  const form = wrapper.get('form')
  await form.findAll('input')[1].setValue('docs')
  await form.get('input[type=url]').setValue('https://example.org/mcp')
  await form.get('textarea').setValue('X-Test=yes')
  await click('stdio')
  await form.findAll('input')[2].setValue('demo')
  await click('HTTP')
  expect(form.get('textarea').element.value).toBe('X-Test=yes')
  await click('更多连接选项 ›')
  await click('取消')
  expect(api.Save).not.toHaveBeenCalled()
  await click('stdio')
  api.Save.mockResolvedValue(new Catalog())
  await form.trigger('submit')
  await flushPromises()
  const srv = api.Save.mock.calls[0][2].server
  expect(srv.command).toBe('demo')
  expect(srv.url).toBe('')
  expect(srv.headers).toBeFalsy()
  wrapper.unmount()
})

it('preserves the raw draft on errors and on return from delivery preview', async () => {
  const { wrapper, click } = await render()
  await click('添加')
  await click('新建技能')
  const raw = '---\nname: demo\ndescription: x\n---\nabc'
  api.Convert.mockResolvedValue({ raw, name: 'demo', description: 'x', body: 'abc' })
  await click('查看 SKILL.md')
  api.Convert.mockRejectedValueOnce(Error('invalid_skill · SKILL.md:3'))
  await click('返回正文')
  expect(wrapper.text()).toContain('SKILL.md:3')
  expect(wrapper.get('textarea').element.value).toBe(raw)
  await click('预览分发')
  expect(wrapper.text()).toContain('~/.codex/skills/demo')
  await click('← 返回编辑')
  expect(wrapper.get('textarea').element.value).toBe(raw)
  expect(api.Save).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('retains original title on rename failure', async () => {
  const { wrapper, click } = await render()
  await click('详情')
  await click('改名')
  api.Rename.mockRejectedValue(Error('duplicate_name'))
  await wrapper.get('header input').setValue('taken')
  await wrapper.get('header form').trigger('submit')
  await flushPromises()
  expect(wrapper.text()).toContain(zh.plugins.duplicate_name)
  await click('取消')
  expect(wrapper.get('h1').text()).toBe('助手')
  wrapper.unmount()
})

it('blocks resource switches while the plugin is paused', async () => {
  const p = fixture()
  p.enabled = false
  p.resources[0].status.claude = 'off'
  const { wrapper, click } = await render(p)
  await click('技能')
  expect(wrapper.text()).toContain('插件已停用')
  expect(wrapper.findAll('[role=switch]')).toHaveLength(1)
  await click('查看插件')
  expect(wrapper.text()).toContain('插件已停用')
  expect(api.Switch).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('invalidates a stale update, reloads differences and prevents empty apply', async () => {
  const p = fixture()
  p.kind = 'official'
  p.resources[0].origin = 'source'
  p.resources[0].change = 'remove'
  p.resources.push(...['changedConflict', 'removedConflict', 'nameConflict'].map((change) => new Resource({ id: change, kind: 'skill', name: change, change })))
  const { wrapper, click } = await render(p)
  api.Preview.mockResolvedValue(new Preview({ token: 'old', plugin: p, update: true }))
  await click('详情')
  await click('检查更新')
  const warning = wrapper.get('[role=alert]').text()
  expect(warning).toContain(zh.plugins.changedConflictReason)
  expect(warning).toContain(zh.plugins.removedConflictReason)
  expect(warning).toContain(zh.plugins.nameConflictReason)
  expect(wrapper.text()).toContain(zh.plugins.removeReason)
  expect(wrapper.findAll('.pg-difference')).toHaveLength(1)
  expect(wrapper.findAll('button').find((b) => b.text() === '更新 1 项')!.element.disabled).toBe(true)
  await click('取消')
  p.resources.pop()
  api.Preview.mockResolvedValue(new Preview({ token: 'rechecked', plugin: p, update: true }))
  await click('检查更新')
  api.Apply.mockRejectedValue(Error('stale'))
  await click('更新 1 项')
  expect(wrapper.text()).toContain(zh.plugins.stale)
  p.resources[0].change = 'same'
  p.resources.splice(1)
  api.Preview.mockResolvedValue(new Preview({ token: 'fresh', plugin: p, update: true }))
  await click('重新读取差异')
  expect(wrapper.text()).toContain(zh.plugins.noChange)
  expect(wrapper.findAll('button').find((b) => b.text() === '更新 0 项')!.element.disabled).toBe(true)
  wrapper.unmount()
})

it('blocks personal and unknown files before asking to discard edits', async () => {
  const p = fixture()
  p.kind = 'official'
  p.resources[0].origin = 'source'
  const { wrapper, click } = await render(p)
  await click('详情')
  api.ReviewRemoval.mockResolvedValueOnce({ personal: ['personal-one'], unregistered: ['new-one'], modified: [] })
  await click('卸载插件')
  const dialog = wrapper.get('[role=dialog]')
  expect(dialog.text()).toContain('personal-one')
  expect(dialog.text()).toContain('new-one')
  expect(dialog.findAll('button')).toHaveLength(1)
  await click('取消')
  api.ReviewRemoval.mockResolvedValue({ personal: [], unregistered: [], modified: ['changes'], token: 'checked' })
  await click('卸载插件')
  expect(wrapper.get('[role=alert]').text()).toContain('changes')
  await click('取消')
  expect(api.Remove).not.toHaveBeenCalled()
  await click('卸载插件')
  api.Remove.mockResolvedValue(new Catalog())
  await click('放弃修改并卸载')
  expect(api.Remove).toHaveBeenCalledWith('p', '', 'checked')
  wrapper.unmount()
})

it('scans on request, blocks colliding names and registers valid entries after review', async () => {
  const { wrapper, click } = await render()
  await click('详情')
  expect(api.ScanLocalSkills).not.toHaveBeenCalled()
  const good = { name: 'report', issue: '' }
  api.ScanLocalSkills.mockResolvedValueOnce({ items: [good, { name: 'Report', issue: 'skill_path_conflict' }] })
  await click('扫描本地技能')
  expect(wrapper.get('[role=dialog]').text()).toContain(zh.plugins.skill_path_conflict)
  await click('登记 1 个技能')
  expect(api.RegisterLocalSkills).not.toHaveBeenCalled()
  api.ScanLocalSkills.mockResolvedValueOnce({ token: 'latest', items: [good, { name: 'invalid', issue: 'invalid_skill' }] })
  await click('重新扫描')
  api.RegisterLocalSkills.mockResolvedValue(new Catalog({ plugins: [fixture()] }))
  await click('登记 1 个技能')
  expect(api.RegisterLocalSkills).toHaveBeenCalledWith('p', 'latest')
  expect(wrapper.find('[role=dialog]').exists()).toBe(false)
  wrapper.unmount()
})

vi.mock('../src/utils/openExternal', () => ({ openExternal: vi.fn(async () => {}) }))
it('keeps a successful OAuth reference on a failed replacement, then saves through the parent only', async () => {
  const { wrapper, click } = await render()
  await click('添加')
  await click('添加 MCP')
  await wrapper.findAll('.pg-pair input')[1].setValue('docs')
  await wrapper.get('input[type=url]').setValue('https://example.org/mcp')
  await click('更多连接选项 ›')
  await wrapper.get('input[type=checkbox]').setValue(true)
  api.Authorize.mockResolvedValue({ ref: 'valid', url: 'https://example.org/login' })
  api.AuthorizationState.mockResolvedValue('authorized')
  await click('发起授权')
  expect(wrapper.text()).toContain('已授权')
  api.Authorize.mockRejectedValueOnce(Error('denied'))
  await click('发起授权')
  expect(wrapper.text()).toContain(zh.plugins.authFailed)
  await wrapper.get('form').trigger('submit')
  expect(api.Save).not.toHaveBeenCalled()
  expect(wrapper.text()).toContain('已授权')
  api.Save.mockResolvedValue(new Catalog())
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(api.Save.mock.calls[0][2].authRef).toBe('valid')
  wrapper.unmount()
})

it('shares one switch between views and allows an empty enabled plugin', async () => {
  const { wrapper, click } = await render()
  const p = fixture()
  p.resources[0].selected = false
  api.Switch.mockResolvedValue(new Catalog({ plugins: [p] }))
  await click('技能')
  await wrapper.get('[role=switch]').trigger('click')
  await flushPromises()
  expect(api.Switch).toHaveBeenCalledWith('p', 'r', false)
  await click('查看插件')
  expect(wrapper.text()).toContain('尚未启用任何内容')
  expect(wrapper.findAll('[role=switch]').map((b) => b.attributes('aria-checked'))).toEqual(['true', 'false'])
  expect(wrapper.get('tbody [role=switch]').attributes('disabled')).toBeUndefined()
  wrapper.unmount()
})
it('defers a mixed choice without writes, then confirms the resource only', async () => {
  const p = fixture()
  p.resources[0].pending = new Clients({ claude: true })
  const { wrapper, click } = await render(p)
  await click('技能')
  await click('确认范围')
  expect(wrapper.text()).toContain('Claude Code 已启用，Codex 未启用')
  await click('暂不处理')
  expect(api.ConfirmScope).not.toHaveBeenCalled()
  await click('确认范围')
  api.ConfirmScope.mockResolvedValue(new Catalog({ plugins: [fixture()] }))
  await click('启用共享')
  expect(api.ConfirmScope).toHaveBeenCalledWith('p', 'r', true)
  expect(api.Switch).not.toHaveBeenCalled()
  wrapper.unmount()
})
it.each(['技能', '详情'])('retries only the failed client from %s', async (view) => {
  const p = fixture()
  p.resources[0].status.codex = 'failed'
  const { wrapper, click } = await render(p)
  const restored = fixture()
  restored.resources[0].status.codex = 'pending'
  api.Retry.mockResolvedValue(new Catalog({ plugins: [restored] }))
  await click(view)
  await click('重试')
  expect(api.Retry).toHaveBeenCalledWith('p', 'r', 'codex')
  expect(ui.toast).toHaveBeenCalledWith('Codex 已写入，待验证', 'success')
  wrapper.unmount()
})

it('reports verification per client without duplicating the shared switch', async () => {
  const p = fixture()
  p.resources[0].kind = 'mcp'
  p.resources[0].status = { claude: 'effective', codex: 'reload' }
  const { wrapper, click } = await render(p)
  await click('详情')
  const row = wrapper.get('tbody tr:last-child')
  expect(row.findAll('[role=switch]')).toHaveLength(1)
  expect(row.text()).toContain('Claude Code · 已生效')
  expect(row.text()).toContain('Codex · 待重载')
  wrapper.unmount()
})
it('retries a shared gateway name once without a client option', async () => {
  const p = fixture()
  p.resources[0].kind = 'mcp'
  p.resources[0].status = { claude: 'gatewayConflict', codex: 'gatewayConflict' }
  const { wrapper, click } = await render(p)
  await click('MCP')
  expect(wrapper.findAll('button').filter((b) => b.text() === '重试')).toHaveLength(1)
  api.Switch.mockResolvedValue(new Catalog({ plugins: [p] }))
  await click('重试')
  expect(api.Switch).toHaveBeenCalledWith('p', 'r', true)
  expect(api.Retry).not.toHaveBeenCalled()
  wrapper.unmount()
})

async function oauthPreview(auto = false) {
  const { wrapper, click } = await render()
  const plugin = new Plugin({
    name: 'Figma',
    kind: 'official',
    resources: [
      new Resource({
        id: 'mcp/figma',
        name: 'figma',
        kind: 'mcp',
        title: 'Figma',
        endpoint: 'https://mcp.figma.com',
        oauthState: auto ? 'auto' : 'needs_auth',
        oauthClient: new OAuthClient(),
      }),
    ],
  })
  api.Preview.mockResolvedValue(new Preview({ token: 'reviewed', plugin }))
  await click('添加')
  await click('导入插件')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  if (auto) expect(wrapper.text()).not.toContain('OAuth · 需要授权')
  else expect(wrapper.text()).toContain('OAuth · 需要授权')
  expect(api.DetectPreviewOAuth).not.toHaveBeenCalled()
  expect(api.AuthorizePreview).not.toHaveBeenCalled()
  const checkbox = wrapper.get('input[aria-label="figma"]')
  await checkbox.setValue(true)
  api.AuthorizePreview.mockResolvedValue({ ref: 'temporary', url: 'https://example.org/login' })
  return { wrapper, click, checkbox }
}

it('authorizes only the reviewed MCP and waits for explicit import', async () => {
  const { wrapper, click } = await oauthPreview()
  api.AuthorizationState.mockResolvedValue('authorized')
  await click('发起授权')
  expect(api.AuthorizePreview).toHaveBeenCalledWith('reviewed', 'mcp/figma')
  expect(openExternal).toHaveBeenCalledWith('https://example.org/login')
  expect(wrapper.text()).toContain('OAuth · 已授权')
  expect(api.Apply).not.toHaveBeenCalled()
  api.Apply.mockResolvedValue(new Catalog())
  await click('导入插件')
  expect(api.Apply).toHaveBeenCalledWith('reviewed', 'Figma', { 'mcp/figma': true })
  wrapper.unmount()
  expect(api.CancelAuthorization).not.toHaveBeenCalled()
})

it('releases failed, deselected and abandoned preview grants', async () => {
  const { wrapper, click, checkbox } = await oauthPreview()
  api.AuthorizationState
    .mockResolvedValueOnce('failed')
    .mockResolvedValueOnce('pending')
    .mockResolvedValue('authorized')
  await click('发起授权')
  expect(wrapper.text()).toContain(zh.plugins.authFailed)
  expect(api.CancelAuthorization).toHaveBeenCalledWith('temporary')
  await click('发起授权')
  expect(wrapper.text()).toContain(zh.plugins.authorizing)
  expect(wrapper.get('.pg-actions .cs-btn--primary').attributes('disabled')).toBeDefined()
  await checkbox.setValue(false)
  expect(api.CancelAuthorization).toHaveBeenCalledTimes(2)
  await checkbox.setValue(true)
  await click('发起授权')
  await click('取消')
  expect(api.CancelAuthorization).toHaveBeenCalledTimes(3)
  expect(api.Apply).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('offers one saved authorization even without connected clients and refreshes on return', async () => {
  const p = fixture()
  p.kind = 'official'
  const r = p.resources[0]
  r.origin = 'source'
  r.kind = 'mcp'
  r.oauthState = 'needs_auth'
  r.status = { claude: 'disconnected', codex: 'disconnected' }
  const { wrapper, click } = await render(p)
  await click('详情')
  api.AuthorizeSaved.mockResolvedValue('https://example.org/login')
  expect(wrapper.findAll('button').filter((b) => b.text() === '发起授权')).toHaveLength(1)
  await click('发起授权')
  expect(api.AuthorizeSaved).toHaveBeenCalledWith(p.id, r.id)
  const saved = new Resource({ ...r, oauthState: 'authorized' })
  api.List.mockResolvedValue(new Catalog({ plugins: [new Plugin({ ...p, resources: [saved] })] }))
  window.dispatchEvent(new Event('focus'))
  await flushPromises()
  expect(wrapper.text()).toContain('OAuth · 已授权')
  wrapper.unmount()
})


it.each([true, false])('detects OAuth on selection without launching a browser (challenge %s)', async (required) => {
  api.DetectPreviewOAuth.mockResolvedValue(required)
  const { wrapper } = await oauthPreview(true)
  await flushPromises()
  expect(api.DetectPreviewOAuth).toHaveBeenCalledWith('reviewed', 'mcp/figma')
  expect(wrapper.text().includes(zh.plugins.authorize)).toBe(required)
  expect(openExternal).not.toHaveBeenCalled()
  expect(wrapper.get('.pg-actions .cs-btn--primary').attributes('disabled')).toBeUndefined()
  wrapper.unmount()
})

it('retries an inconclusive probe and surfaces only the registration status', async () => {
  api.DetectPreviewOAuth.mockRejectedValueOnce(Error('oauthTimeout')).mockResolvedValue(true)
  const { wrapper, click } = await oauthPreview(true)
  await flushPromises()
  expect(wrapper.text()).toContain(zh.plugins.oauthTimeout)
  await click(zh.plugins.retryAction)
  expect(api.DetectPreviewOAuth).toHaveBeenCalledTimes(2)
  expect(wrapper.text()).not.toContain(zh.plugins.oauthTimeout)
  api.AuthorizePreview.mockRejectedValueOnce(Error('oauthRegistration · HTTP 403'))
  await click(zh.plugins.authorize)
  expect(wrapper.text()).toContain(zh.plugins.oauthRegistration + ' · HTTP 403')
  expect(openExternal).not.toHaveBeenCalled()
  api.AuthorizePreview.mockRejectedValueOnce(Error('oauthRegistration · HTTP 403?state=private'))
  await click(zh.plugins.authorize)
  expect(wrapper.text()).toContain(zh.plugins.authFailed)
  expect(wrapper.text()).not.toContain('private')
  wrapper.unmount()
})

it('updates the selected preview client before requesting authorization and invalidates previous grants', async () => {
  const { wrapper, click } = await oauthPreview()
  api.AuthorizationState.mockResolvedValue('authorized')
  await click(zh.plugins.authorize)
  expect(wrapper.text()).toContain('OAuth · 已授权')
  await click(zh.plugins.oauthSettings)
  const form = () => wrapper.get('#plugin-oauth-client')
  await form().get('input[placeholder=Portico]').setValue('My Desktop')
  await flushPromises()
  expect(form().text()).toContain(zh.plugins.oauthRevokeHint)
  const client = new OAuthClient({ name: 'My Desktop' })
  api.SetPreviewOAuthClient.mockResolvedValue(client)
  await form().trigger('submit')
  await flushPromises()
  expect(api.SetPreviewOAuthClient).toHaveBeenCalledWith('reviewed', 'mcp/figma', client, '', false)
  expect(wrapper.text()).toContain('OAuth · 需要授权')
  expect(api.SaveOAuthClient).not.toHaveBeenCalled()
  await click(zh.plugins.authorize)
  expect(api.AuthorizePreview).toHaveBeenCalledTimes(2)
  wrapper.unmount()
})

it('updates a read-only source client without displaying its secret or editing its endpoint', async () => {
  const p = fixture()
  p.kind = 'official'
  const r = p.resources[0]
  r.origin = 'source'
  r.kind = 'mcp'
  r.oauthState = 'needs_auth'
  r.oauthClient = new OAuthClient({ serverId: -2, clientId: 'old', hasSecret: true })
  const { wrapper, click } = await render(p)
  await click('详情')
  api.AuthorizeSaved.mockRejectedValueOnce(Error('oauthRegistration · HTTP 403'))
  await click(zh.plugins.authorize)
  expect(wrapper.text()).toContain(zh.plugins.oauthRegistration + ' · HTTP 403')
  await click(zh.plugins.oauthSettings)
  const form = () => wrapper.get('#plugin-oauth-client')
  expect(form().find('input[type=url]').exists()).toBe(false)
  expect(form().get('input[type=password]').attributes('placeholder')).toBe(zh.plugins.oauthKeepSecret)
  await form().get('input[type=checkbox]').setValue(true)
  expect(form().get('input[type=password]').attributes('disabled')).toBeDefined()
  api.SaveOAuthClient.mockResolvedValue(new Catalog({ plugins: [p] }))
  await form().trigger('submit')
  await flushPromises()
  expect(api.SaveOAuthClient).toHaveBeenCalledWith(p.id, r.id, r.oauthClient, '', true)
  expect(api.Save).not.toHaveBeenCalled()
  api.AuthorizeSaved.mockResolvedValue('https://example.org/login')
  vi.mocked(openExternal).mockRejectedValueOnce(new Error('private url'))
  await click(zh.plugins.authorize)
  expect(wrapper.text()).toContain(zh.plugins.oauthBrowser)
  expect(wrapper.text()).not.toContain('private url')
  wrapper.unmount()
})

it('refreshes a newly enabled MCP after async detection even without a connected client', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  try {
    const p = fixture()
    const r = p.resources[0]
    Object.assign(r, { kind: 'mcp', checkingServer: -12, status: { claude: 'disconnected', codex: 'disconnected' } })
    ui.statuses.mockResolvedValueOnce([{ serverId: -12, state: 'connecting' }])
      .mockResolvedValue([{ serverId: -12, state: 'needs_auth' }])
    const { wrapper, click } = await render(p)
    await click('详情')
    expect(wrapper.text()).toContain(zh.plugins.detectingAuth)
    const ready = new Resource({ ...r, checkingServer: undefined, oauthState: 'needs_auth' })
    api.List.mockResolvedValue(new Catalog({ plugins: [new Plugin({ ...p, resources: [ready] })] }))
    await vi.advanceTimersByTimeAsync(500)
    expect(api.List).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.text()).toContain(zh.plugins.authorize)
    await vi.advanceTimersByTimeAsync(3000)
    expect(ui.statuses).toHaveBeenCalledTimes(2)
    expect(api.List).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  } finally {
    vi.useRealTimers()
  }
})

async function settingsView(data: ServerSettings) {
  const p = fixture()
  p.kind = 'third'
  Object.assign(p.resources[0], { kind: 'mcp', origin: 'source', customized: true })
  api.ServerSettings.mockResolvedValue(data)
  api.SaveSettings.mockResolvedValue(new Catalog({ plugins: [p], focus: p.id }))
  const view = await render(p)
  await view.click('详情')
  expect(view.wrapper.text()).toContain(zh.plugins.customized)
  await view.click('配置')
  expect(api.ServerSettings).toHaveBeenCalledWith('p', 'r')
  return view
}

it('tests and saves only the extra arguments and keeps spaces inside an argument', async () => {
  const base = new ServerSettings({ target: 'npx', args: ['chrome-devtools-mcp@1.17.0'], timeout: 30 })
  const { wrapper, click } = await settingsView(base)
  await click('追加参数')
  await click('＋ 添加参数')
  await wrapper.get('[aria-label="启动参数 1"]').setValue('--userDataDir=/tmp/my profile')
  expect(wrapper.get('aside code').text()).toBe('npx chrome-devtools-mcp@1.17.0 "--userDataDir=/tmp/my profile"')
  await click('完全覆盖')
  expect(wrapper.get('aside code').text()).not.toContain('chrome-devtools-mcp')
  await click('追加参数')
  await wrapper.get('input[type=number]').setValue('55')
  api.TestSettings.mockResolvedValue({ success: true })
  await click('测试连接')
  expect(wrapper.text()).toContain(zh.plugins.testOK)
  expect(api.SaveSettings).not.toHaveBeenCalled()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  const submitted = api.SaveSettings.mock.calls[0][2]
  expect(api.TestSettings).toHaveBeenCalledWith('p', 'r', submitted)
  expect(submitted.local).toMatchObject({ argsMode: 'append', args: ['--userDataDir=/tmp/my profile'], timeout: 55 })
  expect(base.local.args).toEqual([])
  expect(api.Save).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('keeps saved header values hidden, validates names and resets local changes before saving', async () => {
  const base = new ServerSettings({
    target: 'https://example.org/mcp', http: true, auth: 'auto', hasClient: true, keys: ['X-Base'],
    local: new ServerOverride({ entries: [new SettingEntry({ key: 'X-API-Key', keep: true })] }),
  })
  const { wrapper, click } = await settingsView(base)
  expect(wrapper.get('input[type=password]').attributes('placeholder')).toBe(zh.plugins.oauthKeepSecret)
  await click('移除')
  expect(wrapper.get('aside').text()).not.toContain('X-Base')
  await click('＋ 添加请求头')
  await wrapper.findAll('[aria-label="键名"]').at(-1)!.setValue('x-api-key')
  expect(wrapper.text()).toContain(zh.plugins.invalidKeys)
  await wrapper.findAll('[aria-label="键名"]').at(-1)!.setValue('Authorization')
  expect(wrapper.text()).toContain(zh.plugins.authHeaderConflict)
  await wrapper.get('select').setValue('none')
  await wrapper.findAll('input[type=password]').at(-1)!.setValue('private-test')
  expect(wrapper.text()).not.toContain('private-test')
  await wrapper.get('input[type=url]').setValue('https://new.example.org/mcp')
  expect(wrapper.get('button.cs-btn--primary').attributes('disabled')).toBeDefined()
  await click('恢复来源默认值')
  expect(wrapper.get('aside').text()).toContain('X-Base')
  expect(api.SaveSettings).not.toHaveBeenCalled()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(api.SaveSettings.mock.calls[0][2]).toMatchObject({ local: new ServerOverride(), resetClient: true })
  wrapper.unmount()
})

it('requires a fresh opt-in before carrying overrides to an updated endpoint', async () => {
  const p = fixture()
  p.kind = 'official'
  Object.assign(p.resources[0], { kind: 'mcp', origin: 'source', selected: true })
  const { wrapper, click } = await render(p)
  const updated = new Plugin({
    ...p,
    resources: [new Resource({ ...p.resources[0], change: 'update', overrideNotice: 'overrideConfirm' })],
  })
  api.Preview.mockResolvedValue(new Preview({ plugin: updated, update: true, token: 'review' }))
  api.Apply.mockResolvedValue(new Catalog({ plugins: [p], focus: p.id }))
  await click('详情')
  await click(zh.plugins.check)
  expect(wrapper.get('.pg-actions .cs-btn--primary').attributes('disabled')).toBeDefined()
  await wrapper.get('input[type=checkbox]').setValue(true)
  await wrapper.get('.pg-actions .cs-btn--primary').trigger('click')
  await flushPromises()
  expect(api.Apply).toHaveBeenCalledWith('review', p.name, { r: true })
  wrapper.unmount()
})
