package application

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configsyncdomain "portico/internal/configsync/domain"
	obs "portico/internal/observability/application"
	prices "portico/internal/observability/domain"
	platform "portico/internal/platformproxy/application"
	proxy "portico/internal/platformproxy/domain"
	"portico/internal/plugins"
	routingapp "portico/internal/routing/application"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
	mp "portico/resources/model-pricing"
)

type fakeSettingsRepo struct {
	settings configsyncdomain.SyncSettings
	routing  *syncRoutingRepoStub
	last     string
	prices   []prices.CustomPrice
}

func (r *fakeSettingsRepo) LastVersion(context.Context) (string, error)       { return r.last, nil }
func (r *fakeSettingsRepo) RememberVersion(_ context.Context, v string) error { r.last = v; return nil }
func (r *fakeSettingsRepo) ReplaceWorkspace(ctx context.Context, pref routingdomain.AppPreferences, profiles []routingdomain.RouteProfile, w *configsyncdomain.Workspace) error {
	if w != nil {
		r.prices = w.Prices
	}
	return r.routing.ReplaceAll(ctx, pref, profiles)
}
func (*fakeSettingsRepo) SyncedOverrides(context.Context) (map[string]mp.PricingEntry, error) {
	return nil, nil
}
func (r *fakeSettingsRepo) List(context.Context) ([]prices.CustomPrice, error) { return r.prices, nil }
func (r *fakeSettingsRepo) Upsert(context.Context, prices.CustomPrice) error {
	panic("unexpected Upsert")
}
func (r *fakeSettingsRepo) Delete(context.Context, string) error { panic("unexpected Delete") }

type fakeManager struct{ on bool }

func (m *fakeManager) ProxyStatus() (proxy.Status, error)   { return proxy.Status{Enabled: m.on}, nil }
func (m *fakeManager) ProxyConfigRevision() (string, error) { return "test", nil }
func (m *fakeManager) EnableProxy() error                   { m.on = true; return nil }
func (m *fakeManager) DisableProxy() error                  { m.on = false; return nil }

func (r *fakeSettingsRepo) GetSettings(_ context.Context) (configsyncdomain.SyncSettings, error) {
	return r.settings, nil
}

func (r *fakeSettingsRepo) SaveSettings(_ context.Context, settings configsyncdomain.SyncSettings) (configsyncdomain.SyncSettings, error) {
	r.settings = settings
	return settings, nil
}

type fakeRemote struct {
	files   map[string][]byte
	uploads int
}

func (f *fakeRemote) List(context.Context, configsyncdomain.SyncSettings) ([]string, error) {
	return slices.Sorted(maps.Keys(f.files)), nil
}

func newFakeRemote() *fakeRemote {
	return &fakeRemote{files: map[string][]byte{}}
}

func (f *fakeRemote) TestConnection(_ context.Context, _ configsyncdomain.SyncSettings) error {
	return nil
}

func (f *fakeRemote) Upload(_ context.Context, _ configsyncdomain.SyncSettings, filename string, payload []byte) error {
	f.uploads++
	f.files[filename] = append([]byte(nil), payload...)
	return nil
}

func (f *fakeRemote) Download(_ context.Context, _ configsyncdomain.SyncSettings, filename string) ([]byte, error) {
	if data, ok := f.files[filename]; ok {
		return data, nil
	}
	return nil, ErrRemoteSnapshotNotFound
}

type syncRoutingRepoStub struct {
	prefs           routingdomain.AppPreferences
	profiles        map[kernel.Platform]routingdomain.RouteProfile
	replaceAllCalls int
	saveProfileHits int
	savePrefHits    int
}

func (r *syncRoutingRepoStub) GetProfile(_ context.Context, platform kernel.Platform) (routingdomain.RouteProfile, error) {
	if profile, ok := r.profiles[platform]; ok {
		return profile, nil
	}
	return routingdomain.RouteProfile{Platform: platform}, nil
}

func (r *syncRoutingRepoStub) SaveProfile(_ context.Context, profile routingdomain.RouteProfile) (routingdomain.RouteProfile, error) {
	r.saveProfileHits++
	r.profiles[profile.Platform] = profile
	return profile, nil
}

func (r *syncRoutingRepoStub) GetAppPreferences(_ context.Context) (routingdomain.AppPreferences, error) {
	return r.prefs, nil
}

