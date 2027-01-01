package infrastructure

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/webdav"

	syncapp "portico/internal/configsync/application"
	d "portico/internal/configsync/domain"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	mcp "portico/internal/mcpgateway/infrastructure"
	obs "portico/internal/observability/application"
	price "portico/internal/observability/domain"
	obsinfra "portico/internal/observability/infrastructure"
	clients "portico/internal/platformproxy/application"
	cli "portico/internal/platformproxy/infrastructure"
	"portico/internal/plugins"
	routing "portico/internal/routing/application"
	r "portico/internal/routing/domain"
	routes "portico/internal/routing/infrastructure"
	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
	skills "portico/internal/skills/domain"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type device struct {
	home       string
	db         *sql.DB
	service    *syncapp.Service
	routes     *routing.Service
	prices     *obs.PricingService
	priceStore *obsinfra.CustomPriceStore
	plugins    *plugins.Service
	clients    *clients.Service
	mcp        *mcp.SQLiteStore
}

func testDAV(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	handler := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if user, password, ok := req.BasicAuth(); !ok || user != "tester" || password != "dav-only" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if req.Method == "PUT" && req.Header.Get("If-None-Match") != "*" {
			t.Error("missing create-only condition")
		}
		handler.ServeHTTP(w, req)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/dav", filepath.Join(dir, "迁移 测试", "Portico")
}

func newDevice(t *testing.T, endpoint, id, override string) *device {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, ".portico")
	must(t, os.MkdirAll(root, 0700))
	if override != "" {
		must(t, os.WriteFile(filepath.Join(root, obsinfra.PricingOverrideFileName), []byte(override), 0600))
	}
	name := "configsync_" + t.Name() + "_" + id
	must(t, storage.OpenConnection(storage.ConnectionConfig{Name: name, Driver: "sqlite", DSN: filepath.Join(root, "app.db")}))
	t.Cleanup(func() { _ = storage.CloseConnection(name) })
	db, err := storage.DB(name)
	must(t, err)
	repo := NewSQLiteStoreWithDBName(name)
	store := routes.NewSQLiteStoreWithDBName(name)
	priceStore := obsinfra.NewCustomPriceStoreOn(name)
	mcpStore := mcp.NewSQLiteStoreWithDBName(name)
	for _, init := range []func() error{repo.EnsureSchema, store.EnsureSchema, priceStore.EnsureSchema, mcpStore.EnsureSchema} {
		must(t, init())
	}
	prices := obs.NewPricingService(obsinfra.NewPricingService(), priceStore, nil, nil)
	must(t, prices.LoadCustomPrices(t.Context()))
	routesSvc := routing.NewService(store)
	const addr = "127.0.0.1:18100"
	platform := clients.NewService(map[kernel.Platform]clients.Manager{
		kernel.PlatformClaude: cli.NewClaudeManager(addr),
		kernel.PlatformCodex:  cli.NewCodexManager(addr),
		kernel.PlatformGemini: cli.NewGeminiManager(addr),
	})
	catalog := plugins.New(home, "http://"+addr+"/mcp", nil)
	catalog.Legacy = gateway.NewService(mcpStore, nil, nil)
	service := syncapp.NewService(repo, NewWebDAVClient(), routesSvc, "test")
	service.AttachWorkspace(catalog, prices, platform)
	_, err = service.SaveSyncSettings(t.Context(), d.SyncSettings{Endpoint: endpoint, Username: "tester", AppPassword: "dav-only", RemotePath: "/迁移 测试/Portico", SyncPassphrase: "snapshot-only"})
	must(t, err)
	return &device{home, db, service, routesSvc, prices, priceStore, catalog, platform, mcpStore}
}

func (dev *device) run(t *testing.T, request d.SyncRequest, restorePlugins, restoreClients bool) d.SyncResult {
	t.Helper()
	plan, err := dev.service.PreviewSync(t.Context(), request)
	must(t, err)
	if restorePlugins && len(plan.PluginConflicts) > 0 {
		t.Fatalf("plugin conflicts %v", plan.PluginConflicts)
	}
	result, err := dev.service.ConfirmSync(t.Context(), d.SyncConfirmation{Request: request, Token: plan.Token, AcceptConflict: true, RestorePlugins: restorePlugins, RestoreClients: restoreClients})
	must(t, err)
	if len(result.Warnings) > 0 {
		t.Fatal(result.Warnings)
	}
	return result
}

