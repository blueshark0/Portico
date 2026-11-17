import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import RequestModelCell from '../src/components/Logs/RequestModelCell.vue'
import { isModelMismatch } from '../src/components/Logs/modelVersion'

const i18n = createI18n({
  legacy: false,
  locale: 'en',
  messages: {
    en: {
      logsPage: {
        model: {
          target: 'Target: {model}',
          upstream: 'Upstream: {model}',
          mismatch: 'Target model {target} differs from upstream model {upstream}',
        },
      },
    },
  },
})

const mountCell = (model: string, responseModel?: string) => mount(RequestModelCell, {
  props: { model, responseModel },
  global: { plugins: [i18n] },
})

describe('request model cell', () => {
  it('keeps a single line when the upstream model matches or is unavailable', () => {
    for (const responseModel of ['claude-sonnet-4-5', '', undefined, '   ']) {
      const wrapper = mountCell('claude-sonnet-4-5', responseModel)
      expect(wrapper.find('.request-model-cell__warning').exists()).toBe(false)
      expect(wrapper.text()).toBe('claude-sonnet-4-5')
      expect(wrapper.attributes('title')).toBe('Target: claude-sonnet-4-5')
    }
  })

  it('shows both complete model names when the upstream model differs', () => {
    const wrapper = mountCell('claude-sonnet-4-5', 'claude-3-5-haiku-20241022')
    expect(wrapper.text()).toContain('claude-sonnet-4-5')
    expect(wrapper.text()).toContain('Upstream: claude-3-5-haiku-20241022')
    expect(wrapper.find('.request-model-cell__warning').exists()).toBe(true)
    expect(wrapper.attributes('title')).toBe('Target: claude-sonnet-4-5\nUpstream: claude-3-5-haiku-20241022')
    expect(wrapper.attributes('aria-label')).toContain('claude-3-5-haiku-20241022')
  })
})

describe('model alias and date comparison', () => {
  it.each([
    ['gpt-5', 'gpt-5-2025-08-07'],
    ['gpt-5-2025-08-07', 'gpt-5'],
    ['claude-opus-4-1', 'claude-opus-4-1-20250805'],
    ['claude-sonnet-4-5-latest', 'claude-sonnet-4-5-20250929'],
    ['gpt-5-latest', 'gpt-5'],
  ])('treats %s and %s as the same model version', (target, upstream) => {
    expect(isModelMismatch(target, upstream)).toBe(false)
  })

  it.each([
    ['gpt-5', 'gpt-5-mini-2025-08-07'],
    ['gpt-5-2025-08-07', 'gpt-5-2025-09-01'],
    ['claude-sonnet-4-5', 'claude-opus-4-1-20250805'],
  ])('reports a mismatch between %s and %s', (target, upstream) => {
    expect(isModelMismatch(target, upstream)).toBe(true)
  })
})