func (r *syncRoutingRepoStub) SaveAppPreferences(_ context.Context, preferences routingdomain.AppPreferences) (routingdomain.AppPreferences, error) {
	r.savePrefHits++
	r.prefs = preferences
	return preferences, nil
}

func (r *syncRoutingRepoStub) ReplaceAll(_ context.Context, preferences routingdomain.AppPreferences, profiles []routingdomain.RouteProfile) error {
	r.replaceAllCalls++
	r.prefs = preferences
	for _, profile := range profiles {
		r.profiles[profile.Platform] = profile
	}
	return nil
}

func newSyncTestService(t *testing.T, remote *fakeRemote) (*Service, *syncRoutingRepoStub) {
	t.Helper()
	routingRepo := &syncRoutingRepoStub{
		prefs: routingdomain.AppPreferences{ShowHeatmap: true, ProxyEnabled: true, ProxyURL: "http://127.0.0.1:7890"},
		profiles: map[kernel.Platform]routingdomain.RouteProfile{
			kernel.PlatformClaude: {
				Platform: kernel.PlatformClaude,
				Providers: []routingdomain.Provider{
					{ID: "p1", Name: "alpha", APIURL: "https://api.example.com", APIKey: "sk", Position: 1},
				},
			},
			kernel.PlatformCodex:  {Platform: kernel.PlatformCodex},
			kernel.PlatformGemini: {Platform: kernel.PlatformGemini},
		},
	}
	settingsRepo := &fakeSettingsRepo{settings: configsyncdomain.SyncSettings{
		Endpoint:       "https://dav.example.com",
		Username:       "user",
		AppPassword:    "app-pass",
		RemotePath:     "/Portico",
		SyncPassphrase: "sync-secret",
	}}
	settingsRepo.routing = routingRepo
	settingsRepo.prices = []prices.CustomPrice{}
	service := NewService(settingsRepo, remote, routingapp.NewService(routingRepo), "1.0.0")
	pricing, err := mp.NewService()
	if err != nil {
		t.Fatal(err)
	}
	service.AttachWorkspace(plugins.New(t.TempDir(), "http://127.0.0.1:18100/mcp", nil), obs.NewPricingService(pricing, settingsRepo, nil, nil), platform.NewService(map[kernel.Platform]platform.Manager{kernel.PlatformClaude: &fakeManager{}, kernel.PlatformCodex: &fakeManager{}, kernel.PlatformGemini: &fakeManager{}}))
	service.now = func() time.Time { return time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC) }
	service.hostname = func() (string, error) { return "test-device", nil }
	service.rollbackDir = t.TempDir()
	return service, routingRepo
}

