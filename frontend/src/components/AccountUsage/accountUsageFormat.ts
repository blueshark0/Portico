import type {
  AccountUsageCounterMetric,
  AccountUsageRatioMetric,
} from '../../services/accountUsage'
import type { TranslateFn } from '../../types/i18n'
import { padDatePart, parseDateTime } from '../../utils/dateTime'

export type AccountUsageMetric = AccountUsageRatioMetric | AccountUsageCounterMetric

export const clampUsedRatio = (value: number) => Math.max(0, Math.min(1, value))

export const formatUsagePercent = (ratio: number, locale: string) =>
  new Intl.NumberFormat(locale, {
    style: 'percent',
    maximumFractionDigits: 2,
  }).format(clampUsedRatio(ratio))

export const formatUsageCount = (value: number | null | undefined, locale: string) => {
  if (value === null || value === undefined || !Number.isFinite(value)) return '--'
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(value)
}

export const formatAccountUsageTime = (value: string | undefined) => {
  const date = parseDateTime(value)
  return date ? `${padDatePart(date.getHours())}:${padDatePart(date.getMinutes())}` : '--'
}

const sameLocalDay = (left: Date, right: Date) =>
  left.getFullYear() === right.getFullYear() &&
  left.getMonth() === right.getMonth() &&
  left.getDate() === right.getDate()

export const formatResetAbsoluteTime = (value: string | undefined, now: number) => {
  const date = parseDateTime(value)
  if (!date) return ''
  const current = new Date(now)
  const time = `${padDatePart(date.getHours())}:${padDatePart(date.getMinutes())}`
  if (sameLocalDay(date, current)) return time
  const monthDay = `${padDatePart(date.getMonth() + 1)}/${padDatePart(date.getDate())}`
  return date.getFullYear() === current.getFullYear()
    ? `${monthDay} ${time}`
    : `${date.getFullYear()}/${monthDay} ${time}`
}

export const formatResetCountdown = (value: string | undefined, now: number, t: TranslateFn) => {
  const date = parseDateTime(value)
  if (!date) return t('accountUsage.resetUnknown')
  const seconds = Math.floor((date.getTime() - now) / 1000)
  if (seconds <= 0) return t('accountUsage.resetSoon')
  const minutes = Math.floor(seconds / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)
  if (days > 0) return t('accountUsage.resetInDays', { days, hours: hours % 24 })
  if (hours > 0) return t('accountUsage.resetInHours', { hours, minutes: minutes % 60 })
  return t('accountUsage.resetInMinutes', { minutes })
}

export const formatResetMeta = (value: string | undefined, now: number, t: TranslateFn) => {
  const countdown = formatResetCountdown(value, now, t)
  const absolute = formatResetAbsoluteTime(value, now)
  return absolute ? t('accountUsage.resetMeta', { countdown, time: absolute }) : countdown
}

export const formatAccountUsageWindow = (
  duration: number | undefined,
  timeUnit: string | undefined,
  locale: string,
  t: TranslateFn,
) => {
  if (!duration || duration <= 0 || !timeUnit) return ''
  const unit = timeUnit.toUpperCase()
  const durationText = new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(duration)
  const units: Record<string, string> = {
    SECOND: duration === 1 ? 'second' : 'seconds',
    MINUTE: duration === 1 ? 'minute' : 'minutes',
    HOUR: duration === 1 ? 'hour' : 'hours',
    DAY: duration === 1 ? 'day' : 'days',
  }
  const key = units[unit]
  const unitText = key ? t(`accountUsage.duration.${key}`) : unit.toLowerCase()
  return t('accountUsage.windowValue', { duration: durationText, unit: unitText })
}

export const accountUsageMetricLabel = (metric: AccountUsageMetric, locale: string, t: TranslateFn) => {
  const ratioKeys: Record<string, string> = {
    window_5h: 'window5h',
    window_7d: 'window7d',
    month_total: 'monthTotal',
    month_code: 'monthCode',
  }
  const ratioKey = ratioKeys[metric.id]
  if (ratioKey) return t(`accountUsage.metrics.${ratioKey}`)
  if (metric.id === 'legacy_count') return t('accountUsage.metrics.legacyCount')
  if (metric.id === 'request_count') {
    const counter = metric as AccountUsageCounterMetric
    const window = formatAccountUsageWindow(counter.windowDuration, counter.windowTimeUnit, locale, t)
    return window
      ? t('accountUsage.metrics.requestCountWindow', { window })
      : t('accountUsage.metrics.requestCount')
  }
  return metric.id
}

export const accountUsageSummaryLabel = (metric: AccountUsageMetric, locale: string, t: TranslateFn) => {
  const keys: Record<string, string> = {
    window_5h: 'window5h',
    window_7d: 'window7d',
    month_total: 'monthTotal',
    month_code: 'monthCode',
    request_count: 'requestCount',
    legacy_count: 'legacyCount',
  }
  const key = keys[metric.id]
  return key ? t(`accountUsage.summaries.${key}`) : accountUsageMetricLabel(metric, locale, t)
}

const accountUsageErrorKeys = new Set([
  'unsupported_provider',
  'provider_not_found',
  'no_api_key',
  'subscription_unavailable',
  'rate_limited',
  'timeout',
  'network',
  'upstream',
  'invalid_response',
  'query_failed',
])

export const accountUsageErrorMessage = (code: string, t: TranslateFn) =>
  t(`accountUsage.errors.${accountUsageErrorKeys.has(code) ? code : 'query_failed'}`)
