const SCHEME_PATTERN = /^[a-z][a-z0-9+.-]*:\/\//i

export const normalizeWebUrl = (raw: string): string => {
  const value = raw.trim()
  if (!value) return ''
  return SCHEME_PATTERN.test(value) ? value : `https://${value}`
}

// URL 解析后国际化域名已转为 Punycode，IPv6 地址仍带方括号。
const HOST_PATTERN = /^(?:[a-z0-9_-]+\.)*[a-z0-9_-]+$|^\[[0-9a-f:.]+\]$/i

export const parseWebUrl = (value: string): URL | null => {
  // URL 解析器可能自动转义空格，先检查原始输入，再校验解析后的主机名。
  if (/\s/.test(value)) return null
  try {
    const url = new URL(value)
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
    if (!HOST_PATTERN.test(url.hostname)) return null
    return url
  } catch {
    return null
  }
}

export const isWebUrl = (value: string): boolean => parseWebUrl(value) !== null
