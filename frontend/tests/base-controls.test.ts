import { mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import BaseButton from '../src/components/common/BaseButton.vue'
import BaseInput from '../src/components/common/BaseInput.vue'
import BaseTextarea from '../src/components/common/BaseTextarea.vue'

it.each([
  { tag: 'input', component: BaseInput },
  { tag: 'textarea', component: BaseTextarea },
])('forwards attributes and model updates on the $tag', async ({ tag, component }) => {
  const wrapper = mount(component, { attachTo: document.body, attrs: { placeholder: 'Name' } })
  try {
    const field = wrapper.get(tag)
    expect(field.attributes('placeholder')).toBe('Name')
    expect(wrapper.props('modelValue')).toBe('')
    await wrapper.setProps({ modelValue: 'before' })
    expect(field.element).toHaveProperty('value', 'before')
    await field.setValue('after')
    expect(wrapper.emitted('update:modelValue')).toEqual([['after']])
    wrapper.vm.focus()
    expect(document.activeElement).toBe(field.element)
    wrapper.vm.blur()
    expect(document.activeElement).not.toBe(field.element)
  } finally {
    wrapper.unmount()
  }
})

it('forwards button attributes and invokes the click listener once', async () => {
  const onClick = vi.fn()
  const wrapper = mount(BaseButton, { attrs: { title: 'Save', onClick } })
  expect(wrapper.attributes('type')).toBe('button')
  expect(wrapper.attributes('title')).toBe('Save')
  await wrapper.trigger('click')
  expect(onClick).toHaveBeenCalledOnce()
  wrapper.unmount()
})
