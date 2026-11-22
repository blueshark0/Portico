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
          provider: 'Provider: {provider}',
          upstream: 'Upstream returned a different model: {model}',
          mismatch: 'Target model {target} (provider {provider}) differs from upstream model {upstream}',
        },
      },
    },
  },
})

const mountCell = (model: string, responseModel?: string, provider = 'Anthropic') => mount(RequestModelCell, {
  props: { model, provider, responseModel },
  global: { plugins: [i18n] },
})

describe('request model cell', () => {
  it('shows the target and provider without a warning when upstream matches or is unavailable', () => {
    for (const responseModel of ['claude-sonnet-4-5', '', undefined, '   ']) {
      const wrapper = mountCell('claude-sonnet-4-5', responseModel)
      expect(wrapper.find('.request-model-cell__warning').exists()).toBe(false)
      expect(wrapper.find('.request-model-cell__target').text()).toBe('claude-sonnet-4-5')
      expect(wrapper.find('.request-model-cell__provider').text()).toBe('Anthropic')
      expect(wrapper.attributes('title')).toBe('Target: claude-sonnet-4-5\nProvider: Anthropic')
    }
  })

  it('places the mismatch warning after the target and provider with complete accessible labels', () => {
    const wrapper = mountCell('claude-sonnet-4-5', 'claude-3-5-haiku-20241022')
    const children = Array.from(wrapper.find('.request-model-cell').element.children)
    expect(children.map((child) => child.className)).toEqual([
      'request-model-cell__target',
      'request-model-cell__provider',
      'request-model-cell__warning',
    ])
    expect(wrapper.find('.request-model-cell__provider').text()).toBe('Anthropic')
    expect(wrapper.text()).toContain('Upstream returned a different model: claude-3-5-haiku-20241022')
    expect(wrapper.attributes('title')).toBe([
      'Target: claude-sonnet-4-5',
      'Provider: Anthropic',
      'Upstream returned a different model: claude-3-5-haiku-20241022',
    ].join('\n'))
    expect(wrapper.attributes('aria-label')).toContain('Anthropic')
    expect(wrapper.attributes('aria-label')).toContain('claude-3-5-haiku-20241022')
  })

  it('uses an empty-value marker for a missing provider', () => {
    const wrapper = mountCell('k3', 'k3', '')
    expect(wrapper.find('.request-model-cell__provider').text()).toBe('—')
    expect(wrapper.attributes('title')).toContain('Provider: —')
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
