import { ref } from 'vue'

// 工作台和全局快捷键共用同一个面板。
const quickSwitchOpen = ref(false)
const quickSwitchPlatform = ref('')

// 工作台订阅此计数，以便在切换默认供应商、API 密钥或映射方案后刷新。
const profileRevision = ref(0)

export const useQuickSwitch = () => {
  const openQuickSwitch = (platform = '') => {
    quickSwitchPlatform.value = platform
    quickSwitchOpen.value = true
  }

  const closeQuickSwitch = () => {
    quickSwitchOpen.value = false
  }

  const notifyProfileChanged = () => {
    profileRevision.value += 1
  }

  return {
    quickSwitchOpen,
    quickSwitchPlatform,
    profileRevision,
    openQuickSwitch,
    closeQuickSwitch,
    notifyProfileChanged,
  }
}
