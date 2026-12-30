import { onUnmounted, ref } from 'vue'
import { api } from '../../services/plugins'
import { openExternal } from '../../utils/openExternal'
import { getErrorMessage } from '../../utils/errors'

export function oauthMessage(error: unknown, tr: (key: string) => string, fallback = 'authFailed') {
  const match = /^(oauth(?:Challenge|Network|Timeout|Registration|Prerequisite|Discovery|NotRequired|Browser|InvalidClient)|invalid_target|stale)( · HTTP \d{3})?$/.exec(
    getErrorMessage(error, ''),
  )
  return match ? tr(match[1]) + (match[2] || '') : tr(fallback)
}

export async function openAuthorization(url: string) {
  try {
    await openExternal(url)
  } catch {
    throw Error('oauthBrowser')
  }
}

// 授权成功后，调用方负责将临时授权交给后端保存或取消。
export function useDraftAuthorization() {
  const pending = ref('')
  let active: { ref?: string } | undefined
  let timer: ReturnType<typeof setTimeout>

  function cancel() {
    clearTimeout(timer)
    if (active?.ref) void api.CancelAuthorization(active.ref)
    active = undefined
    pending.value = ''
  }
  onUnmounted(cancel)

  async function start(
    key: string,
    begin: () => Promise<{ ref: string; url: string }>,
    granted: (ref: string) => void,
    failed: (error: unknown) => void,
  ) {
    if (active) return
    const request: { ref?: string } = {}
    active = request
    pending.value = key
    try {
      const auth = await begin()
      if (active !== request) {
        void api.CancelAuthorization(auth.ref)
        return
      }
      request.ref = auth.ref
      await openAuthorization(auth.url)
      const poll = async () => {
        if (active !== request) return
        const state = await api.AuthorizationState(auth.ref).catch(() => 'failed')
        if (active !== request) return
        if (state === 'pending') {
          timer = setTimeout(poll, 1000)
        } else if (state === 'authorized') {
          active = undefined
          pending.value = ''
          granted(auth.ref)
        } else {
          cancel()
          failed(Error('authFailed'))
        }
      }
      await poll()
    } catch (e) {
      if (active !== request) return
      cancel()
      failed(e)
    }
  }
  return { pending, start, cancel }
}