func (dev *device) seed(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	for _, platform := range []kernel.Platform{kernel.PlatformClaude, kernel.PlatformCodex, kernel.PlatformGemini} {
		saved, err := dev.routes.SaveProfile(ctx, r.RouteProfile{Platform: platform, Providers: []r.Provider{{Name: "Alpha", APIURL: "https://service.example", APIKey: "provider-only", Position: 1}}})
		must(t, err)
		saved.DefaultProviderID = &saved.Providers[0].ID
		_, err = dev.routes.SaveProfile(ctx, saved)
		must(t, err)
	}
	_, err := dev.prices.SaveCustomPrice(ctx, price.CustomPrice{Model: "Acme", InputPerMTok: 5, OutputPerMTok: 8})
	must(t, err)
	legacy := m.McpServer{Name: "legacy", Type: m.ServerTypeHTTP, URL: "https://legacy.example/mcp", AuthType: m.AuthTypeOAuth, Enabled: true}
	legacy.Normalize()
	must(t, dev.mcp.Create(ctx, &legacy))
	must(t, dev.mcp.SaveOAuthCredential(ctx, m.OAuthCredential{ServerID: legacy.ID, AccessToken: "oauth-only", RefreshToken: "refresh-only"}))
	cat, err := dev.plugins.Save("", "Tools", plugins.Draft{Title: "writer", Source: "---\nname: writer\ndescription: helper\n---\nWrite", Selected: true, Assets: map[string]string{"scripts/run": "YWJj"}, Executable: []string{"scripts/run"}})
	must(t, err)
	_, err = dev.plugins.Save(cat.Focus, "", plugins.Draft{Server: &m.McpServer{Name: "shell", Type: m.ServerTypeStdio, Command: "tool", Args: []string{"--secret", "arg-only"}, Env: map[string]string{"API_KEY": "env-only"}}, Selected: true})
	must(t, err)
	must(t, dev.plugins.Instructions(skills.Instructions{Text: "instructions-only", Clients: skills.Clients{Claude: true, Codex: true}}))
	must(t, dev.clients.Enable("claude"))
	must(t, dev.plugins.IndependentGateway("codex", true))
	return cat.Focus
}

