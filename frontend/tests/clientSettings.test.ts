import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, expect, it, vi } from 'vitest'
import AppShell from '../src/components/shell/AppShell.vue'
import appRouter from '../src/router'
import { Catalog, Clients, Instructions, Plugin, Resource } from '../src/services/plugins'
import zh from '../src/locales/zh.json'

const gateway = vi.hoisted(() => ({
  fetchInjectionStatus: vi.fn(),
  injectMcp: vi.fn(),
  removeMcpInjection: vi.fn(),
}))
const api = vi.hoisted(() => ({ List: vi.fn(), Instructions: vi.fn() }))
vi.mock('../src/services/mcp', () => gateway)
vi.mock('../bindings/portico/internal/interfaces/wails/pluginsfacade', () => api)

beforeEach(() => {
  vi.resetAllMocks()
  api.List.mockResolvedValue(new Catalog())
  const state: Record<string, boolean> = { claude: false, codex: true }
  gateway.fetchInjectionStatus.mockImplementation(async (c: string) => state[c])
  gateway.injectMcp.mockImplementation(async (c: string) => {
    state[c] = true
  })
  gateway.removeMcpInjection.mockImplementation(async (c: string) => {
    state[c] = false
  })
})

function expectNoWrites() {
  expect(api.Instructions).not.toHaveBeenCalled()
  expect(gateway.injectMcp).not.toHaveBeenCalled()
  expect(gateway.removeMcpInjection).not.toHaveBeenCalled()
}

async function render(path: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: appRouter.options.routes.map((route) =>
      route.path === '/' || route.path === '/plugins'
        ? { path: route.path, component: { render: () => null } }
        : route,
    ),
  })
  await router.push(path)
  await router.isReady()
  const wrapper = mount(AppShell, {
    global: {
      plugins: [router, createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { QuickSwitchModal: true },
    },
  })
  await flushPromises()
  const button = (label: string) => {
    const match = wrapper.findAll('button').find((item) => item.text() === label)
    expect(match, label).toBeDefined()
    return match!
  }
  const click = async (label: string) => {
    await button(label).trigger('click')
    await flushPromises()
  }
  const toggle = (client: string) => wrapper.get(`[role=switch][aria-label="${client}"]`)
  const crumbs = () =>
    wrapper
      .get('.shell-crumb')
      .text()
      .split(/\s*\/\s*/)
  return { wrapper, route: router.currentRoute, button, click, toggle, crumbs }
}

it.each([
  ['/settings/clients?view=instructions', '/settings/clients/instructions'],
  ['/settings/clients', '/settings/clients'],
])('redirects legacy link %s to its new editor without writing', async (path, destination) => {
  const { wrapper, route } = await render(path)
  expect(route.value.fullPath).toBe(destination)
  expect(wrapper.find('textarea').exists()).toBe(destination.endsWith('/instructions'))
  expectNoWrites()
  wrapper.unmount()
})

it('drops a stale review URL on reload but keeps the source view and filter', async () => {
  const { wrapper, route } = await render('/plugins/access?view=mcp&source=official&review=1')
  expect(route.value.query).toEqual({ view: 'mcp', source: 'official' })
  expect(wrapper.findAll('[role=switch]')).toHaveLength(2)
  expect(wrapper.text()).not.toContain('确认写入')
  expectNoWrites()
  wrapper.unmount()
})

it('previews only the selected managed section, preserves edits and returns to the dashboard after confirmation', async () => {
  api.List.mockResolvedValue(new Catalog({ sections: { claude: 'old text', codex: 'private' } }))
  const { wrapper, route, click, toggle, crumbs } = await render('/instructions')
  expect(wrapper.get('.shell-nav-item.active').attributes('href')).toBe('/')
  expect(crumbs()).toEqual(['PORTICO', '工作台', '全局指令'])
  await wrapper.get('textarea').setValue('new text')
  await toggle('Claude Code').trigger('click')
  await click('查看变更')
  expect(route.value.query.review).toBe('1')
  expect(crumbs()).toEqual(['PORTICO', '工作台', '全局指令', '查看变更'])
  expect(wrapper.text()).toContain('CLAUDE.md')
  expect(wrapper.text()).not.toContain('AGENTS.md')
  expect(wrapper.text()).not.toContain('mcpServers.portico')
  expect(wrapper.text()).toContain('old text')
  expect(wrapper.text()).toContain('new text')
  expect(wrapper.text()).not.toContain('private')
  await click('返回编辑')
  expect(wrapper.get('textarea').element.value).toBe('new text')
  expect(toggle('Claude Code').attributes('aria-checked')).toBe('true')
  await click('查看变更')
  expectNoWrites()
  await click('确认写入')
  expect(api.Instructions).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({ text: 'new text', clients: { claude: true, codex: false } }),
  )
  expect(gateway.injectMcp).not.toHaveBeenCalled()
  expect(gateway.removeMcpInjection).not.toHaveBeenCalled()
  expect(gateway.fetchInjectionStatus).not.toHaveBeenCalled()
  expect(route.value.fullPath).toBe('/')
  wrapper.unmount()
})

