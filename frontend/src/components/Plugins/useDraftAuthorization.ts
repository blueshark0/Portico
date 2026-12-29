import { onUnmounted, ref } from 'vue'
import { api } from '../../services/plugins'
import { openExternal } from '../../utils/openExternal'

// 手填和导入预览共用浏览器流程。已完成的引用由调用方在保存或放弃时释放。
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
      await openExternal(auth.url)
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
