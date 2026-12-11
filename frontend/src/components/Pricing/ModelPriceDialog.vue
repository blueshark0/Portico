<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search } from 'lucide-vue-next'
import BaseModal from '../common/BaseModal.vue'
import {
  deleteCustomPrice,
  saveCustomPrice,
  searchPricingModels,
  type CustomPrice,
  type PricingCandidate,
} from '../../services/pricing'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'
import {
  CACHE_READ_FACTOR,
  CACHE_WRITE_FACTOR,
  applyCandidate,
  customPriceToForm,
  derivedCachePlaceholder,
  emptyModelPriceForm,
  roundPrice,
  validateModelPriceForm,
  zeroModelPriceForm,
  type ModelPriceErrors,
  type ModelPriceForm,
} from './modelPriceForm'

// 设置模型价格：从日志标记、用量总览或设置页打开。保存后只影响之后的新请求。
const props = withDefaults(
  defineProps<{
    open: boolean
    // 打开时预填的模型名；editableModel 为 false 时只读。
    model?: string
    // 已有的自定义价格，编辑时传入。
    price?: CustomPrice | null
    // 模型名旁边显示的状态：none（未定价）/ estimated（估算）/ custom（自定义）。
    status?: string
    editableModel?: boolean
  }>(),
  { model: '', price: null, status: '', editableModel: false },
)

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'saved', price: CustomPrice): void
  (event: 'deleted', model: string): void
}>()

const { t } = useI18n()

const form = reactive<ModelPriceForm>(emptyModelPriceForm())
const errors = ref<ModelPriceErrors>({})
const saving = ref(false)
const deleting = ref(false)
const confirmingDelete = ref(false)

const referenceQuery = ref('')
const referenceResults = ref<PricingCandidate[]>([])
const referenceOpen = ref(false)
const referenceLoading = ref(false)
let searchTimer: ReturnType<typeof setTimeout> | undefined
let searchSequence = 0

const reset = () => {
  Object.assign(form, props.price ? customPriceToForm(props.price) : emptyModelPriceForm(props.model))
  errors.value = {}
  saving.value = false
  deleting.value = false
  confirmingDelete.value = false
  referenceQuery.value = ''
  referenceResults.value = []
  referenceOpen.value = false
}

watch(() => props.open, (open) => {
  if (open) reset()
}, { immediate: true })

const statusPill = computed(() => {
  const status = props.price ? 'custom' : props.status
  switch (status) {
    case 'none':
      return { label: t('modelPricing.badge.none'), className: 'cs-pill--warning' }
    case 'estimated':
      return { label: t('modelPricing.badge.estimated'), className: 'mpd-pill--info' }
    case 'custom':
      return { label: t('modelPricing.badge.custom'), className: 'cs-pill--brand' }
    default:
      return null
  }
})

const cacheReadPlaceholder = computed(() => derivedCachePlaceholder(form, CACHE_READ_FACTOR, t))
const cacheWritePlaceholder = computed(() => derivedCachePlaceholder(form, CACHE_WRITE_FACTOR, t))

const runSearch = async (query: string) => {
  const sequence = ++searchSequence
  referenceLoading.value = true
  try {
    const results = await searchPricingModels(query)
    if (sequence === searchSequence) referenceResults.value = results
  } catch (error) {
    console.error(error)
    if (sequence === searchSequence) referenceResults.value = []
  } finally {
    if (sequence === searchSequence) referenceLoading.value = false
  }
}

const onReferenceInput = (event: Event) => {
  referenceQuery.value = (event.target as HTMLInputElement).value
  referenceOpen.value = Boolean(referenceQuery.value.trim())
  if (searchTimer) clearTimeout(searchTimer)
  if (!referenceQuery.value.trim()) {
    referenceResults.value = []
    return
  }
  const query = referenceQuery.value
  searchTimer = setTimeout(() => void runSearch(query), 250)
}

const chooseReference = (candidate: PricingCandidate) => {
  Object.assign(form, applyCandidate(form, candidate))
  referenceQuery.value = candidate.key
  referenceOpen.value = false
  errors.value = {}
}

const candidatePrice = (candidate: PricingCandidate) =>
  t('modelPricing.dialog.referencePrice', {
    input: roundPrice(candidate.input_per_mtok),
    output: roundPrice(candidate.output_per_mtok),
  })

