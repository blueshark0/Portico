import { fetchAppPreferences, saveAppPreferences } from './routing'

// 应用级偏好。默认供应商不在这里：它属于各平台的路由配置，按供应商标识
// 在供应商页与快速切换中直接修改，保存偏好时不会触碰路由配置。
export type AppSettings = {
  show_heatmap: boolean
  show_home_title: boolean
  proxy_enabled: boolean
  proxy_url: string
}

const DEFAULT_SETTINGS: AppSettings = {
  show_heatmap: true,
  show_home_title: true,
  proxy_enabled: false,
  proxy_url: '',
}

export const fetchAppSettings = async (): Promise<AppSettings> => {
  const preferences = await fetchAppPreferences()
  return {
    show_heatmap: preferences?.show_heatmap ?? DEFAULT_SETTINGS.show_heatmap,
    show_home_title: preferences?.show_home_title ?? DEFAULT_SETTINGS.show_home_title,
    proxy_enabled: preferences?.proxy_enabled ?? DEFAULT_SETTINGS.proxy_enabled,
    proxy_url: preferences?.proxy_url ?? DEFAULT_SETTINGS.proxy_url,
  }
}

export const saveAppSettings = async (settings: AppSettings): Promise<AppSettings> => {
  await saveAppPreferences({
    show_heatmap: settings.show_heatmap,
    show_home_title: settings.show_home_title,
    proxy_enabled: settings.proxy_enabled,
    proxy_url: settings.proxy_url,
  })
  return fetchAppSettings()
}
