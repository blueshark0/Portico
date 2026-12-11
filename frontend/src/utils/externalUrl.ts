// 用户填写的外部网址（如供应商官网）：补全协议、校验与展示。

const SCHEME_PATTERN = /^[a-z][a-z0-9+.-]*:\/\//i

/** 去掉首尾空白；没写协议时补全 https://。空串原样返回。 */
export const normalizeWebUrl = (raw: string): string => {
  const value = raw.trim()
  if (!value) return ''
  return SCHEME_PATTERN.test(value) ? value : `https://${value}`
}

// 解析后的主机名：域名标签（IDN 已转成 punycode）、IPv4，或方括号包住的 IPv6。
const HOST_PATTERN = /^(?:[a-z0-9_-]+\.)*[a-z0-9_-]+$|^\[[0-9a-f:.]+\]$/i

/** 只接受带合法主机名的 http(s) 地址，其余（含 javascript:、file:、带空格的地址）返回 null。 */
export const parseWebUrl = (value: string): URL | null => {
  // 各内核对非法主机名的容错不同：Chromium 会把空格转义成 %20 照常解析，Node 则直接报错。
  // 这里先拒绝空白，再校验主机名字符，保证桌面 WebView 与单测得到同样的结论。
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