const setZero = () => {
  Object.assign(form, zeroModelPriceForm(form))
  errors.value = {}
}

const save = async () => {
  if (saving.value) return
  const { errors: nextErrors, price } = validateModelPriceForm(form, t)
  errors.value = nextErrors
  if (!price) return
  saving.value = true
  try {
    const saved = await saveCustomPrice(price)
    showToast(t('modelPricing.toast.saved', { model: saved.model || price.model }), 'success', { tag: t('common.toast.saved') })
    emit('saved', saved)
  } catch (error) {
    showToast(getErrorMessage(error, t('modelPricing.toast.saveFailed')), 'error')
  } finally {
    saving.value = false
  }
}

// 删除要点两次：第一次只把按钮变成「确认删除」。
const remove = async () => {
  if (!props.price || deleting.value) return
  if (!confirmingDelete.value) {
    confirmingDelete.value = true
    return
  }
  deleting.value = true
  try {
    await deleteCustomPrice(props.price.model)
    showToast(t('modelPricing.toast.deleted', { model: props.price.model }))
    emit('deleted', props.price.model)
  } catch (error) {
    showToast(getErrorMessage(error, t('modelPricing.toast.deleteFailed')), 'error')
  } finally {
    deleting.value = false
  }
}

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})
</script>

<template>
  <BaseModal
    :open="open"
    :title="t('modelPricing.dialog.title')"
    :subtitle="t('modelPricing.dialog.subtitle')"
    :width="520"
    @close="emit('close')"
  >
    <div class="mpd">
      <div class="mpd-field">
        <label class="cs-label" for="mpd-model">{{ t('modelPricing.dialog.model') }}</label>
        <div class="mpd-model">
          <input
            id="mpd-model"
            v-model="form.model"
            class="cs-input cs-mono"
            :readonly="!editableModel"
            :placeholder="t('modelPricing.dialog.modelPlaceholder')"
            :aria-invalid="!!errors.model"
          />
          <span v-if="statusPill" class="cs-pill mpd-status" :class="statusPill.className">{{ statusPill.label }}</span>
        </div>
        <p v-if="errors.model" class="cs-field-error">{{ errors.model }}</p>
      </div>

      <div class="mpd-field mpd-reference">
        <div class="mpd-label-row">
          <label class="cs-label" for="mpd-reference">{{ t('modelPricing.dialog.reference') }}</label>
          <span class="mpd-hint">{{ t('modelPricing.dialog.referenceHint') }}</span>
        </div>
        <div class="mpd-search">
          <Search :size="13" :stroke-width="2" aria-hidden="true" />
          <input
            id="mpd-reference"
            class="cs-input cs-mono"
            :value="referenceQuery"
            :placeholder="t('modelPricing.dialog.referencePlaceholder')"
            autocomplete="off"
            @input="onReferenceInput"
            @focus="referenceOpen = Boolean(referenceQuery.trim())"
            @keydown.esc.stop="referenceOpen = false"
          />
        </div>
        <ul v-if="referenceOpen" class="mpd-candidates" role="listbox">
          <li v-if="!referenceLoading && referenceResults.length === 0" class="mpd-candidates-empty">
            {{ t('modelPricing.dialog.referenceEmpty') }}
          </li>
          <li v-for="candidate in referenceResults" :key="candidate.key" role="option">
            <button type="button" class="mpd-candidate" @mousedown.prevent @click="chooseReference(candidate)">
              <span class="cs-mono">{{ candidate.key }}</span>
              <span class="mpd-candidate-price">{{ candidatePrice(candidate) }}</span>
            </button>
          </li>
        </ul>
      </div>

      <div class="mpd-grid">
        <div v-for="field in (['input', 'output', 'cacheRead', 'cacheWrite'] as const)" :key="field" class="mpd-field">
          <label class="cs-label" :for="`mpd-${field}`">{{ t(`modelPricing.dialog.${field}`) }}</label>
          <div class="mpd-money">
            <span class="mpd-money-prefix cs-mono" aria-hidden="true">$</span>
            <input
              :id="`mpd-${field}`"
              v-model="form[field]"
              class="cs-input cs-mono"
              inputmode="decimal"
              :placeholder="field === 'input'
                ? t('modelPricing.dialog.inputPlaceholder')
                : field === 'output'
                  ? t('modelPricing.dialog.outputPlaceholder')
                  : field === 'cacheRead' ? cacheReadPlaceholder : cacheWritePlaceholder"
              :aria-invalid="!!errors[field]"
            />
            <span class="mpd-money-unit">{{ t('modelPricing.dialog.unit') }}</span>
          </div>
          <p v-if="errors[field]" class="cs-field-error">{{ errors[field] }}</p>
        </div>
      </div>

      <div class="mpd-zero">
        <button type="button" class="cs-btn" @click="setZero">{{ t('modelPricing.dialog.zero') }}</button>
        <span class="mpd-hint">{{ t('modelPricing.dialog.zeroHint') }}</span>
      </div>
      <p class="mpd-hint">{{ t('modelPricing.dialog.derivedHint') }}</p>
    </div>

    <template #footer>
      <button
        v-if="price"
        type="button"
        class="mpd-delete"
        :disabled="deleting || saving"
        @click="remove"
      >
        {{ confirmingDelete ? t('modelPricing.dialog.confirmDelete') : t('modelPricing.dialog.delete') }}
      </button>
      <button type="button" class="cs-btn" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="cs-btn cs-btn--primary" :disabled="saving || deleting" @click="save">
        {{ saving ? t('common.saving') : t('modelPricing.dialog.save') }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.mpd {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding-bottom: 6px;
}

.mpd-label-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin: 0 0 8px;
}

