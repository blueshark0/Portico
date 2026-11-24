<template>
  <Teleport to="body">
    <div v-if="open" class="cs-modal-mask" @mousedown.self="onMaskClose">
      <div
        ref="modalRef"
        class="cs-modal"
        :class="[widthClass, modalClass]"
        :style="widthStyle"
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        tabindex="-1"
      >
        <header class="cs-modal-head">
          <slot name="header">
            <h2 class="cs-modal-title">{{ title }}</h2>
            <p v-if="subtitle" class="cs-modal-sub">{{ subtitle }}</p>
          </slot>
        </header>
        <hr v-if="divided" class="cs-divider" style="margin: 0 24px" />
        <div class="cs-modal-body" :class="bodyClass">
          <slot />
        </div>
        <footer v-if="$slots.footer" class="cs-modal-foot">
          <slot name="footer" />
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    subtitle?: string
    width?: 'narrow' | 'default' | 'wide' | number
    divided?: boolean
    bodyClass?: string
    modalClass?: string
  }>(),
  { subtitle: '', width: 'default', divided: true, bodyClass: '', modalClass: '' },
)

const emit = defineEmits<{ (e: 'close'): void }>()
const modalRef = ref<HTMLElement | null>(null)
let previousFocus: HTMLElement | null = null

const widthClass = computed(() => {
  if (props.width === 'narrow') return 'cs-modal--narrow'
  if (props.width === 'wide') return 'cs-modal--wide'
  return ''
})
const widthStyle = computed(() => typeof props.width === 'number' ? { width: `${props.width}px` } : undefined)

const onMaskClose = () => {
  emit('close')
}

const focusableElements = () => Array.from(modalRef.value?.querySelectorAll<HTMLElement>(
  'button:not([disabled]), a[href], input:not([disabled]), select:not([disabled]), ' +
  'textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
) ?? [])

const isTopmostModal = () => {
  const modals = document.querySelectorAll('.cs-modal[aria-modal="true"]')
  return modals[modals.length - 1] === modalRef.value
}

const onKeydown = (event: KeyboardEvent) => {
  if (!isTopmostModal()) return
  if (event.key === 'Escape') {
    event.stopPropagation()
    emit('close')
    return
  }
  if (event.key !== 'Tab' || !modalRef.value) return
  const focusable = focusableElements()
  if (focusable.length === 0) {
    event.preventDefault()
    modalRef.value.focus()
    return
  }
  const first = focusable[0]
  const last = focusable[focusable.length - 1]
  const active = document.activeElement
  if (event.shiftKey && (active === first || !modalRef.value.contains(active))) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && (active === last || !modalRef.value.contains(active))) {
    event.preventDefault()
    first.focus()
  }
}

const cleanup = (restoreFocus: boolean) => {
  window.removeEventListener('keydown', onKeydown, true)
  if (restoreFocus && previousFocus?.isConnected) previousFocus.focus()
  previousFocus = null
}

watch(
  () => props.open,
  async (open) => {
    if (!open) {
      cleanup(true)
      return
    }
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    window.removeEventListener('keydown', onKeydown, true)
    window.addEventListener('keydown', onKeydown, true)
    await nextTick()
    if (!props.open || !modalRef.value) return
    const preferred = modalRef.value.querySelector<HTMLElement>('[data-autofocus]')
    const target = preferred ?? focusableElements()[0] ?? modalRef.value
    target.focus()
  },
  { immediate: true },
)

onBeforeUnmount(() => cleanup(true))
</script>
