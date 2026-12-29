import {
  CopyModelMappingScheme,
  DeleteModelMappingScheme,
  GetAppPreferences,
  GetProfile,
  ResetUpstreamConnections,
  SaveAppPreferences,
  SaveModelMappingScheme,
  SaveProfile,
  SetActiveModelMappingScheme,
} from '../../bindings/portico/internal/interfaces/wails/routingfacade'
import type {
  AppPreferences,
  ModelMappingScheme,
  Provider,
  RouteProfile,
} from '../../bindings/portico/internal/routing/domain/models'

export type ProviderRecord = Provider
// 供应商稳定标识（后端 kernel.ProviderID，UUID 文本）。由后端在首次保存时分配，
// 新建供应商提交时为空字符串；一切关联都只认它，名称只用于展示。
export type ProviderID = Provider['id']
export type { AppPreferences, ModelMappingScheme, RouteProfile }

export const fetchRouteProfile = async (platform: string): Promise<RouteProfile> => {
  return GetProfile(platform)
}

export const saveRouteProfile = async (profile: RouteProfile): Promise<RouteProfile> => {
  return SaveProfile(profile)
}

export const saveModelMappingScheme = async (
  platform: string,
  providerID: ProviderID,
  originalName: string,
  scheme: ModelMappingScheme,
  activate: boolean,
): Promise<RouteProfile> => {
  return SaveModelMappingScheme(platform, providerID, originalName, scheme, activate)
}

export const copyModelMappingScheme = async (
  platform: string,
  sourceProviderID: ProviderID,
  sourceSchemeName: string,
  targetProviderID: ProviderID,
  targetSchemeName: string,
): Promise<RouteProfile> => {
  return CopyModelMappingScheme(
    platform,
    sourceProviderID,
    sourceSchemeName,
    targetProviderID,
    targetSchemeName,
  )
}

export const deleteModelMappingScheme = async (
  platform: string,
  providerID: ProviderID,
  name: string,
): Promise<RouteProfile> => {
  return DeleteModelMappingScheme(platform, providerID, name)
}

export const setActiveModelMappingScheme = async (
  platform: string,
  providerID: ProviderID,
  name: string,
): Promise<RouteProfile> => {
  return SetActiveModelMappingScheme(platform, providerID, name)
}

export const fetchAppPreferences = async (): Promise<AppPreferences> => {
  return GetAppPreferences()
}

export const saveAppPreferences = async (preferences: AppPreferences): Promise<AppPreferences> => {
  return SaveAppPreferences(preferences)
}

export const resetUpstreamConnections = async (): Promise<void> => {
  return ResetUpstreamConnections()
}