func TestWorkSettingsAcrossDevices(t *testing.T) {
	ctx := t.Context()
	endpoint, dir := testDAV(t)
	src := newDevice(t, endpoint, "source", `{"override":{"input_cost_per_token":0.000013},"local":{"input_cost_per_token":0.000001}}`)
	pid := src.seed(t)
	must(t, src.service.TestConnection(ctx))
	ui := d.UIPreferences{Theme: "dark", Locale: "en"}
	request := d.SyncRequest{Action: "upload", UI: ui}
	version := src.run(t, request, false, false).Version
	data, err := os.ReadFile(filepath.Join(dir, version.ID))
	must(t, err)
	if bytes.Contains(data, []byte("provider-only")) || bytes.Contains(data, []byte("instructions-only")) {
		t.Fatal("plaintext on WebDAV")
	}
	snapshot, _, err := syncapp.DecryptSnapshot(data, "snapshot-only")
	must(t, err)
	raw, err := json.Marshal(snapshot)
	must(t, err)
	for _, value := range []string{"oauth-only", "refresh-only", "dav-only", "snapshot-only", src.home, "sync_settings", "session_bindings", "request_logs", "mcp_oauth_credentials"} {
		if strings.Contains(string(raw), value) {
			t.Fatalf("nonportable field %s", value)
		}
	}
	for _, value := range []string{"env-only", "arg-only", "provider-only", "instructions-only"} {
		if !strings.Contains(string(raw), value) {
			t.Fatalf("missing setting %s", value)
		}
	}
	must(t, src.prices.DeleteCustomPrice(ctx, "Acme"))
	newest := src.run(t, request, false, false).Version
	if version.ID == newest.ID {
		t.Fatal("history replaced")
	}
	const localFile = `{"local":{"input_cost_per_token":0.000007}}`
	dst := newDevice(t, endpoint, "target", localFile)
	versions, err := dst.service.ListSnapshots(ctx, false)
	must(t, err)
	if len(versions) != 2 || versions[0].ID != newest.ID || versions[1].ID != version.ID {
		t.Fatalf("history %v", versions)
	}
	if _, err = dst.service.PreviewSync(ctx, d.SyncRequest{Action: "upload"}); !errors.Is(err, syncapp.ErrEmpty) {
		t.Fatal(err)
	}
	must(t, os.MkdirAll(filepath.Join(dst.home, ".codex"), 0700))
	instructions := filepath.Join(dst.home, ".codex", "AGENTS.md")
	must(t, os.WriteFile(instructions, []byte("user instructions\n"), 0600))
	must(t, dst.mcp.SaveOAuthCredential(ctx, m.OAuthCredential{ServerID: 99, AccessToken: "local-token"}))
	restore := d.SyncRequest{Action: "restore", Version: version.ID, UI: d.UIPreferences{Theme: "light", Locale: "zh"}}
	preview, err := dst.service.PreviewSync(ctx, restore)
	must(t, err)
	summary, err := json.Marshal(preview)
	must(t, err)
	if bytes.Contains(summary, []byte("-only")) || len(preview.Commands) != 1 || len(preview.OAuth) != 1 || len(preview.PluginConflicts) > 0 {
		t.Fatalf("unexpected preview %s", summary)
	}
	if _, err = os.Stat(filepath.Join(dst.home, ".portico", "plugins.json")); !os.IsNotExist(err) {
		t.Fatal("preview wrote catalog")
	}
	result := dst.run(t, restore, true, true)
	if result.UI != ui || result.Rollback == "" || result.Version.ID != version.ID {
		t.Fatal(result)
	}
	for _, profile := range []r.RouteProfile{snapshot.Backend.ClaudeProfile, snapshot.Backend.CodexProfile, snapshot.Backend.GeminiProfile} {
		got, err := dst.routes.GetProfile(ctx, profile.Platform.String())
		must(t, err)
		if len(got.Providers) != 1 || got.Providers[0].APIKey != "provider-only" || got.DefaultProviderID == nil || *got.DefaultProviderID != profile.Providers[0].ID {
			t.Fatal("provider identity or key lost")
		}
	}
	after, err := dst.plugins.ExportSync()
	must(t, err)
	if !bytes.Equal(after, snapshot.Workspace.Plugins) {
		t.Fatal("imported skill, MCP or instructions differ")
	}
	for _, client := range []string{"codex", "claude"} {
		link := filepath.Join(dst.home, "."+client, "skills", "writer")
		target, err := os.Readlink(link)
		must(t, err)
		if target != filepath.Join(dst.home, ".portico", "plugins", pid, "skills", "writer") {
			t.Fatalf("wrong link %s", target)
		}
		script, err := os.Stat(filepath.Join(link, "scripts", "run"))
		must(t, err)
		if script.Mode()&0100 == 0 {
			t.Fatal("executable bit lost")
		}
	}
	body, err := os.ReadFile(instructions)
	must(t, err)
	if !strings.Contains(string(body), "user instructions") || !strings.Contains(string(body), "instructions-only") {
		t.Fatal("instruction merge")
	}
	status, err := dst.clients.GetStatus("claude")
	must(t, err)
	connected, err := dst.plugins.GatewayStatus("codex")
	must(t, err)
	if !status.Enabled || !connected {
		t.Fatal("connections not restored")
	}
	cred, err := dst.mcp.GetOAuthCredential(ctx, 99)
	must(t, err)
	if cred == nil || cred.AccessToken != "local-token" {
		t.Fatal("local credentials changed")
	}
	for _, service := range []*obs.PricingService{dst.prices, obs.NewPricingService(obsinfra.NewPricingService(), dst.priceStore, nil, nil)} {
		must(t, service.LoadCustomPrices(ctx))
		prices, err := service.ListCustomPrices(ctx)
		must(t, err)
		if len(prices) != 1 || prices[0].Model != "Acme" || service.Overrides()["override"].InputCostPerToken != 0.000013 || service.Overrides()["local"].InputCostPerToken != 0.000007 {
			t.Fatal("prices or local precedence lost")
		}
	}
	file, err := os.ReadFile(filepath.Join(dst.home, ".portico", obsinfra.PricingOverrideFileName))
	must(t, err)
	if string(file) != localFile {
		t.Fatal("local file overwritten")
	}
	backups, err := dst.service.ListSnapshots(ctx, true)
	must(t, err)
	if len(backups) != 1 || backups[0].ID != result.Rollback {
		t.Fatal("backup not listed")
	}
	_, err = dst.service.SaveSyncSettings(ctx, d.SyncSettings{})
	must(t, err)
	reverted := dst.run(t, d.SyncRequest{Action: "rollback", Version: result.Rollback, Passphrase: "snapshot-only", UI: ui}, true, false)
	if reverted.UI != restore.UI {
		t.Fatal("wrong local preferences")
	}
	catalog, err := dst.plugins.List()
	must(t, err)
	if len(catalog.Plugins) != 0 {
		t.Fatal("backup failed to remove restored plugins")
	}
	body, err = os.ReadFile(instructions)
	must(t, err)
	if string(body) != "user instructions\n" {
		t.Fatal("personal instructions changed")
	}
	settings, err := dst.service.GetSyncSettings(ctx)
	must(t, err)
	if settings.SyncPassphrase != "" {
		t.Fatal("temporary passphrase persisted")
	}
}

