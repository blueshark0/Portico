<template>
  <textarea
    ref="textareaRef"
    v-bind="$attrs"
    class="cs-textarea"
    :value="modelValue"
    autocorrect="off"
    autocapitalize="none"
    spellcheck="false"
    @input="onInput"
  />
</template>

<script setup lang="ts">
import { ref } from 'vue'

defineOptions({ inheritAttrs: false })

withDefaults(
  defineProps<{
    modelValue?: string
  }>(),
  {
    modelValue: '',
  },
)

const emit = defineEmits<{ (e: 'update:modelValue', value: string): void }>()
const textareaRef = ref<HTMLTextAreaElement | null>(null)

const onInput = (event: Event) => {
  const target = event.target as HTMLTextAreaElement
  emit('update:modelValue', target.value)
}

defineExpose({
  blur: () => textareaRef.value?.blur(),
  focus: () => textareaRef.value?.focus(),
})
</script>