func syncRequest(t *testing.T, s *Service, req configsyncdomain.SyncRequest) configsyncdomain.SyncResult {
	t.Helper()
	preview, err := s.PreviewSync(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ConfirmSync(t.Context(), configsyncdomain.SyncConfirmation{Request: req, Token: preview.Token, AcceptConflict: true, RestorePlugins: true})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func uploadTest(t *testing.T, s *Service) configsyncdomain.RemoteSnapshotMeta {
	t.Helper()
	return syncRequest(t, s, configsyncdomain.SyncRequest{Action: uploadAction, UI: configsyncdomain.UIPreferences{Theme: "dark", Locale: "zh"}}).Version
}

func TestPushThenPullSnapshotEndToEnd(t *testing.T) {
	remote := newFakeRemote()
	service, _ := newSyncTestService(t, remote)
	ctx := context.Background()

	meta := uploadTest(t, service)
	if remote.uploads != 1 {
		t.Fatalf("expected exactly one upload, got %d", remote.uploads)
	}
	if meta.DeviceName != "test-device" || meta.UpdatedAt != "2026-07-07T12:00:00Z" {
		t.Fatalf("unexpected push meta: %+v", meta)
	}

	other, _ := newSyncTestService(t, remote)
	result := syncRequest(t, other, configsyncdomain.SyncRequest{Action: restoreAction})
	snapshot, _, err := other.capture(ctx, result.UI)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Backend.AppPreferences.ProxyEnabled || snapshot.Backend.AppPreferences.ProxyURL != "http://127.0.0.1:7890" {
		t.Fatalf("preferences lost in round trip: %+v", snapshot.Backend.AppPreferences)
	}
	providers := snapshot.Backend.ClaudeProfile.Providers
	if len(providers) != 1 || providers[0].Name != "alpha" || providers[0].APIKey != "sk" {
		t.Fatalf("claude providers lost in round trip: %+v", providers)
	}
	if snapshot.UI.Theme != "dark" || snapshot.UI.Locale != "zh" {
		t.Fatalf("ui preferences lost in round trip: %+v", snapshot.UI)
	}
}

func TestValidateSnapshotAcceptsLegacyAPIKeyFormat(t *testing.T) {
	snapshot := sampleSnapshot()
	provider := snapshot.Backend.ClaudeProfile.Providers[0]
	if provider.APIKeys != nil || provider.ActiveAPIKeyID != "" {
		t.Fatalf("legacy fixture unexpectedly contains API key collection: %+v", provider)
	}
	validated, err := validateSnapshot(snapshot)
	if err != nil {
		t.Fatalf("validate legacy snapshot: %v", err)
	}
	provider = validated.Backend.ClaudeProfile.Providers[0]
	if len(provider.APIKeys) != 1 || provider.APIKeys[0].ID != "legacy" || provider.APIKeys[0].Value != "sk-alpha" ||
		provider.ActiveAPIKeyID != "legacy" || provider.APIKey != "sk-alpha" {
		t.Fatalf("legacy snapshot API key was not preserved: %+v", provider)
	}
}

func TestPullSnapshotFailsWithWrongPassphrase(t *testing.T) {
	remote := newFakeRemote()
	service, _ := newSyncTestService(t, remote)
	ctx := context.Background()

	uploadTest(t, service)
	service.repo.(*fakeSettingsRepo).settings.SyncPassphrase = "different-secret"
	if _, err := service.PreviewSync(ctx, configsyncdomain.SyncRequest{Action: restoreAction}); !errors.Is(err, ErrPassphrase) {
		t.Fatal("expected pull with wrong passphrase to fail")
	}
}

func TestGetRemoteSnapshotMetaWhenRemoteEmpty(t *testing.T) {
	service, _ := newSyncTestService(t, newFakeRemote())
	meta, err := service.ListSnapshots(t.Context(), false)
	if err != nil {
		t.Fatalf("expected missing remote snapshot to be reported without error, got %v", err)
	}
	if len(meta) > 0 {
		t.Fatalf("expected meta.Exists=false, got %+v", meta)
	}
}

func addV2(t *testing.T, s *Service, backend configsyncdomain.BackendSnapshot) {
	t.Helper()
	data, err := json.Marshal(configsyncdomain.ConfigSnapshot{Backend: backend})
	if err != nil {
		t.Fatal(err)
	}
	envelope, _, err := sealEnvelope(data, 2, s.repo.(*fakeSettingsRepo).settings.SyncPassphrase, "legacy", "1", s.now())
	if err != nil {
		t.Fatal(err)
	}
	s.remote.(*fakeRemote).files[configsyncdomain.LegacyRemoteSnapshotFileV2] = envelope
}

func TestApplySnapshotUsesSingleAtomicReplace(t *testing.T) {
	service, routingRepo := newSyncTestService(t, newFakeRemote())
	snapshot := configsyncdomain.BackendSnapshot{
		AppPreferences: routingdomain.AppPreferences{ShowHeatmap: true, ProxyURL: ""},
		ClaudeProfile: routingdomain.RouteProfile{
			Platform: kernel.PlatformClaude,
			Providers: []routingdomain.Provider{
				{ID: "p2", Name: "beta", APIURL: "https://beta.example.com", APIKey: "sk2", Position: 1},
			},
		},
		CodexProfile:  routingdomain.RouteProfile{Platform: kernel.PlatformCodex},
		GeminiProfile: routingdomain.RouteProfile{Platform: kernel.PlatformGemini},
	}

	addV2(t, service, snapshot)
	syncRequest(t, service, configsyncdomain.SyncRequest{Action: restoreAction})
	if routingRepo.replaceAllCalls != 1 {
		t.Fatalf("expected exactly one ReplaceAll call, got %d", routingRepo.replaceAllCalls)
	}
	if routingRepo.saveProfileHits != 0 || routingRepo.savePrefHits != 0 {
		t.Fatalf("expected no piecemeal writes, got profiles=%d prefs=%d", routingRepo.saveProfileHits, routingRepo.savePrefHits)
	}
	if got := routingRepo.profiles[kernel.PlatformClaude].Providers[0].Name; got != "beta" {
		t.Fatalf("claude profile not replaced, got provider %q", got)
	}
}

func TestApplySnapshotRejectsMismatchedPlatform(t *testing.T) {
	service, _ := newSyncTestService(t, newFakeRemote())
	snapshot := configsyncdomain.BackendSnapshot{
		ClaudeProfile: routingdomain.RouteProfile{Platform: kernel.PlatformCodex},
		CodexProfile:  routingdomain.RouteProfile{Platform: kernel.PlatformCodex},
		GeminiProfile: routingdomain.RouteProfile{Platform: kernel.PlatformGemini},
	}
	addV2(t, service, snapshot)
	if _, err := service.PreviewSync(t.Context(), configsyncdomain.SyncRequest{Action: restoreAction}); err == nil {
		t.Fatal("expected mismatched platform snapshot to be rejected")
	}
}

func loadV1Fixture(t *testing.T) []byte {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("testdata", "snapshot_v1_from_v1.0.0.enc.json"))
	if err != nil {
		t.Fatalf("read v1 fixture: %v", err)
	}
	return payload
}

func TestPushSnapshotPreservesLegacyFile(t *testing.T) {
	remote := newFakeRemote()
	legacy := loadV1Fixture(t)
	remote.files[configsyncdomain.LegacyRemoteSnapshotFileV1] = legacy
	service, _ := newSyncTestService(t, remote)

	service.repo.(*fakeSettingsRepo).settings.SyncPassphrase = "fixture-pass"
	meta := uploadTest(t, service)
	if meta.SchemaVersion != configsyncdomain.SchemaVersion {
		t.Fatalf("pushed schema version = %d", meta.SchemaVersion)
	}
	if _, ok := remote.files[meta.ID]; !ok || !strings.HasPrefix(meta.ID, archivePrefix) {
		t.Fatalf("v3 file not written: %v", meta)
	}
	if string(remote.files[configsyncdomain.LegacyRemoteSnapshotFileV1]) != string(legacy) {
		t.Fatal("push must not touch the v1 file")
	}
}

func TestPullSnapshotFallsBackToV1File(t *testing.T) {
	remote := newFakeRemote()
	remote.files[configsyncdomain.LegacyRemoteSnapshotFileV1] = loadV1Fixture(t)
	service, _ := newSyncTestService(t, remote)
	service.repo.(*fakeSettingsRepo).settings.SyncPassphrase = "fixture-pass"
	ctx := context.Background()

	result := syncRequest(t, service, configsyncdomain.SyncRequest{Action: restoreAction})
	if !result.Version.Exists || result.Version.SchemaVersion != 1 {
		t.Fatal(result)
	}
	snapshot, _, err := service.capture(ctx, result.UI)
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshot.Backend.ClaudeProfile.Providers[0].ID; got != kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha") {
		t.Fatalf("v1 pull must be converted before reaching callers, got id %q", got)
	}
}

