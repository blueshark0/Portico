import { describe, expect, it } from 'vitest'
import {
  applyCandidate,
  customPriceToForm,
  derivedCachePlaceholder,
  emptyModelPriceForm,
  validateModelPriceForm,
  zeroModelPriceForm,
} from '../src/components/Pricing/modelPriceForm'

const t = ((key: string, named?: Record<string, unknown>) => (named ? `${key}:${JSON.stringify(named)}` : key)) as never

describe('validateModelPriceForm', () => {
  it('requires a model, input and output, and leaves empty cache prices as derived', () => {
    const { errors, price } = validateModelPriceForm({ model: ' kimi-for-coding ', input: '2', output: '8', cacheRead: '', cacheWrite: '' }, t)
    expect(errors).toEqual({})
    expect(price).toEqual({
      model: 'kimi-for-coding',
      input_per_mtok: 2,
      output_per_mtok: 8,
      cache_read_per_mtok: null,
      cache_write_per_mtok: null,
      updated_at: '',
    })
  })

  it('keeps an explicit 0 and reports invalid or missing values', () => {
    expect(validateModelPriceForm(zeroModelPriceForm(emptyModelPriceForm('m')), t).price).toMatchObject({
      input_per_mtok: 0,
      output_per_mtok: 0,
      cache_read_per_mtok: 0,
      cache_write_per_mtok: 0,
    })
    const { errors, price } = validateModelPriceForm({ model: '', input: '', output: '-1', cacheRead: 'abc', cacheWrite: '10001' }, t)
    expect(price).toBeNull()
    expect(errors).toEqual({
      model: 'modelPricing.errors.modelRequired',
      input: 'modelPricing.errors.required',
      output: 'modelPricing.errors.invalid',
      cacheRead: 'modelPricing.errors.invalid',
      cacheWrite: 'modelPricing.errors.invalid',
    })
  })
})

describe('form conversions', () => {
  it('round-trips a saved custom price', () => {
    expect(customPriceToForm({
      model: 'glm-5.1',
      input_per_mtok: 1.4,
      output_per_mtok: 4.4,
      cache_read_per_mtok: 0.26,
      cache_write_per_mtok: null,
      updated_at: '',
    })).toEqual({ model: 'glm-5.1', input: '1.4', output: '4.4', cacheRead: '0.26', cacheWrite: '' })
  })

  // 参照只预填数值；与推算结果相同的缓存价留空，保持「留空即推算」。
  it('prefills from a candidate and leaves derived cache prices empty', () => {
    const form = applyCandidate(emptyModelPriceForm('MiniMax-M2.7-highspeed'), {
      key: 'minimax/MiniMax-M2.7',
      provider: 'minimax',
      input_per_mtok: 0.3,
      output_per_mtok: 1.2,
      cache_read_per_mtok: 0.03,
      cache_write_per_mtok: 0.5,
    })
    expect(form).toEqual({ model: 'MiniMax-M2.7-highspeed', input: '0.3', output: '1.2', cacheRead: '', cacheWrite: '0.5' })
  })

  it('shows the derived cache price once the input price is valid', () => {
    expect(derivedCachePlaceholder(emptyModelPriceForm(), 0.1, t)).toBe('modelPricing.dialog.derivedPlaceholder:{"factor":0.1}')
    expect(derivedCachePlaceholder({ ...emptyModelPriceForm(), input: '3' }, 1.25, t))
      .toBe('modelPricing.dialog.derivedValue:{"factor":1.25,"value":3.75}')
  })
})
