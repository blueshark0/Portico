import { getErrorMessage } from './errors'
import { showToast } from './toast'

type RunWithToastOptions = {
  /** 调用方提供已翻译的兜底文案。 */
  fallback: string
  /** 后台刷新可关闭提示，错误仍会写入控制台。 */
  silent?: boolean
}

export const runWithToast = async <T>(
  fn: () => Promise<T>,
  { fallback, silent = false }: RunWithToastOptions,
): Promise<T | undefined> => {
  try {
    return await fn()
  } catch (error) {
    console.error(fallback, error)
    if (!silent) {
      showToast(getErrorMessage(error, fallback), 'error')
    }
    return undefined
  }
}