.mpd-label-row .cs-label {
  margin: 0;
}

.mpd-hint {
  margin: 0;
  font-size: 10px;
  color: var(--cs-text-secondary);
}

.mpd-model {
  position: relative;
}

.mpd-model .cs-input {
  padding-right: 80px;
}

.mpd-model .cs-input[readonly] {
  color: var(--cs-text);
}

.mpd-status {
  position: absolute;
  top: 50%;
  right: 10px;
  height: 22px;
  transform: translateY(-50%);
}

.mpd-pill--info {
  background: var(--cs-info-tint);
  color: var(--cs-info-text);
}

.mpd-reference {
  position: relative;
}

.mpd-search {
  position: relative;
}

.mpd-search > svg {
  position: absolute;
  top: 50%;
  left: 11px;
  color: var(--cs-text-secondary);
  transform: translateY(-50%);
  pointer-events: none;
}

.mpd-search .cs-input {
  padding-left: 30px;
}

.mpd-candidates {
  position: absolute;
  z-index: 3;
  top: calc(100% + 4px);
  left: 0;
  right: 0;
  margin: 0;
  padding: 4px;
  list-style: none;
  background: var(--cs-surface);
  border: 1px solid var(--cs-border);
  border-radius: 9px;
  box-shadow: var(--cs-shadow-menu);
}

.mpd-candidates-empty {
  padding: 10px;
  font-size: 11px;
  color: var(--cs-text-secondary);
}

.mpd-candidate {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  min-height: 34px;
  padding: 0 10px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--cs-text);
  font-family: inherit;
  font-size: 11px;
  text-align: left;
  cursor: pointer;
}

.mpd-candidate:hover,
.mpd-candidate:focus-visible {
  background: var(--cs-brand-tint);
}

.mpd-candidate-price {
  flex-shrink: 0;
  font-size: 10px;
  color: var(--cs-text-secondary);
}

.mpd-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 16px;
}

.mpd-money {
  position: relative;
}

.mpd-money .cs-input {
  padding-left: 24px;
  padding-right: 84px;
}

.mpd-money-prefix,
.mpd-money-unit {
  position: absolute;
  top: 50%;
  transform: translateY(-50%);
  color: var(--cs-text-secondary);
  pointer-events: none;
}

.mpd-money-prefix {
  left: 12px;
  font-size: 11px;
}

.mpd-money-unit {
  right: 12px;
  font-size: 10px;
}

.mpd-field :deep(.cs-input[aria-invalid='true']) {
  border-color: var(--cs-danger);
}

.mpd-zero {
  display: flex;
  align-items: center;
  gap: 10px;
}

.mpd-delete {
  margin-right: auto;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--cs-danger);
  font-family: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}

.mpd-delete:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
