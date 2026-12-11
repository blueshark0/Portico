import { beforeEach, describe, expect, it, vi } from 'vitest'

const runtime = vi.hoisted(() => ({ OpenURL: vi.fn() }))
vi.mock('@wailsio/runtime', () => ({ Browser: { OpenURL: runtime.OpenURL } }))

import { isWebUrl, normalizeWebUrl, parseWebUrl } from '../src/utils/externalUrl'
import { openExternal } from '../src/utils/openExternal'

beforeEach(() => {
  runtime.OpenURL.mockReset()
  runtime.OpenURL.mockResolvedValue(undefined)
})

describe('normalizeWebUrl', () => {
  it('adds https:// when the scheme is missing', () => {
    expect(normalizeWebUrl('  console.anthropic.com ')).toBe('https://console.anthropic.com')
    expect(normalizeWebUrl('localhost:8080/docs')).toBe('https://localhost:8080/docs')
  })

  it('keeps explicit schemes and empty values', () => {
    expect(normalizeWebUrl('http://example.com')).toBe('http://example.com')
    expect(normalizeWebUrl('ftp://example.com')).toBe('ftp://example.com')
    expect(normalizeWebUrl('   ')).toBe('')
  })
})

describe('isWebUrl', () => {
  it('accepts http(s) addresses with a host', () => {
    expect(parseWebUrl('https://platform.moonshot.cn/console')?.host).toBe('platform.moonshot.cn')
    expect(isWebUrl('http://127.0.0.1:18100')).toBe(true)
    expect(isWebUrl('http://[::1]:8080/')).toBe(true)
    expect(isWebUrl('https://例子.测试/')).toBe(true)
  })

  // Chromium 会把主机名里的空格转义成 %20 而不报错，这两种写法都必须被拒绝。
  it.each([
    'javascript:alert(1)',
    'file:///etc/passwd',
    'ftp://example.com',
    'https://console anthropic.com',
    'https://console%20anthropic.com',
    'https://example.com/a b',
    'https://',
    'not a url',
  ])('rejects %s', (value) => {
    expect(isWebUrl(value)).toBe(false)
  })

  it('still rejects a javascript: value after https:// is prepended', () => {
    expect(isWebUrl(normalizeWebUrl('javascript:alert(1)'))).toBe(false)
  })
})

describe('openExternal', () => {
  it('opens http(s) addresses through the Wails runtime', async () => {
    await openExternal('https://console.anthropic.com')
    expect(runtime.OpenURL).toHaveBeenCalledWith('https://console.anthropic.com/')
  })

  it('rejects other addresses without falling back to window.open', async () => {
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    await expect(openExternal('javascript:alert(1)')).rejects.toThrow()
    expect(runtime.OpenURL).not.toHaveBeenCalled()
    expect(open).not.toHaveBeenCalled()
  })

  it('surfaces runtime failures instead of opening inside the WebView', async () => {
    runtime.OpenURL.mockRejectedValue(new Error('denied'))
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    await expect(openExternal('https://example.com')).rejects.toThrow('denied')
    expect(open).not.toHaveBeenCalled()
  })
})
