import { Browser } from '@wailsio/runtime'
import { parseWebUrl } from './externalUrl'

// 用系统默认浏览器打开外部链接，只允许 http(s)。桌面窗口里 window.open 不会离开
// WebView，所以不再退回 window.open：地址不合法或系统拒绝打开时直接抛错，由调用方提示。
export const openExternal = async (url: string): Promise<void> => {
  const parsed = parseWebUrl(url)
  if (!parsed) {
    throw new Error(`unsupported url: ${url}`)
  }
  await Browser.OpenURL(parsed.href)
}
