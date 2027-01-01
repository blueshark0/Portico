import {
  ConfirmSync,
  GetSyncSettings,
  ListSnapshots,
  PreviewSync,
  SaveSyncSettings,
  TestConnection,
} from '../../bindings/portico/internal/interfaces/wails/configsyncfacade'
import type {
  RemoteSnapshotMeta,
  SyncConfirmation,
  SyncPreview,
  SyncRequest,
  SyncResult,
  SyncSettings,
  UIPreferences,
} from '../../bindings/portico/internal/configsync/domain/models'

export type { RemoteSnapshotMeta, SyncConfirmation, SyncPreview, SyncRequest, SyncResult, SyncSettings, UIPreferences }

export const fetchSyncSettings = async (): Promise<SyncSettings> => GetSyncSettings()
export const saveSyncSettings = async (settings: SyncSettings): Promise<SyncSettings> => SaveSyncSettings(settings)
export const testConnection = async (): Promise<void> => TestConnection()
export const listSnapshots = async (local: boolean): Promise<RemoteSnapshotMeta[]> => ListSnapshots(local)
export const previewSync = async (request: SyncRequest): Promise<SyncPreview> => PreviewSync(request)
export const confirmSync = async (confirmation: SyncConfirmation): Promise<SyncResult> => ConfirmSync(confirmation)

export const syncTime = (time: string) => {
  const date = new Date(time)
  return Number.isNaN(date.getTime()) ? time : date.toLocaleString()
}
