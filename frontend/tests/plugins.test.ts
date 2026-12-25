import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { it, describe, expect, vi, beforeEach } from 'vitest'
import Index from '../src/components/Plugins/Index.vue'
import { Catalog, Plugin, Resource, Clients, Preview } from '../src/services/plugins'
import zh from '../src/locales/zh.json'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  List: vi.fn(),
  Rename: vi.fn(),
  Switch: vi.fn(),
  Remove: vi.fn(),
  Preview: vi.fn(),
  Apply: vi.fn(),
  Save: vi.fn(),
  Convert: vi.fn(),
}))
vi.mock('../bindings/portico/internal/interfaces/wails/pluginsfacade', () => api)
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({ push: vi.fn() }) }))
const fixture = () => {
  const r = new Resource({
    id: 'r',
    kind: 'skill',
    title: '变更摘要',
    name: 'changes',
    origin: 'custom',
    selected: new Clients({ claude: true }),
    status: { claude: 'pending', codex: 'off' },
  })
  return new Plugin({
    id: 'p',
    name: '助手',
    enabled: new Clients({ claude: true }),
    kind: 'custom',
    resources: [r],
  })
}
async function render(plugin = fixture()) {
  api.List.mockResolvedValue(new Catalog({ plugins: [plugin] }))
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
describe('plugin management', () => {
  beforeEach(() => vi.resetAllMocks())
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
    await click('更多')
    await click('全部技能')
    expect(wrapper.text()).toContain('版本发布助手')
    wrapper.unmount()
  })
  it('preselects only the enabled client when appending a personal skill and protects imported resources', async () => {
    const p = fixture()
    p.kind = 'official'
    p.resources[0].origin = 'source'
    const { wrapper, click } = await render(p)
    await click('详情')
    expect(wrapper.text()).not.toContain('删除')
    await click('＋ 新建技能')
    const checks = wrapper.findAll<HTMLInputElement>('input[type=checkbox]')
    expect(checks.map((i) => i.element.checked)).toEqual([true, false])
    await click('取消')
    expect(api.Save).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('keeps preview separate from commit and disables only the conflicting target', async () => {
    const { wrapper, click } = await render()
    const p = fixture()
    p.resources[0].status = { codex: 'conflict' }
    p.resources[0].selected = new Clients()
    api.Preview.mockResolvedValue(new Preview({ token: 'reviewed', plugin: p }))
    await click('添加')
    await click('导入插件')
    await click('JSON 或 YAML 配置')
    await wrapper.get('textarea').setValue('{}')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="changes Codex"]').element.disabled).toBe(true)
    await click('取消')
    expect(api.Apply).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