it('blocks confirmation without selected clients or when the selected section is already up to date', async () => {
  api.List.mockResolvedValue(new Catalog({ sections: { codex: 'unchanged' } }))
  const { wrapper, button, click, toggle } = await render('/instructions')
  await wrapper.get('textarea').setValue('unchanged')
  await click('查看变更')
  expect(button('确认写入').attributes('disabled')).toBeDefined()
  expect(wrapper.text()).toContain(zh.plugins.noTargets)
  await click('返回编辑')
  await toggle('Codex').trigger('click')
  await wrapper.get('textarea').setValue('  ')
  await click('查看变更')
  expect(button('确认写入').attributes('disabled')).toBeDefined()
  expect(wrapper.text()).toContain(zh.plugins.empty_instructions)
  await click('返回编辑')
  await wrapper.get('textarea').setValue('unchanged')
  await click('查看变更')
  expect(button('确认写入').attributes('disabled')).toBeDefined()
  expect(wrapper.text()).toContain(zh.plugins.rulesUnchanged)
  expectNoWrites()
  wrapper.unmount()
})

it('shows local file status per client and flags a failed resource without changing access', async () => {
  const resources = [
    new Resource({
      id: 's',
      kind: 'skill',
      title: 'Code review',
      status: { claude: 'pending', codex: 'conflict' },
    }),
    new Resource({ id: 'm', kind: 'mcp', title: 'Docs', status: { claude: 'connected', codex: 'off' } }),
  ]
  api.List.mockResolvedValue(
    new Catalog({ plugins: [new Plugin({ resources })], sections: { claude: 'notes' } }),
  )
  const { wrapper } = await render('/plugins/access')
  const [claude, codex] = wrapper.findAll('.local')
  expect(claude.get('.cs-pill').text()).toBe(zh.plugins.synced)
  expect(claude.text()).toContain(zh.plugins.connected)
  expect(codex.get('.cs-pill').text()).toBe(zh.plugins.attention)
  expect(codex.text()).toContain(zh.plugins.unwritten)
  expect(codex.text()).not.toContain('Docs')
  expectNoWrites()
  wrapper.unmount()
})

it('allows retry after a gateway read error and prevents previewing an incomplete draft', async () => {
  gateway.fetchInjectionStatus.mockRejectedValueOnce(new Error('unavailable'))
  const { wrapper, click, button, toggle } = await render('/plugins/access')
  expect(button('查看变更').attributes('disabled')).toBeDefined()
  await click('重试')
  expect(wrapper.find('[role=alert]').exists()).toBe(false)
  expect(toggle('Codex').attributes('aria-checked')).toBe('true')
  expectNoWrites()
  wrapper.unmount()
})

it.each(['same', 'different'])(
  'compares both instruction targets when the previous text is %s',
  async (mode) => {
    const claude = 'context\nold text\nlast line'
    const codex = mode === 'same' ? claude : 'context\nother text\nlast line'
    api.List.mockResolvedValue(new Catalog({ sections: { claude, codex } }))
    const { wrapper, click, toggle } = await render('/instructions')
    await wrapper.get('textarea').setValue('context\nnew text\nlast line')
    await toggle('Claude Code').trigger('click')
    await toggle('Codex').trigger('click')
    await click('查看变更')
    expect(wrapper.text()).toContain('CLAUDE.md')
    expect(wrapper.text()).toContain('AGENTS.md')
    expect(wrapper.text()).toContain('old text')
    expect(wrapper.text().includes('other text')).toBe(mode === 'different')
    expect(wrapper.text().match(/new text/g)).toHaveLength(mode === 'same' ? 1 : 2)
    expectNoWrites()
    wrapper.unmount()
  },
)

