import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it, vi } from 'vitest'
import SkillsPage from '../src/components/Skills/Index.vue'
import { Catalog } from '../src/services/skills'
import en from '../src/locales/en.json'
import zh from '../src/locales/zh.json'

const api = vi.hoisted(() => ({ List: vi.fn(), Preview: vi.fn(), Apply: vi.fn(), ChooseDirectory: vi.fn() }))
vi.mock('../bindings/portico/internal/interfaces/wails/skillsfacade', () => api)
vi.mock('../src/utils/toast', () => ({ showToast: vi.fn() }))
const both = { claude: true, codex: true }

describe('Skills', () => {
  it('keeps the locale keys in sync', () =>
    expect(Object.keys(en.skills).sort()).toEqual(Object.keys(zh.skills).sort()))
  it('requires a reviewed snapshot and sends per-client selections for the plugin', async () => {
    const fixture = {
      id: 'demo',
      kind: 'clone',
      location: '/local/demo',
      branch: 'dev',
      revision: 'abc1234',
      markets: [],
      skills: ['a', 'b'].map((name) => ({
        name,
        title: name,
        description: 'demo',
        version: '1',
        plugin: 'dev',
        clients: { ...both },
        supported: both,
        files: ['SKILL.md'],
      })),
    }
    api.List.mockResolvedValue(new Catalog())
    api.Preview.mockResolvedValue({ token: 'reviewed', source: fixture, changed: true, diff: '' })
    api.ChooseDirectory.mockResolvedValue('/local/demo')
    const wrapper = mount(SkillsPage, {
      global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })] },
    })
    await flushPromises()
    async function click(text: string) {
      const button = wrapper.findAll('button').find((b) => b.text().includes(text))
      expect(button).toBeDefined()
      await button!.trigger('click')
      await flushPromises()
    }
    await click('Import skills')
    await click('Local folder')
    await click('Browse')
    expect(wrapper.text()).toContain('abc1234')
    expect(api.Apply).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.findAll('.sk-group')).toHaveLength(1)
    await wrapper.get('input[aria-label="dev Codex"]').setValue(false)
    await click('Import selected')
    expect(api.Apply).toHaveBeenCalledWith('reviewed', {
      a: { claude: true, codex: false },
      b: { claude: true, codex: false },
    })
    wrapper.unmount()
  })
})
