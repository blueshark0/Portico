import type { CustomPrice, PricingCandidate } from '../../services/pricing'
import type { TranslateFn } from '../../types/i18n'

// 与后端 MaxPricePerMTok 一致：挡住多打几个零的误输入。
export const MAX_PRICE_PER_MTOK = 10000
// 缓存价留空时按输入价推算，与后端一致。
export const CACHE_READ_FACTOR = 0.1
export const CACHE_WRITE_FACTOR = 1.25

// 表单里的价格都是美元 / 百万 token 的字符串，空串表示留空。
export type ModelPriceForm = {
  model: string
  input: string
  output: string
  cacheRead: string
  cacheWrite: string
}

export type ModelPriceErrors = Partial<Record<keyof ModelPriceForm, string>>

export const roundPrice = (value: number) => Math.round(value * 1_000_000) / 1_000_000

const formatPrice = (value: number | null | undefined) =>
  value === null || value === undefined ? '' : String(roundPrice(value))

export const emptyModelPriceForm = (model = ''): ModelPriceForm => ({
  model,
  input: '',
  output: '',
  cacheRead: '',
  cacheWrite: '',
})

export const customPriceToForm = (price: CustomPrice): ModelPriceForm => ({
  model: price.model,
  input: formatPrice(price.input_per_mtok),
  output: formatPrice(price.output_per_mtok),
  cacheRead: formatPrice(price.cache_read_per_mtok),
  cacheWrite: formatPrice(price.cache_write_per_mtok),
})

const sameAsDerived = (value: number, input: number, factor: number) =>
  Math.abs(value - input * factor) <= Math.max(1e-9, Math.abs(input * factor) * 1e-6)

// 参照价格表条目只预填数值。缓存价与按输入价推算的结果相同时留空，保持「留空即推算」。
export const applyCandidate = (form: ModelPriceForm, candidate: PricingCandidate): ModelPriceForm => ({
  ...form,
  input: formatPrice(candidate.input_per_mtok),
  output: formatPrice(candidate.output_per_mtok),
  cacheRead: sameAsDerived(candidate.cache_read_per_mtok, candidate.input_per_mtok, CACHE_READ_FACTOR)
    ? ''
    : formatPrice(candidate.cache_read_per_mtok),
  cacheWrite: sameAsDerived(candidate.cache_write_per_mtok, candidate.input_per_mtok, CACHE_WRITE_FACTOR)
    ? ''
    : formatPrice(candidate.cache_write_per_mtok),
})

// 订阅套餐内的模型计为 $0：四项都显式填 0。
export const zeroModelPriceForm = (form: ModelPriceForm): ModelPriceForm => ({
  ...form,
  input: '0',
  output: '0',
  cacheRead: '0',
  cacheWrite: '0',
})

type ParsedPrice = { value: number | null; invalid: boolean }

const parsePrice = (raw: string): ParsedPrice => {
  const text = raw.trim()
  if (!text) return { value: null, invalid: false }
  const value = Number(text)
  if (!Number.isFinite(value) || value < 0 || value > MAX_PRICE_PER_MTOK) return { value: null, invalid: true }
  return { value, invalid: false }
}

// 输入、输出必填；缓存价可留空（按输入价推算）。全部合法时返回待保存的价格。
export const validateModelPriceForm = (form: ModelPriceForm, t: TranslateFn): { errors: ModelPriceErrors; price: CustomPrice | null } => {
  const errors: ModelPriceErrors = {}
  const model = form.model.trim()
  if (!model) errors.model = t('modelPricing.errors.modelRequired')

  const parsed = {
    input: parsePrice(form.input),
    output: parsePrice(form.output),
    cacheRead: parsePrice(form.cacheRead),
    cacheWrite: parsePrice(form.cacheWrite),
  }
  for (const field of ['input', 'output'] as const) {
    if (parsed[field].invalid) errors[field] = t('modelPricing.errors.invalid')
    else if (parsed[field].value === null) errors[field] = t('modelPricing.errors.required')
  }
  for (const field of ['cacheRead', 'cacheWrite'] as const) {
    if (parsed[field].invalid) errors[field] = t('modelPricing.errors.invalid')
  }
  if (Object.keys(errors).length > 0) return { errors, price: null }
  return {
    errors,
    price: {
      model,
      input_per_mtok: parsed.input.value ?? 0,
      output_per_mtok: parsed.output.value ?? 0,
      cache_read_per_mtok: parsed.cacheRead.value,
      cache_write_per_mtok: parsed.cacheWrite.value,
      updated_at: '',
    },
  }
}

// 缓存价输入框的占位符：显示推算规则，输入价有效时附上推算结果。
export const derivedCachePlaceholder = (form: ModelPriceForm, factor: number, t: TranslateFn) => {
  const input = parsePrice(form.input)
  if (input.invalid || input.value === null) return t('modelPricing.dialog.derivedPlaceholder', { factor })
  return t('modelPricing.dialog.derivedValue', { factor, value: roundPrice(input.value * factor) })
}
