package wails

import (
	"context"

	configsyncapp "portico/internal/configsync/application"
	configsyncdomain "portico/internal/configsync/domain"
)

type ConfigSyncFacade struct {
	service *configsyncapp.Service
}

func NewConfigSyncFacade(service *configsyncapp.Service) *ConfigSyncFacade {
	return &ConfigSyncFacade{service: service}
}

func (f *ConfigSyncFacade) GetSyncSettings() (configsyncdomain.SyncSettings, error) {
	return f.service.GetSyncSettings(context.Background())
}

func (f *ConfigSyncFacade) SaveSyncSettings(settings configsyncdomain.SyncSettings) (configsyncdomain.SyncSettings, error) {
	return f.service.SaveSyncSettings(context.Background(), settings)
}

func (f *ConfigSyncFacade) TestConnection() error {
	return f.service.TestConnection(context.Background())
}

func (f *ConfigSyncFacade) ListSnapshots(local bool) ([]configsyncdomain.RemoteSnapshotMeta, error) {
	return f.service.ListSnapshots(context.Background(), local)
}

func (f *ConfigSyncFacade) PreviewSync(request configsyncdomain.SyncRequest) (configsyncdomain.SyncPreview, error) {
	return f.service.PreviewSync(context.Background(), request)
}

func (f *ConfigSyncFacade) ConfirmSync(confirmation configsyncdomain.SyncConfirmation) (configsyncdomain.SyncResult, error) {
	return f.service.ConfirmSync(context.Background(), confirmation)
}