func TestRestoreRollsBackFilesAndDatabase(t *testing.T) {
	endpoint, _ := testDAV(t)
	source := newDevice(t, endpoint, "source", "")
	source.seed(t)
	source.run(t, d.SyncRequest{Action: "upload"}, false, false)
	dst := newDevice(t, endpoint, "target", "")
	ctx := t.Context()
	_, err := dst.prices.SaveCustomPrice(ctx, price.CustomPrice{Model: "Original", InputPerMTok: 3})
	must(t, err)
	original, err := dst.plugins.Save("", "Existing", plugins.Draft{Source: "---\nname: original\ndescription: local\n---\nOriginal skill", Selected: true})
	must(t, err)
	must(t, dst.plugins.Instructions(skills.Instructions{Text: "local", Clients: skills.Clients{Codex: true}}))
	before, err := dst.plugins.ExportSync()
	must(t, err)
	_, err = dst.db.Exec("CREATE TRIGGER stop_restore BEFORE INSERT ON model_custom_prices BEGIN SELECT RAISE(ABORT,'failed deliberately'); END")
	must(t, err)
	req := d.SyncRequest{Action: "restore"}
	plan, err := dst.service.PreviewSync(ctx, req)
	must(t, err)
	if !plan.Conflict || len(plan.PluginConflicts) > 0 {
		t.Fatalf("review %+v", plan)
	}
	_, err = dst.service.ConfirmSync(ctx, d.SyncConfirmation{Token: plan.Token, Request: req, RestorePlugins: true, RestoreClients: true, AcceptConflict: true})
	if err == nil || !strings.Contains(err.Error(), "failed deliberately") {
		t.Fatalf("expected storage failure, got %v", err)
	}
	after, err := dst.plugins.ExportSync()
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("catalog did not roll back")
	}
	for _, client := range []string{"claude", "codex"} {
		dir := filepath.Join(dst.home, "."+client, "skills")
		prev, err := os.Readlink(filepath.Join(dir, "original"))
		must(t, err)
		if !strings.Contains(prev, original.Focus) {
			t.Fatal("old skill not restored")
		}
		if _, err = os.Lstat(filepath.Join(dir, "writer")); !os.IsNotExist(err) {
			t.Fatal("new client link remained")
		}
	}
	body, err := os.ReadFile(filepath.Join(dst.home, ".codex", "AGENTS.md"))
	must(t, err)
	if !strings.Contains(string(body), "local") || strings.Contains(string(body), "instructions-only") {
		t.Fatal("instruction rollback failed")
	}
	profile, err := routes.NewSQLiteStoreWithDBName("configsync_"+t.Name()+"_target").GetProfile(ctx, kernel.PlatformClaude)
	must(t, err)
	prices, err := dst.prices.ListCustomPrices(ctx)
	must(t, err)
	if len(profile.Providers) > 0 || len(prices) != 1 || prices[0].Model != "Original" {
		t.Fatal("database partially replaced")
	}
	status, err := dst.clients.GetStatus("claude")
	must(t, err)
	if status.Enabled {
		t.Fatal("client connected after failed restore")
	}
	backups, err := dst.service.ListSnapshots(ctx, true)
	must(t, err)
	if len(backups) != 1 {
		t.Fatal("backup unavailable after failure")
	}
}

