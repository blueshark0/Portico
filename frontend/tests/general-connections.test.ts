import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import General from '../src/components/General/Index.vue'
import zh from '../src/locales/zh.json'

const routing = vi.hoisted(() => ({
  fetchAppPreferences: vi.fn().mockResolvedValue({ proxy_enabled: false }),
  saveAppPreferences: vi.fn(),
  resetUpstreamConnections: vi.fn(),
}))
vi.mock('../src/services/routing', () => routing)
const toast = vi.hoisted(() => ({ showToast: vi.fn() }))
vi.mock('../src/utils/toast', () => toast)

let page: VueWrapper
beforeEach(async () => {
  vi.clearAllMocks()
  page = mount(General, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { LanguageSwitcher: true, ThemeSetting: true, ModelPricingSection: true, WebDavSyncSection: true },
    },
  })
  await flushPromises()
})
afterEach(() => page.unmount())

describe('重置上游连接', () => {
  it('关闭代理时仍可重置，等待期间防止重复提交，不保存偏好', async () => {
    let finish!: () => void
    routing.resetUpstreamConnections.mockReturnValueOnce(new Promise<void>((resolve) => { finish = resolve }))
    expect(page.find('.settings-proxy').exists()).toBe(false)
    const button = page.get('.settings-rows button')
    expect(button.text()).toBe('重置连接')
    await button.trigger('click')
    expect(button.attributes('disabled')).toBeDefined()
    await button.trigger('click')
    expect(routing.resetUpstreamConnections).toHaveBeenCalledTimes(1)
    expect(toast.showToast).not.toHaveBeenCalled()

    finish()
    await flushPromises()
    expect(button.attributes('disabled')).toBeUndefined()
    expect(toast.showToast).toHaveBeenCalledWith(zh.settingsPage.connectionsReset)
    expect(routing.saveAppPreferences).not.toHaveBeenCalled()
  })

  it('重置失败时只显示错误，并允许重试', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    routing.resetUpstreamConnections.mockRejectedValueOnce(new Error(''))
    const button = page.get('.settings-rows button')
    await button.trigger('click')
    await flushPromises()
    expect(toast.showToast).toHaveBeenCalledTimes(1)
    expect(toast.showToast).toHaveBeenCalledWith(zh.settingsPage.resetConnectionsFailed, 'error')
    expect(button.attributes('disabled')).toBeUndefined()
  })
})