it('discards instruction edits on cancel and returns to the dashboard without touching gateway configuration', async () => {
  const instructions = new Instructions({ clients: new Clients({ codex: true }), text: 'saved' })
  api.List.mockResolvedValue(new Catalog({ instructions, sections: { codex: 'saved' } }))
  const { wrapper, route, click, toggle } = await render('/instructions')
  expect(toggle('Codex').attributes('aria-checked')).toBe('true')
  await wrapper.get('textarea').setValue('discard me')
  await toggle('Claude Code').trigger('click')
  await click('取消')
  expect(route.value.fullPath).toBe('/')
  expect(instructions.text).toBe('saved')
  expect(instructions.clients.claude).toBe(false)
  expectNoWrites()
  wrapper.unmount()
})

it('keeps gateway previews isolated and cancels back to the original plugin view without writing', async () => {
  const { wrapper, route, click, toggle, button, crumbs } = await render(
    '/plugins/access?view=skill&source=third',
  )
  expect(wrapper.get('.shell-nav-item.active').attributes('href')).toBe('/plugins')
  expect(crumbs()).toEqual(['PORTICO', '插件管理', '接入与同步'])
  expect(wrapper.find('textarea').exists()).toBe(false)
  expect(wrapper.text()).toContain('~/.claude/skills/')
  expect(wrapper.text()).toContain('~/.codex/AGENTS.md')
  await click('查看变更')
  expect(button('确认写入').attributes('disabled')).toBeDefined()
  expect(wrapper.text()).toContain(zh.plugins.gatewayUnchanged)
  await click('返回编辑')
  await toggle('Codex').trigger('click')
  await click('查看变更')
  expect(crumbs()).toEqual(['PORTICO', '插件管理', '接入与同步', '查看变更'])
  expect(wrapper.text()).toContain('mcp_servers.portico')
  expect(wrapper.text()).not.toContain('mcpServers.portico')
  expect(wrapper.text()).not.toContain('AGENTS.md')
  expect(wrapper.text()).not.toContain('CLAUDE.md')
  await click('返回编辑')
  expect(toggle('Codex').attributes('aria-checked')).toBe('false')
  await click('取消')
  expect(route.value.path).toBe('/plugins')
  expect(route.value.query).toEqual({ view: 'skill', source: 'third' })
  expectNoWrites()
  wrapper.unmount()
})

it.each([
  ['Claude Code', 'claude', gateway.injectMcp, gateway.removeMcpInjection],
  ['Codex', 'codex', gateway.removeMcpInjection, gateway.injectMcp],
] as const)(
  'only changes %s gateway after confirmation and returns to MCP',
  async (label, client, write, other) => {
    const { wrapper, route, click, toggle } = await render('/plugins/access?view=mcp&source=third')
    await toggle(label).trigger('click')
    await click('查看变更')
    expectNoWrites()
    await click('确认写入')
    expect(write).toHaveBeenCalledExactlyOnceWith(client)
    expect(other).not.toHaveBeenCalled()
    expect(api.Instructions).not.toHaveBeenCalled()
    expect(route.value.path).toBe('/plugins')
    expect(route.value.query).toEqual({ view: 'mcp', source: 'third' })
    wrapper.unmount()
  },
)

it('rejects writing instructions if the selected managed section changed after preview', async () => {
  const { wrapper, route, click, toggle } = await render('/instructions')
  await wrapper.get('textarea').setValue('draft')
  await toggle('Codex').trigger('click')
  await click('查看变更')
  api.List.mockResolvedValue(new Catalog({ sections: { codex: 'changed externally' } }))
  await click('确认写入')
  expect(wrapper.get('[role=alert]').text()).toBeTruthy()
  expect(route.value.path).toBe('/instructions')
  expectNoWrites()
  wrapper.unmount()
})

it('rejects gateway changes if the local entry changed after preview', async () => {
  const { wrapper, route, click, toggle } = await render('/plugins/access')
  await toggle('Claude Code').trigger('click')
  await click('查看变更')
  gateway.fetchInjectionStatus.mockResolvedValue(true)
  await click('确认写入')
  expect(wrapper.get('[role=alert]').text()).toBeTruthy()
  expect(route.value.path).toBe('/plugins/access')
  expectNoWrites()
  wrapper.unmount()
})

it('keeps settings access and global instruction previews separate', async () => {
  const { wrapper, click, toggle, crumbs } = await render('/settings/clients')
  expect(crumbs()).toEqual(['PORTICO', '设置', '客户端配置'])
  await toggle('Claude Code').trigger('click')
  await click('全局指令')
  expect(wrapper.find('textarea').exists()).toBe(true)
  await click('接入与同步')
  expect(toggle('Claude Code').attributes('aria-checked')).toBe('false')
  expectNoWrites()
  wrapper.unmount()
})