func TestPullSnapshotPicksNewerOfV1AndV2(t *testing.T) {
	// 两次推送时间分别早于和晚于 v1 夹具的更新时间。
	cases := []struct {
		name     string
		pushedAt time.Time
		wantV2   bool
	}{
		{name: "v1 device pushed later", pushedAt: time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC), wantV2: false},
		{name: "upgraded device pushed later", pushedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), wantV2: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			remote := newFakeRemote()
			service, _ := newSyncTestService(t, remote)
			service.repo.(*fakeSettingsRepo).settings.SyncPassphrase = "fixture-pass"
			service.now = func() time.Time { return tc.pushedAt }
			ctx := context.Background()
			backend, err := service.buildBackend(ctx)
			if err != nil {
				t.Fatal(err)
			}
			addV2(t, service, backend)
			remote.files[configsyncdomain.LegacyRemoteSnapshotFileV1] = loadV1Fixture(t)

			result := syncRequest(t, service, configsyncdomain.SyncRequest{Action: restoreAction})
			meta := result.Version
			snapshot, _, err := service.capture(ctx, result.UI)
			if err != nil {
				t.Fatal(err)
			}
			gotV2 := snapshot.Backend.ClaudeProfile.Providers[0].ID == "p1"
			if gotV2 != tc.wantV2 || (meta.SchemaVersion == 2) != tc.wantV2 {
				t.Fatalf("picked wrong file: v2=%v meta=%+v providers=%+v", gotV2, meta, snapshot.Backend.ClaudeProfile.Providers)
			}
		})
	}
}

