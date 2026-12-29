import { Browser } from '@wailsio/runtime'
import { parseWebUrl } from './externalUrl'

// 仅允许 HTTP(S) 链接。打开失败交由调用方提示，避免用 window.open 在 WebView 内打开。
export const openExternal = async (url: string): Promise<void> => {
  const parsed = parseWebUrl(url)
  if (!parsed) {
    throw new Error(`unsupported url: ${url}`)
  }
  await Browser.OpenURL(parsed.href)
}