func TestExternalClientConflictCanSkipPlugins(t *testing.T) {
	endpoint, _ := testDAV(t)
	src := newDevice(t, endpoint, "a", "")
	src.seed(t)
	src.run(t, d.SyncRequest{Action: "upload"}, false, false)
	dst := newDevice(t, endpoint, "b", "")
	external := filepath.Join(dst.home, ".codex", "skills", "writer")
	must(t, os.MkdirAll(external, 0700))
	file := filepath.Join(external, "SKILL.md")
	must(t, os.WriteFile(file, []byte("personal"), 0600))
	req := d.SyncRequest{Action: "restore"}
	plan, err := dst.service.PreviewSync(t.Context(), req)
	must(t, err)
	if len(plan.PluginConflicts) != 1 || !strings.Contains(plan.PluginConflicts[0], "writer") {
		t.Fatalf("conflicts %v", plan.PluginConflicts)
	}
	_, err = dst.service.ConfirmSync(t.Context(), d.SyncConfirmation{Token: plan.Token, Request: req, RestorePlugins: true, AcceptConflict: true})
	if !errors.Is(err, syncapp.ErrConflict) {
		t.Fatalf("unmanaged collision %v", err)
	}
	dst.run(t, req, false, false)
	raw, err := os.ReadFile(file)
	must(t, err)
	if string(raw) != "personal" {
		t.Fatal("external skill changed")
	}
	catalog, err := dst.plugins.List()
	must(t, err)
	profile, err := dst.routes.GetProfile(t.Context(), "claude")
	must(t, err)
	connected, err := dst.plugins.GatewayStatus("codex")
	must(t, err)
	if len(catalog.Plugins) > 0 || len(profile.Providers) != 1 || connected {
		t.Fatal("unexpected restore scope")
	}
}

func TestRestoreIsolatesClientFilesAndRechecksAfterPreview(t *testing.T) {
	ctx := t.Context()
	endpoint, _ := testDAV(t)
	src := newDevice(t, endpoint, "old", "")
	src.seed(t)
	must(t, src.clients.Enable("codex"))
	must(t, src.clients.Enable("gemini"))
	src.run(t, d.SyncRequest{Action: "upload"}, false, false)
	dst := newDevice(t, endpoint, "new", "")
	claude := filepath.Join(dst.home, ".claude", "settings.json")
	codex := filepath.Join(dst.home, ".codex", "config.toml")
	for _, file := range []string{claude, codex} {
		must(t, os.MkdirAll(filepath.Dir(file), 0700))
	}
	req := d.SyncRequest{Action: "restore"}
	plan, err := dst.service.PreviewSync(ctx, req)
	must(t, err)
	if len(plan.ClientIssues) != 0 {
		t.Fatal(plan.ClientIssues)
	}
	const local = `{"env":{"ANTHROPIC_AUTH_TOKEN":"local-only"}}`
	must(t, os.WriteFile(claude, []byte(local), 0600))
	_, err = dst.service.ConfirmSync(ctx, d.SyncConfirmation{Request: req, Token: plan.Token, AcceptConflict: true, RestoreClients: true})
	if !errors.Is(err, syncapp.ErrStale) {
		t.Fatalf("changed CLI file was not detected: %v", err)
	}
	backups, err := dst.service.ListSnapshots(ctx, true)
	must(t, err)
	if len(backups) != 0 {
		t.Fatal("restore started after CLI changes")
	}
	target := filepath.Join(dst.home, "external.json")
	must(t, os.Rename(claude, target))
	must(t, os.Symlink(target, claude))
	must(t, os.WriteFile(codex, []byte("[broken\n"), 0600))
	plan, err = dst.service.PreviewSync(ctx, req)
	must(t, err)
	for _, issue := range []string{"gateway/codex", "relay/codex", "relay/claude"} {
		if !slices.Contains(plan.ClientIssues, issue) {
			t.Fatalf("missing %q: %v", issue, plan.ClientIssues)
		}
	}
	for _, change := range plan.Changes {
		if change.Group == "relay" && !slices.Equal(change.Added, []string{"gemini"}) || change.Group == "gateway" {
			t.Fatalf("unavailable connection offered: %+v", change)
		}
	}
	dst.run(t, req, false, true)
	linked, err := os.Readlink(claude)
	must(t, err)
	raw, err := os.ReadFile(target)
	must(t, err)
	toml, err := os.ReadFile(codex)
	must(t, err)
	if linked != target || string(raw) != local || string(toml) != "[broken\n" {
		t.Fatal("external CLI configuration modified")
	}
	status, err := dst.clients.GetStatus("gemini")
	must(t, err)
	profile, err := dst.routes.GetProfile(ctx, "claude")
	must(t, err)
	if !status.Enabled || len(profile.Providers) != 1 {
		t.Fatal("one unreadable client blocked other configuration")
	}
	upload, err := dst.service.PreviewSync(ctx, d.SyncRequest{Action: "upload"})
	must(t, err)
	if !upload.Conflict || !slices.Contains(upload.ClientIssues, "gateway/codex") {
		t.Fatal("upload did not warn about missing settings")
	}
}