func TestPreviewGuards(t *testing.T) {
	ctx := t.Context()
	remote := newFakeRemote()
	a, repo := newSyncTestService(t, remote)
	b, _ := newSyncTestService(t, remote)
	req := configsyncdomain.SyncRequest{Action: uploadAction}
	preview, err := a.PreviewSync(ctx, req)
	if err != nil || preview.Remote.Exists || remote.uploads > 0 {
		t.Fatalf("first preview: %+v, %v", preview, err)
	}
	confirm := func(p configsyncdomain.SyncPreview, accept bool) error {
		_, err := a.ConfirmSync(ctx, configsyncdomain.SyncConfirmation{Token: p.Token, Request: req, AcceptConflict: accept})
		return err
	}
	first := uploadTest(t, b)
	if err := confirm(preview, true); !errors.Is(err, ErrStale) {
		t.Fatalf("remote race: %v", err)
	}
	preview, err = a.PreviewSync(ctx, req)
	if err != nil || !preview.Conflict {
		t.Fatalf("expected conflict: %+v, %v", preview, err)
	}
	if err = confirm(preview, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("unconfirmed conflict: %v", err)
	}
	if err = confirm(preview, true); !errors.Is(err, ErrStale) {
		t.Fatalf("token reused: %v", err)
	}
	preview, err = a.PreviewSync(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	repo.prefs.ShowHomeTitle = !repo.prefs.ShowHomeTitle
	if err = confirm(preview, true); !errors.Is(err, ErrStale) {
		t.Fatalf("local race: %v", err)
	}
	preview, err = a.PreviewSync(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	at := a.now()
	a.now = func() time.Time { return at.Add(11 * time.Minute) }
	if err = confirm(preview, true); !errors.Is(err, ErrStale) {
		t.Fatalf("expired preview: %v", err)
	}
	if len(remote.files) != 1 || remote.uploads != 1 {
		t.Fatal("guard failed, cloud changed")
	}
	next := uploadTest(t, a)
	if len(remote.files) != 2 || next.ID == first.ID {
		t.Fatal("cloud history replaced")
	}
	preview, err = a.PreviewSync(ctx, req)
	if err != nil || preview.Conflict {
		t.Fatalf("unexpected same-device conflict: %v, %+v", err, preview)
	}
	remote.files[next.ID] = remote.files[first.ID]
	if err = confirm(preview, true); !errors.Is(err, ErrStale) {
		t.Fatalf("replaced file: %v", err)
	}
}

func TestEmptyDeviceAndInvalidRestoreDoNotWrite(t *testing.T) {
	remote := newFakeRemote()
	src, _ := newSyncTestService(t, remote)
	version := uploadTest(t, src)
	target, repo := newSyncTestService(t, remote)
	repo.profiles = map[kernel.Platform]routingdomain.RouteProfile{}
	if _, err := target.PreviewSync(t.Context(), configsyncdomain.SyncRequest{Action: uploadAction}); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty upload %v", err)
	}
	for _, req := range []configsyncdomain.SyncRequest{{Action: restoreAction, Passphrase: "wrong"}, {Action: restoreAction, Version: "../" + version.ID}, {Action: "other"}, {Action: rollbackAction, Version: "../etc"}} {
		if _, err := target.PreviewSync(t.Context(), req); err == nil {
			t.Fatalf("invalid request accepted: %v", req.Action)
		}
	}
	files, err := os.ReadDir(target.rollbackDir)
	if err != nil || len(files) != 0 || repo.replaceAllCalls != 0 || remote.uploads != 1 {
		t.Fatal("side effect before confirmation")
	}
}

type racingRemote struct {
	*fakeRemote
	competing map[string][]byte
}

func (r *racingRemote) Upload(ctx context.Context, settings configsyncdomain.SyncSettings, name string, payload []byte) error {
	maps.Copy(r.files, r.competing)
	return r.fakeRemote.Upload(ctx, settings, name, payload)
}

func TestSimultaneousUploadsKeepBothVersionsAndReportConflict(t *testing.T) {
	a, b := newFakeRemote(), newFakeRemote()
	first, _ := newSyncTestService(t, a)
	second, _ := newSyncTestService(t, b)
	uploadTest(t, first)
	second.remote = &racingRemote{b, a.files}
	req := configsyncdomain.SyncRequest{Action: uploadAction}
	p, err := second.PreviewSync(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = second.ConfirmSync(t.Context(), configsyncdomain.SyncConfirmation{Request: req, Token: p.Token})
	if !errors.Is(err, ErrConcurrent) || len(b.files) != 2 || second.repo.(*fakeSettingsRepo).last != "" {
		t.Fatalf("concurrent append: %v (%d files)", err, len(b.files))
	}
	for _, data := range b.files {
		if _, _, err := DecryptSnapshot(data, "sync-secret"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLegacyRestorePreservesCurrentWorkspace(t *testing.T) {
	service, _ := newSyncTestService(t, newFakeRemote())
	ctx := t.Context()
	repo := service.repo.(*fakeSettingsRepo)
	repo.prices = []prices.CustomPrice{{Model: "today", InputPerMTok: 1}}
	p := service.plugins.(*plugins.Service)
	_, err := p.Save("", "local", plugins.Draft{Selected: true, Source: "---\nname: report\ndescription: local\n---\nLocal"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := p.ExportSync()
	if err != nil {
		t.Fatal(err)
	}
	addV2(t, service, sampleSnapshot().Backend)
	req := configsyncdomain.SyncRequest{Action: restoreAction}
	preview, err := service.PreviewSync(ctx, req)
	if err != nil || preview.Workspace {
		t.Fatalf("v2 preview: %v", err)
	}
	for _, change := range preview.Changes {
		if change.Group == "prices" || change.Group == "plugins" || change.Group == "skill" {
			t.Fatalf("misleading diff %v", change)
		}
	}
	syncRequest(t, service, req)
	after, err := p.ExportSync()
	if err != nil || string(before) != string(after) || len(repo.prices) != 1 || repo.prices[0].Model != "today" {
		t.Fatal("legacy restore changed workspace")
	}
}

func TestLegacyRollbackAndDamagedFiles(t *testing.T) {
	ctx := t.Context()
	remote := newFakeRemote()
	s, _ := newSyncTestService(t, remote)
	remote.files[configsyncdomain.LegacyRemoteSnapshotFileV2] = []byte("damaged")
	if _, err := s.PreviewSync(ctx, configsyncdomain.SyncRequest{Action: uploadAction}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid cloud treated as empty: %v", err)
	}
	remote.files[configsyncdomain.LegacyRemoteSnapshotFileV1] = loadV1Fixture(t)
	versions, err := s.ListSnapshots(ctx, false)
	if err != nil || len(versions) != 1 || versions[0].SchemaVersion != 1 {
		t.Fatalf("usable version hidden: %v %v", versions, err)
	}
	name := "rollback-20261021-121314.enc.json"
	if err = os.WriteFile(filepath.Join(s.rollbackDir, name), loadV1Fixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(name, filepath.Join(s.rollbackDir, "rollback-20261021-121315.enc.json")); err != nil {
		t.Fatal(err)
	}
	backups, err := s.ListSnapshots(ctx, true)
	if err != nil || len(backups) != 1 || !strings.HasPrefix(backups[0].ID, name) {
		t.Fatalf("rollback listing: %v %v", backups, err)
	}
	result := syncRequest(t, s, configsyncdomain.SyncRequest{Action: rollbackAction, Version: backups[0].ID, Passphrase: "fixture-pass"})
	if result.Version.SchemaVersion != 1 || result.UI.Theme != "dark" {
		t.Fatal(result)
	}
}

func TestRestoreCannotProceedWithoutBackup(t *testing.T) {
	remote := newFakeRemote()
	source, _ := newSyncTestService(t, remote)
	uploadTest(t, source)
	dst, repo := newSyncTestService(t, remote)
	file := filepath.Join(dst.rollbackDir, "not-a-directory")
	if err := os.WriteFile(file, []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	dst.rollbackDir = file
	req := configsyncdomain.SyncRequest{Action: restoreAction}
	plan, err := dst.PreviewSync(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dst.ConfirmSync(t.Context(), configsyncdomain.SyncConfirmation{Token: plan.Token, Request: req, AcceptConflict: true}); err == nil || repo.replaceAllCalls != 0 {
		t.Fatalf("restore with no backup %v", err)
	}
}
