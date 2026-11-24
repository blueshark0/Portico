import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import BaseModal from '../src/components/common/BaseModal.vue'

let first: VueWrapper | undefined
let second: VueWrapper | undefined

afterEach(() => {
  second?.unmount()
  first?.unmount()
  second = undefined
  first = undefined
  document.body.innerHTML = ''
})

describe('BaseModal stacked keyboard handling', () => {
  it('lets only the topmost modal handle Escape', async () => {
    first = mount(BaseModal, {
      props: { open: true, title: 'First modal' },
      slots: { default: '<button>First action</button>' },
      attachTo: document.body,
    })
    await nextTick()
    second = mount(BaseModal, {
      props: { open: true, title: 'Second modal' },
      slots: { default: '<button>Second action</button>' },
      attachTo: document.body,
    })
    await nextTick()

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(first.emitted('close')).toBeUndefined()
    expect(second.emitted('close')).toHaveLength(1)

    second.unmount()
    second = undefined
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(first.emitted('close')).toHaveLength(1)
  })
})
