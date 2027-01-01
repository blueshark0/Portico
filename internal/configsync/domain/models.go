package domain

import (
	"encoding/json"

	obs "portico/internal/observability/domain"
	routingdomain "portico/internal/routing/domain"
	mp "portico/resources/model-pricing"
)

const (
	DefaultRemotePath          = "/Portico"
	LocalRollbackDirName       = "sync-backups"
	SchemaVersion              = 3
	LegacySchemaVersionV1      = 1
	LegacySchemaVersionV2      = 2
	LegacyRemoteSnapshotFileV1 = "portico.config.v1.enc.json"
	LegacyRemoteSnapshotFileV2 = "portico.config.v2.enc.json"
	MaxSnapshotBytes           = 128 << 20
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

type ClientAccess struct {
	Relay   []string `json:"relay"`
	Gateway []string `json:"gateway"`
}

type Workspace struct {
	Plugins   json.RawMessage            `json:"plugins"`
	Prices    []obs.CustomPrice          `json:"prices"`
	Overrides map[string]mp.PricingEntry `json:"overrides"`
	Access    ClientAccess               `json:"access"`
}

type ConfigSnapshot struct {
	Backend   BackendSnapshot `json:"backend"`
	UI        UIPreferences   `json:"ui"`
	Workspace *Workspace      `json:"workspace,omitempty"`
}

type RemoteSnapshotMeta struct {
	ID            string `json:"id"`
	Exists        bool   `json:"exists"`
	UpdatedAt     string `json:"updatedAt"`
	DeviceName    string `json:"deviceName"`
	AppVersion    string `json:"appVersion"`
	SchemaVersion int    `json:"schemaVersion"`
}

type SyncRequest struct {
	Action     string        `json:"action"`
	Version    string        `json:"version"`
	Passphrase string        `json:"passphrase"`
	UI         UIPreferences `json:"ui"`
}

type SyncChanges struct {
	Group   string   `json:"group"`
	Before  int      `json:"before"`
	After   int      `json:"after"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
	Kept    []string `json:"kept"`
}

type SyncPreview struct {
	Token           string             `json:"token"`
	Remote          RemoteSnapshotMeta `json:"remote"`
	Conflict        bool               `json:"conflict"`
	Changes         []SyncChanges      `json:"changes"`
	Workspace       bool               `json:"workspace"`
	Access          ClientAccess       `json:"access"`
	Commands        []string           `json:"commands"`
	OAuth           []string           `json:"oauth"`
	LocalSources    []string           `json:"localSources"`
	PluginConflicts []string           `json:"pluginConflicts"`
	ClientIssues    []string           `json:"clientIssues"`
}

type SyncConfirmation struct {
	Token          string      `json:"token"`
	Request        SyncRequest `json:"request"`
	AcceptConflict bool        `json:"acceptConflict"`
	RestorePlugins bool        `json:"restorePlugins"`
	RestoreClients bool        `json:"restoreClients"`
}

type SyncResult struct {
	Version  RemoteSnapshotMeta `json:"version"`
	UI       UIPreferences      `json:"ui"`
	Rollback string             `json:"rollback"`
	Warnings []string           `json:"warnings"`
}

type InventoryItem struct {
	Group  string
	ID     string
	Name   string
	Digest string
	Kept   bool
}

type PluginDetails struct {
	Items        []InventoryItem
	Commands     []string
	OAuth        []string
	LocalSources []string
	Conflicts    []string
}
