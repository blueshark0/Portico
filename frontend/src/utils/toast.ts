import { i18n } from './i18n'

type ToastType = 'success' | 'error'

type ToastOptions = {
  /** 状态标签文案（已翻译）。省略时按类型显示「成功 / 失败」。 */
  tag?: string
}

// 失败提示停留更久，便于读完错误原因。
const TOAST_DURATION: Record<ToastType, number> = { success: 2400, error: 4000 }
// 与 cs.css 中 .cs-toast 的 transition 时长一致；兜底移除在此基础上留一点余量。
const TOAST_TRANSITION_MS = 180
const TOAST_REMOVE_FALLBACK_MS = TOAST_TRANSITION_MS + 120
const MAX_VISIBLE_TOASTS = 3

let toastContainer: HTMLElement | null = null

function getContainer() {
  if (toastContainer?.isConnected) return toastContainer

  toastContainer = document.createElement('div')
  toastContainer.className = 'cs-toast-container'
  document.body.appendChild(toastContainer)
  return toastContainer
}

function isLeaving(toast: Element) {
  return toast.classList.contains('cs-toast-hide')
}

function dismissToast(toast: HTMLElement) {
  if (isLeaving(toast)) return
  toast.classList.remove('cs-toast-visible')
  toast.classList.add('cs-toast-hide')

  let removed = false
  const remove = () => {
    if (removed) return
    removed = true
    toast.remove()
    if (toastContainer && toastContainer.childElementCount === 0) {
      toastContainer.remove()
      toastContainer = null
    }
  }
  toast.addEventListener('transitionend', remove, { once: true })
  // 没有发生过渡（节点不可见、动画被关闭等）时 transitionend 不会触发，定时兜底移除。
  setTimeout(remove, TOAST_REMOVE_FALLBACK_MS)
}

export function showToast(message: string, type: ToastType = 'success', options: ToastOptions = {}) {
  if (!message) return

  const container = getContainer()
  const toast = document.createElement('div')
  toast.className = `cs-toast cs-toast--${type}`
  toast.setAttribute('role', type === 'error' ? 'alert' : 'status')

  const tag = document.createElement('span')
  tag.className = `cs-pill ${type === 'error' ? 'cs-pill--danger' : 'cs-pill--success'} cs-toast-tag`
  tag.textContent = options.tag ?? i18n.global.t(type === 'error' ? 'common.toast.error' : 'common.toast.success')

  const text = document.createElement('span')
  text.className = 'cs-toast-message'
  text.textContent = message

  toast.append(tag, text)
  container.appendChild(toast)

  // 新提示追加在底部；超出上限时先收起最早的提示。
  const active = Array.from(container.children).filter((el) => !isLeaving(el)) as HTMLElement[]
  for (const stale of active.slice(0, Math.max(0, active.length - MAX_VISIBLE_TOASTS))) {
    dismissToast(stale)
  }

  requestAnimationFrame(() => {
    if (!isLeaving(toast)) toast.classList.add('cs-toast-visible')
  })

  setTimeout(() => dismissToast(toast), TOAST_DURATION[type])
}
