package domain

import (
	routingdomain "portico/internal/routing/domain"
)

const (
	DefaultRemotePath    = "/Portico"
	LocalRollbackDirName = "sync-backups"

	// SchemaVersion 是当前快照格式：v2 的供应商标识是 kernel.ProviderID（UUID 文本）。
	SchemaVersion = 2
	// RemoteSnapshotFile 是当前格式的云端文件，只有它会被写入。
	RemoteSnapshotFile = "portico.config.v2.enc.json"

	// LegacySchemaVersionV1 是 v1.0.0 的快照格式：供应商标识为整数。
	LegacySchemaVersionV1 = 1
	// LegacyRemoteSnapshotFileV1 是 v1.0.0 写入的云端文件。新版本只读不写：
	// 另起文件名，未升级的设备继续读写自己的 v1 文件，不会把 v2 误报成损坏。
	LegacyRemoteSnapshotFileV1 = "portico.config.v1.enc.json"
)

type SyncSettings struct {
	Endpoint       string `json:"endpoint"`
	Username       string `json:"username"`
	AppPassword    string `json:"appPassword"`
	RemotePath     string `json:"remotePath"`
	SyncPassphrase string `json:"syncPassphrase"`
}

func DefaultSyncSettings() SyncSettings {
	return SyncSettings{RemotePath: DefaultRemotePath}
}

type UIPreferences struct {
	Theme  string `json:"theme"`
	Locale string `json:"locale"`
}

type BackendSnapshot struct {
	AppPreferences routingdomain.AppPreferences `json:"appPreferences"`
	ClaudeProfile  routingdomain.RouteProfile   `json:"claudeProfile"`
	CodexProfile   routingdomain.RouteProfile   `json:"codexProfile"`
	GeminiProfile  routingdomain.RouteProfile   `json:"geminiProfile"`
}

type ConfigSnapshot struct {
	Backend BackendSnapshot `json:"backend"`
	UI      UIPreferences   `json:"ui"`
}

type RemoteSnapshotMeta struct {
	Exists        bool   `json:"exists"`
	UpdatedAt     string `json:"updatedAt"`
	DeviceName    string `json:"deviceName"`
	AppVersion    string `json:"appVersion"`
	SchemaVersion int    `json:"schemaVersion"`
}
