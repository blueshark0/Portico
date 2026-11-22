import { describe, expect, it } from 'vitest'
import {
  formatDateTime,
  formatLocalDate,
  formatLocalDateTime,
  formatLocalTime,
} from '../src/utils/dateTime'

describe('request log local date and time formatting', () => {
  it('treats request timestamps without an offset as UTC before formatting locally', () => {
    const value = '2026-11-19 18:38:32'
    const parsedAsUTC = new Date(Date.UTC(2026, 10, 19, 18, 38, 32))
    const localDateTime = formatDateTime(parsedAsUTC)

    expect(formatLocalDateTime(value)).toBe(localDateTime)
    expect(formatLocalDate(value)).toBe(localDateTime.slice(0, 10))
    expect(formatLocalTime(value)).toBe(localDateTime.slice(11))
  })

  it('does not invent a date or time for invalid input', () => {
    expect(formatLocalDate('not-a-date')).toBe('')
    expect(formatLocalTime('not-a-date')).toBe('not-a-date')
    expect(formatLocalDateTime('not-a-date')).toBe('not-a-date')
    expect(formatLocalDate(undefined)).toBe('')
    expect(formatLocalTime(undefined)).toBe('')
  })
})
