import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { it, expect, vi } from 'vitest'
import ClientSettings from '../src/components/Plugins/ClientSettings.vue'
import { Catalog } from '../src/services/plugins'
import zh from '../src/locales/zh.json'
const m = vi.hoisted(() => ({
  fetchInjectionStatus: vi.fn(async (_: string) => false),
  injectMcp: vi.fn(),
  removeMcpInjection: vi.fn(),
}))
const api = vi.hoisted(() => ({ List: vi.fn(), Instructions: vi.fn() }))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
vi.mock('vue-router', () => ({ useRoute: () => route }))
vi.mock('../src/services/mcp', () => m)
vi.mock('../bindings/portico/internal/interfaces/wails/pluginsfacade', () => api)
it('opens instructions directly from settings without writing either configuration', async () => {
  vi.clearAllMocks()
  route.query.view = 'instructions'
  api.List.mockResolvedValue(new Catalog())
  const w = mount(ClientSettings, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { RouterLink: true },
    },
  })
  await flushPromises()
  delete route.query.view
  expect(w.get('textarea').exists()).toBe(true)
  expect(w.find('[role=switch]').exists()).toBe(false)
  expect(api.Instructions).not.toHaveBeenCalled()
  expect(m.injectMcp).not.toHaveBeenCalled()
  expect(m.removeMcpInjection).not.toHaveBeenCalled()
  w.unmount()
})
it('previews one changed client, keeps drafts on back, and never mixes instructions and injection', async () => {
  api.List.mockResolvedValue(new Catalog())
  const w = mount(ClientSettings, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { RouterLink: true },
    },
  })
  const click = async (label: string) => {
    await w
      .findAll('button')
      .find((b) => b.text() === label)!
      .trigger('click')
    await flushPromises()
  }
  await flushPromises()
  await w.get('[aria-label="Codex"]').trigger('click')
  await click('查看变更')
  expect(w.text()).toContain('mcp_servers.portico')
  expect(w.text()).not.toContain('Claude Code')
  await click('取消')
  expect(m.injectMcp).not.toHaveBeenCalled()
  await click('全局指令')
  await w.get('textarea').setValue('abc')
  await w.findAll('input')[0].setValue(true)
  await click('查看变更')
  expect(w.text()).toContain('CLAUDE.md')
  expect(w.text()).not.toContain('AGENTS.md')
  await click('返回编辑')
  expect(w.get('textarea').element.value).toBe('abc')
  await click('查看变更')
  await click('确认写入')
  expect(api.Instructions).toHaveBeenCalledWith(
    expect.objectContaining({ text: 'abc', clients: { claude: true, codex: false } }),
  )
  expect(m.injectMcp).not.toHaveBeenCalled()
  w.unmount()
})

it('only injects the changed gateway after confirmation', async () => {
  vi.clearAllMocks()
  api.List.mockResolvedValue(new Catalog())
  const state: Record<string, boolean> = { claude: false, codex: false }
  m.fetchInjectionStatus.mockImplementation(async (c) => state[c])
  m.injectMcp.mockImplementation(async (c: string) => {
    state[c] = true
  })
  const w = mount(ClientSettings, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { RouterLink: true },
    },
  })
  const click = async (label: string) => {
    await w
      .findAll('button')
      .find((b) => b.text() === label)!
      .trigger('click')
    await flushPromises()
  }
  await flushPromises()
  await w.get('[aria-label="Claude Code"]').trigger('click')
  await click('查看变更')
  expect(m.injectMcp).not.toHaveBeenCalled()
  await click('确认写入')
  expect(m.injectMcp).toHaveBeenCalledExactlyOnceWith('claude')
  expect(api.Instructions).not.toHaveBeenCalled()
  expect(state.codex).toBe(false)
  w.unmount()
})
