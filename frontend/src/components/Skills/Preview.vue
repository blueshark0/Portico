<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { showToast } from '../../utils/toast'
import BaseModal from '../common/BaseModal.vue'
import type { Draft } from '../../services/skills'
const { draft } = defineProps<{ draft: Draft }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
// 仅用示例字段填充 PR 章节，不向模型、Git 或远程服务发请求。
const output = computed(() => {
  const sample = t('skills.templateExample').split('\n\n')
  const fields = t('skills.prSample').split('\n\n')
  return (draft.template || draft.body)
    .split('\n')
    .map((line) => {
      const idx = sample.indexOf(line.trim())
      return idx < 0 ? line : line + '\n' + fields[idx]
    })
    .join('\n')
})
async function copy() {
  try {
    await navigator.clipboard.writeText(output.value)
    showToast(t('skills.copied'))
  } catch {
    showToast(t('skills.copyFailed'), 'error')
  }
}
</script>
<template>
  <BaseModal
    :open="true"
    width="wide"
    :title="draft.title || draft.name || t('skills.live')"
    :subtitle="t('skills.previewNote')"
    @close="emit('close')"
  >
    <div class="sk-markdown">
      <template v-for="(line, i) in output.split('\n')" :key="i"
        ><h3 v-if="/^#{1,6} /.test(line)">{{ line.replace(/^#+ /, '') }}</h3>
        <p v-else>{{ line }}</p></template
      >
    </div>
    <template #footer
      ><button class="cs-btn" @click="emit('close')">{{ t('skills.back') }}</button
      ><button class="cs-btn cs-btn--primary" @click="copy">{{ t('skills.copy') }}</button></template
    >
  </BaseModal>
</template>
