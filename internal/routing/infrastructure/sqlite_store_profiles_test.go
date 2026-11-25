package infrastructure

import (
	"context"
	"path/filepath"
	"testing"

	"portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

func TestSQLiteStoreSaveProfilePersistsRequestBodyReplacements(t *testing.T) {
	dbName := "routing_test_" + t.Name()
	dbPath := filepath.Join(t.TempDir(), "app.db")

	openRoutingTestDB(t, dbName, dbPath)

	store := NewSQLiteStoreWithDBName(dbName)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	saved, err := store.SaveProfile(context.Background(), domain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []domain.Provider{
			{
				ID:       "p1",
				Name:     "alpha",
				APIURL:   "https://alpha.example",
				APIKey:   "secret",
				Position: 1,
				RequestBodyReplacements: []domain.RequestBodyReplacement{
					{Path: "metadata.user_id", Value: `"fixed-user"`},
					{Path: "temperature", Value: `0.2`},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	if got := saved.Providers[0].RequestBodyReplacements; len(got) != 2 {
		t.Fatalf("expected saved replacements, got %+v", got)
	}

	loaded, err := store.GetProfile(context.Background(), kernel.PlatformClaude)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	got := loaded.Providers[0].RequestBodyReplacements
	if len(got) != 2 {
		t.Fatalf("expected 2 replacements, got %+v", got)
	}
	if got[0].Path != "metadata.user_id" || got[0].Value != `"fixed-user"` {
		t.Fatalf("unexpected first replacement: %+v", got[0])
	}
	if got[1].Path != "temperature" || got[1].Value != `0.2` {
		t.Fatalf("unexpected second replacement: %+v", got[1])
	}
}

func idPtr(value kernel.ProviderID) *kernel.ProviderID {
	return &value
}

func TestSQLiteStoreSaveProfilePersistsArchivedFlag(t *testing.T) {
	dbName := "routing_test_" + t.Name()
	dbPath := filepath.Join(t.TempDir(), "app.db")

	openRoutingTestDB(t, dbName, dbPath)

	store := NewSQLiteStoreWithDBName(dbName)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	profile := domain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", APIURL: "https://alpha.example", APIKey: "secret", Position: 1},
			{ID: "p2", Name: "beta", APIURL: "https://beta.example", APIKey: "secret", Position: 2},
		},
	}
	if _, err := store.SaveProfile(context.Background(), profile); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	loaded, err := store.GetProfile(context.Background(), kernel.PlatformClaude)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	loaded.Providers[1].Archived = true
	archived, err := store.SaveProfile(context.Background(), loaded)
	if err != nil {
		t.Fatalf("SaveProfile archive: %v", err)
	}
	if archived.Providers[0].Archived {
		t.Fatalf("provider alpha should not be archived, got %+v", archived.Providers[0])
	}
	if !archived.Providers[1].Archived {
		t.Fatalf("provider beta should stay archived, got %+v", archived.Providers[1])
	}
	firstArchivedAt := archived.Providers[1].ArchivedAt
	if firstArchivedAt == nil {
		t.Fatal("expected archiving to record a timestamp")
	}

	// 编辑归档配置不能刷新归档时间。
	archived.Providers[1].APIURL = "https://beta-updated.example"
	resaved, err := store.SaveProfile(context.Background(), archived)
	if err != nil {
		t.Fatalf("SaveProfile archived edit: %v", err)
	}
	if resaved.Providers[1].ArchivedAt == nil || !resaved.Providers[1].ArchivedAt.Equal(*firstArchivedAt) {
		t.Fatalf("expected archived timestamp to stay %v, got %v", firstArchivedAt, resaved.Providers[1].ArchivedAt)
	}

	resaved.Providers[1].Archived = false
	restored, err := store.SaveProfile(context.Background(), resaved)
	if err != nil {
		t.Fatalf("SaveProfile restore: %v", err)
	}
	if restored.Providers[1].Archived {
		t.Fatalf("provider beta should be restored, got %+v", restored.Providers[1])
	}
	if restored.Providers[1].ArchivedAt != nil {
		t.Fatalf("expected restore to clear archived timestamp, got %v", restored.Providers[1].ArchivedAt)
	}

	restored.Providers[1].Archived = true
	rearchived, err := store.SaveProfile(context.Background(), restored)
	if err != nil {
		t.Fatalf("SaveProfile re-archive: %v", err)
	}
	if rearchived.Providers[1].ArchivedAt == nil {
		t.Fatal("expected re-archiving to record a new timestamp")
	}
}

func TestSQLiteStoreSaveProfilePersistsModelMappingSchemes(t *testing.T) {
	dbName := "routing_test_" + t.Name()
	dbPath := filepath.Join(t.TempDir(), "app.db")
	openRoutingTestDB(t, dbName, dbPath)
	store := NewSQLiteStoreWithDBName(dbName)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	profile := domain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []domain.Provider{{
			ID: "p1", Name: "alpha", APIURL: "https://alpha.example", Position: 1,
			ModelMappingSchemes: []domain.ModelMappingScheme{
				{Name: "Daily", Mapping: map[string]string{"claude-*": "vendor/claude-*"},
					CopiedFromProviderID: "p2", CopiedFromProviderName: "backup", CopiedFromSchemeName: "Source Daily"},
				{Name: "Deep", Mapping: map[string]string{"claude-sonnet-4-5": "vendor/opus"}},
			},
			ActiveModelMappingScheme: "Deep",
		}},
	}
	saved, err := store.SaveProfile(context.Background(), profile)
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	if len(saved.Providers[0].ModelMappingSchemes) != 2 || saved.Providers[0].ModelMapping["claude-sonnet-4-5"] != "vendor/opus" {
		t.Fatalf("scheme round trip failed: %+v", saved.Providers[0])
	}

	saved.Providers[0].ActiveModelMappingScheme = ""
	saved.Providers[0].ModelMapping = map[string]string{"stale": "stale-target"}
	if _, err := store.SaveProfile(context.Background(), saved); err != nil {
		t.Fatalf("SaveProfile deactivated: %v", err)
	}
	loaded, err := store.GetProfile(context.Background(), kernel.PlatformClaude)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	provider := loaded.Providers[0]
	if provider.ActiveModelMappingScheme != "" || len(provider.ModelMapping) != 0 || len(provider.ModelMappingSchemes) != 2 {
		t.Fatalf("deactivated scheme persistence failed: %+v", provider)
	}
	if provider.ModelMappingSchemes[0].CopiedFromProviderID != "p2" ||
		provider.ModelMappingSchemes[0].CopiedFromProviderName != "backup" ||
		provider.ModelMappingSchemes[0].CopiedFromSchemeName != "Source Daily" {
		t.Fatalf("copy provenance did not survive SQLite round trip: %+v", provider.ModelMappingSchemes[0])
	}
}

func TestSQLiteStoreAPIKeysRoundTripAndClear(t *testing.T) {
	dbName := "routing_test_" + t.Name()
	dbPath := filepath.Join(t.TempDir(), "app.db")
	db := openRoutingTestDB(t, dbName, dbPath)
	store := NewSQLiteStoreWithDBName(dbName)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	ctx := context.Background()
	profile := domain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []domain.Provider{{
			ID: "p1", Name: "alpha", APIURL: "https://alpha.example", Position: 1, APIKey: "stale",
			APIKeys: []domain.ProviderAPIKey{
				{ID: " first ", Value: " first-secret ", Note: " daily "},
				{ID: "second", Value: "second-secret", Note: "backup"},
			},
			ActiveAPIKeyID: "second",
		}},
	}
	saved, err := store.SaveProfile(ctx, profile)
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	provider := saved.Providers[0]
	if len(provider.APIKeys) != 2 || provider.APIKeys[0].ID != "first" || provider.APIKeys[0].Value != "first-secret" ||
		provider.APIKeys[0].Note != "daily" || provider.ActiveAPIKeyID != "second" || provider.APIKey != "second-secret" {
		t.Fatalf("API key save round trip failed: %+v", provider)
	}

	// ReplaceAll 与 SaveProfile 共用事务写入，恢复快照时也必须同步兼容镜像。
	provider.ActiveAPIKeyID = "first"
	provider.APIKey = "stale-again"
	saved.Providers[0] = provider
	if err := store.ReplaceAll(ctx, domain.DefaultAppPreferences(), []domain.RouteProfile{saved}); err != nil {
		t.Fatalf("ReplaceAll: %v", err)
	}
	loaded, err := store.GetProfile(ctx, kernel.PlatformClaude)
	if err != nil {
		t.Fatalf("GetProfile after ReplaceAll: %v", err)
	}
	provider = loaded.Providers[0]
	if provider.ActiveAPIKeyID != "first" || provider.APIKey != "first-secret" || provider.EffectiveAPIKey() != "first-secret" {
		t.Fatalf("ReplaceAll did not persist active API key atomically: %+v", provider)
	}

	provider.APIKeys = []domain.ProviderAPIKey{}
	provider.ActiveAPIKeyID = "first"
	provider.APIKey = "deleted-secret"
	loaded.Providers[0] = provider
	cleared, err := store.SaveProfile(ctx, loaded)
	if err != nil {
		t.Fatalf("SaveProfile clear API keys: %v", err)
	}
	provider = cleared.Providers[0]
	if provider.APIKeys == nil || len(provider.APIKeys) != 0 || provider.ActiveAPIKeyID != "" || provider.APIKey != "" {
		t.Fatalf("clearing API keys failed: %+v", provider)
	}
	var apiKey, activeID, apiKeysJSON string
	if err := db.QueryRow(`SELECT api_key, active_api_key_id, api_keys_json FROM providers
		WHERE platform = 'claude' AND id = 'p1'`).Scan(&apiKey, &activeID, &apiKeysJSON); err != nil {
		t.Fatalf("query cleared API key columns: %v", err)
	}
	if apiKey != "" || activeID != "" || apiKeysJSON != "[]" {
		t.Fatalf("API key columns were not cleared atomically: api_key=%q active=%q json=%q", apiKey, activeID, apiKeysJSON)
	}
}
