package domain

import (
	routingdomain "portico/internal/routing/domain"
)

const (
	DefaultRemotePath    = "/Portico"
	LocalRollbackDirName = "sync-backups"

	// 当前快照用 UUID 文本标识供应商。
	SchemaVersion = 2
	// 推送只写当前格式的文件。
	RemoteSnapshotFile = "portico.config.v2.enc.json"

	// v1 快照用整数标识供应商。
	LegacySchemaVersionV1 = 1
	// 未升级的设备仍读写旧文件，覆盖它会让旧版把新格式误报为文件损坏。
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
