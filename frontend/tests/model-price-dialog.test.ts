import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ModelPriceDialog from '../src/components/Pricing/ModelPriceDialog.vue'
import en from '../src/locales/en.json'

const api = vi.hoisted(() => ({
  saveCustomPrice: vi.fn(),
  deleteCustomPrice: vi.fn(),
  searchPricingModels: vi.fn(),
}))
vi.mock('../src/services/pricing', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../src/services/pricing')>()),
  ...api,
}))
const toast = vi.hoisted(() => ({ showToast: vi.fn() }))
vi.mock('../src/utils/toast', () => toast)

const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
let wrapper: VueWrapper | undefined

const mountDialog = (props: Record<string, unknown> = {}) => {
  wrapper = mount(ModelPriceDialog, {
    props: { open: true, model: 'kimi-for-coding', status: 'none', ...props },
    global: { plugins: [i18n] },
    attachTo: document.body,
  })
  return wrapper
}
const input = (id: string) => document.body.querySelector<HTMLInputElement>(`#${id}`)!
const typeInto = async (id: string, value: string) => {
  const el = input(id)
  el.value = value
  el.dispatchEvent(new Event('input'))
  await flushPromises()
}
const button = (text: string) =>
  Array.from(document.body.querySelectorAll<HTMLButtonElement>('button')).find((el) => el.textContent?.trim() === text)!

beforeEach(() => {
  vi.clearAllMocks()
  api.saveCustomPrice.mockImplementation(async (price) => ({ ...price, updated_at: '2026-12-11 08:00:00' }))
  api.deleteCustomPrice.mockResolvedValue(undefined)
  api.searchPricingModels.mockResolvedValue([])
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('ModelPriceDialog', () => {
  it('saves a price for the given model and leaves empty cache prices derived', async () => {
    const dialog = mountDialog()
    expect(input('mpd-model').readOnly).toBe(true)
    expect(document.body.textContent).toContain('Unpriced')
    await typeInto('mpd-input', '2')
    await typeInto('mpd-output', '8')
    expect(input('mpd-cacheRead').placeholder).toBe('Input × 0.1 (0.2)')

    button('Save price').click()
    await flushPromises()
    expect(api.saveCustomPrice).toHaveBeenCalledWith({
      model: 'kimi-for-coding',
      input_per_mtok: 2,
      output_per_mtok: 8,
      cache_read_per_mtok: null,
      cache_write_per_mtok: null,
      updated_at: '',
    })
    expect(toast.showToast).toHaveBeenCalledWith(expect.stringContaining('kimi-for-coding'), 'success', { tag: 'Saved' })
    expect(dialog.emitted('saved')?.[0]?.[0]).toMatchObject({ model: 'kimi-for-coding' })
  })

  it('blocks saving until the required prices are valid', async () => {
    mountDialog()
    await typeInto('mpd-output', '-1')
    button('Save price').click()
    await flushPromises()
    expect(api.saveCustomPrice).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('Enter a price')
    expect(document.body.textContent).toContain('Enter a number between 0 and 10000')
    expect(input('mpd-output').getAttribute('aria-invalid')).toBe('true')
  })

  it('sets every price to $0 for subscription plans', async () => {
    mountDialog()
    button('Set to $0 (plan)').click()
    await flushPromises()
    button('Save price').click()
    await flushPromises()
    expect(api.saveCustomPrice).toHaveBeenCalledWith(expect.objectContaining({
      input_per_mtok: 0,
      output_per_mtok: 0,
      cache_read_per_mtok: 0,
      cache_write_per_mtok: 0,
    }))
  })

  it('prefills numbers from a referenced price table entry', async () => {
    vi.useFakeTimers()
    api.searchPricingModels.mockResolvedValue([{
      key: 'minimax/MiniMax-M2.7',
      provider: 'minimax',
      input_per_mtok: 0.3,
      output_per_mtok: 1.2,
      cache_read_per_mtok: 0.03,
      cache_write_per_mtok: 0.375,
    }])
    mountDialog({ model: 'MiniMax-M2.7-highspeed' })
    await typeInto('mpd-reference', 'minimax-m2.7')
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(api.searchPricingModels).toHaveBeenCalledWith('minimax-m2.7')
    const candidate = document.body.querySelector<HTMLButtonElement>('.mpd-candidate')!
    expect(candidate.textContent).toContain('Input $0.3 · Output $1.2')
    candidate.click()
    await flushPromises()
    expect(input('mpd-model').value).toBe('MiniMax-M2.7-highspeed')
    expect([input('mpd-input').value, input('mpd-output').value, input('mpd-cacheRead').value, input('mpd-cacheWrite').value])
      .toEqual(['0.3', '1.2', '', ''])
  })

  it('asks for a second click before deleting a custom price', async () => {
    const dialog = mountDialog({
      status: 'custom',
      price: { model: 'kimi-for-coding', input_per_mtok: 0, output_per_mtok: 0, cache_read_per_mtok: 0, cache_write_per_mtok: 0, updated_at: '' },
    })
    expect(input('mpd-input').value).toBe('0')
    button('Delete custom price').click()
    await flushPromises()
    expect(api.deleteCustomPrice).not.toHaveBeenCalled()
    button('Confirm delete').click()
    await flushPromises()
    expect(api.deleteCustomPrice).toHaveBeenCalledWith('kimi-for-coding')
    expect(dialog.emitted('deleted')?.[0]).toEqual(['kimi-for-coding'])
  })
})
