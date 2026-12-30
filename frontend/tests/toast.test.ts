import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '../src/utils/i18n'
import { showToast } from '../src/utils/toast'

// 模拟 DOM 不播放 CSS 过渡，提示的实际可见性需在浏览器中核对。
const toasts = () => Array.from(document.querySelectorAll<HTMLElement>('.cs-toast'))
const container = () => document.querySelector('.cs-toast-container')

beforeAll(() => {
  i18n.global.setLocaleMessage('zh', { common: { toast: { success: '成功', error: '失败' } } })
  i18n.global.locale.value = 'zh'
})

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'] })
})

afterEach(() => {
  vi.runOnlyPendingTimers()
  vi.useRealTimers()
  document.body.innerHTML = ''
})

describe('showToast', () => {
  it('shows a card with the default success tag and the message', () => {
    showToast('配置已保存')

    const [toast] = toasts()
    expect(toasts()).toHaveLength(1)
    expect(toast.getAttribute('role')).toBe('status')
    const tag = toast.querySelector('.cs-toast-tag')
    expect(tag?.classList.contains('cs-pill--success')).toBe(true)
    expect(tag?.textContent).toBe('成功')
    expect(toast.querySelector('.cs-toast-message')?.textContent).toBe('配置已保存')

    vi.advanceTimersByTime(16)
    expect(toast.classList.contains('cs-toast-visible')).toBe(true)
    expect(toast.className).not.toContain('mac-toast')
  })

  it('removes a success toast after 2.4 s even when no transition runs', () => {
    showToast('配置已保存')
    const [toast] = toasts()

    vi.advanceTimersByTime(2399)
    expect(toast.classList.contains('cs-toast-hide')).toBe(false)
    vi.advanceTimersByTime(1)
    expect(toast.classList.contains('cs-toast-hide')).toBe(true)
    expect(toast.classList.contains('cs-toast-visible')).toBe(false)

    vi.advanceTimersByTime(300)
    expect(toast.isConnected).toBe(false)
    expect(container()).toBeNull()
  })

  it('keeps an error toast for 4 s with an alert role and a danger tag', () => {
    showToast('保存失败：网络不可用', 'error')
    const [toast] = toasts()
    const tag = toast.querySelector('.cs-toast-tag')
    expect(toast.getAttribute('role')).toBe('alert')
    expect(tag?.classList.contains('cs-pill--danger')).toBe(true)
    expect(tag?.textContent).toBe('失败')

    vi.advanceTimersByTime(3999)
    expect(toast.classList.contains('cs-toast-hide')).toBe(false)
    vi.advanceTimersByTime(1)
    expect(toast.classList.contains('cs-toast-hide')).toBe(true)
    vi.advanceTimersByTime(300)
    expect(toast.isConnected).toBe(false)
  })

  it('uses a custom tag when one is given', () => {
    showToast('已切换至「团队额度」', 'success', { tag: '已应用' })
    expect(toasts()[0].querySelector('.cs-toast-tag')?.textContent).toBe('已应用')
  })

  it('removes the toast as soon as its hide transition ends', () => {
    showToast('配置已保存')
    const [toast] = toasts()
    vi.advanceTimersByTime(2400)
    toast.dispatchEvent(new Event('transitionend'))
    expect(toast.isConnected).toBe(false)
  })

  it('keeps at most three toasts and dismisses the oldest first', () => {
    for (const message of ['一', '二', '三', '四']) showToast(message)

    const [oldest, ...rest] = toasts()
    expect(oldest.classList.contains('cs-toast-hide')).toBe(true)
    expect(rest.every((toast) => !toast.classList.contains('cs-toast-hide'))).toBe(true)

    vi.advanceTimersByTime(300)
    expect(toasts().map((toast) => toast.querySelector('.cs-toast-message')?.textContent)).toEqual(['二', '三', '四'])
  })

  it('ignores empty messages', () => {
    showToast('')
    expect(container()).toBeNull()
  })
})

it('keeps the toast mounted through its longest CSS transition when no event fires', () => {
  const style = document.createElement('style')
  style.textContent = readFileSync(resolve(import.meta.dirname, '../src/styles/cs.css'), 'utf8')
  document.head.appendChild(style)
  try {
    showToast('配置已保存')
    const [toast] = toasts()
    vi.advanceTimersToNextFrame()
    vi.advanceTimersToNextTimer()
    expect(toast.classList.contains('cs-toast-hide')).toBe(true)

    const transitions = getComputedStyle(toast).transition.split(',')
    const endTimes = transitions.map((transition) =>
      Array.from(transition.matchAll(/([\d.]+)(ms|s)\b/g), ([, value, unit]) => Number(value) * (unit === 's' ? 1000 : 1))
        .reduce((duration, delay) => duration + delay, 0),
    )
    const longest = Math.max(...endTimes)
    expect(longest).toBeGreaterThan(0)
    vi.advanceTimersByTime(Math.ceil(longest))
    expect(toast.isConnected).toBe(true)
    vi.advanceTimersToNextTimer()
    expect(toast.isConnected).toBe(false)
  } finally {
    style.remove()
  }
})
