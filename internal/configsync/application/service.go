package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	configsyncdomain "portico/internal/configsync/domain"
	obs "portico/internal/observability/application"
	platform "portico/internal/platformproxy/application"
	routingapp "portico/internal/routing/application"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

type PluginService interface {
	ExportSync() (json.RawMessage, error)
	InspectSync(json.RawMessage, bool) (configsyncdomain.PluginDetails, error)
	RestoreSync(json.RawMessage, json.RawMessage, func() error) error
	GatewayStatus(string) (bool, error)
	IndependentGateway(string, bool) error
}

type Repository interface {
	LastVersion(context.Context) (string, error)
	RememberVersion(context.Context, string) error
	ReplaceWorkspace(context.Context, routingdomain.AppPreferences, []routingdomain.RouteProfile, *configsyncdomain.Workspace) error
	GetSettings(ctx context.Context) (configsyncdomain.SyncSettings, error)
	SaveSettings(ctx context.Context, settings configsyncdomain.SyncSettings) (configsyncdomain.SyncSettings, error)
}

type RemoteClient interface {
	List(context.Context, configsyncdomain.SyncSettings) ([]string, error)
	TestConnection(ctx context.Context, settings configsyncdomain.SyncSettings) error
	Upload(ctx context.Context, settings configsyncdomain.SyncSettings, filename string, payload []byte) error
	Download(ctx context.Context, settings configsyncdomain.SyncSettings, filename string) ([]byte, error)
}

type Service struct {
	mu          sync.Mutex
	pending     *review
	plugins     PluginService
	pricing     *obs.PricingService
	clients     *platform.Service
	repo        Repository
	remote      RemoteClient
	routing     *routingapp.Service
	rollbackDir string
	appVersion  string
	now         func() time.Time
	hostname    func() (string, error)
}

func NewService(
	repo Repository,
	remote RemoteClient,
	routing *routingapp.Service,
	appVersion string,
) *Service {
	rollbackDir, _ := storage.AppDataPath(configsyncdomain.LocalRollbackDirName)
	return &Service{
		repo:        repo,
		remote:      remote,
		routing:     routing,
		rollbackDir: rollbackDir,
		appVersion:  appVersion,
		now:         time.Now,
		hostname:    os.Hostname,
	}
}

func (s *Service) AttachWorkspace(plugins PluginService, pricing *obs.PricingService, clients *platform.Service) {
	s.plugins = plugins
	s.pricing = pricing
	s.clients = clients
}

func (s *Service) GetSyncSettings(ctx context.Context) (configsyncdomain.SyncSettings, error) {
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return configsyncdomain.SyncSettings{}, err
	}
	return normalizeSettings(settings), nil
}

func (s *Service) SaveSyncSettings(ctx context.Context, settings configsyncdomain.SyncSettings) (configsyncdomain.SyncSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = nil
	return s.repo.SaveSettings(ctx, normalizeSettings(settings))
}

func (s *Service) TestConnection(ctx context.Context) error {
	settings, err := s.GetSyncSettings(ctx)
	if err != nil {
		return err
	}
	if err := validateConnectionSettings(settings); err != nil {
		return err
	}
	return s.remote.TestConnection(ctx, settings)
}

func (s *Service) buildBackend(ctx context.Context) (configsyncdomain.BackendSnapshot, error) {
	preferences, err := s.routing.GetAppPreferences(ctx)
	if err != nil {
		return configsyncdomain.BackendSnapshot{}, err
	}
	claudeProfile, err := s.routing.GetProfile(ctx, kernel.PlatformClaude.String())
	if err != nil {
		return configsyncdomain.BackendSnapshot{}, err
	}
	codexProfile, err := s.routing.GetProfile(ctx, kernel.PlatformCodex.String())
	if err != nil {
		return configsyncdomain.BackendSnapshot{}, err
	}
	geminiProfile, err := s.routing.GetProfile(ctx, kernel.PlatformGemini.String())
	if err != nil {
		return configsyncdomain.BackendSnapshot{}, err
	}

	return configsyncdomain.BackendSnapshot{
		AppPreferences: preferences,
		ClaudeProfile:  claudeProfile,
		CodexProfile:   codexProfile,
		GeminiProfile:  geminiProfile,
	}, nil
}

func normalizeSettings(settings configsyncdomain.SyncSettings) configsyncdomain.SyncSettings {
	defaults := configsyncdomain.DefaultSyncSettings()
	settings.Endpoint = normalizeEndpoint(settings.Endpoint)
	settings.Username = strings.TrimSpace(settings.Username)
	settings.RemotePath = normalizeRemotePath(settings.RemotePath)
	if settings.RemotePath == "" {
		settings.RemotePath = defaults.RemotePath
	}
	return settings
}

func normalizeEndpoint(endpoint string) string {
	trimmed := strings.TrimSpace(endpoint)
	if trimmed == "" {
		return ""
	}
	return strings.TrimRight(trimmed, "/")
}

func normalizeRemotePath(remotePath string) string {
	trimmed := strings.TrimSpace(remotePath)
	if trimmed == "" {
		return configsyncdomain.DefaultRemotePath
	}
	cleaned := filepath.ToSlash(trimmed)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	cleaned = filepath.ToSlash(filepath.Clean(cleaned))
	if cleaned == "." {
		return configsyncdomain.DefaultRemotePath
	}
	return cleaned
}

func normalizeUI(ui configsyncdomain.UIPreferences) configsyncdomain.UIPreferences {
	switch ui.Theme {
	case "light", "dark", "systemdefault":
	default:
		ui.Theme = "systemdefault"
	}
	switch ui.Locale {
	case "en", "zh":
	default:
		ui.Locale = "zh"
	}
	return ui
}

func normalizeBackendSnapshot(snapshot configsyncdomain.BackendSnapshot) configsyncdomain.BackendSnapshot {
	snapshot.ClaudeProfile = snapshot.ClaudeProfile.Normalize()
	snapshot.CodexProfile = snapshot.CodexProfile.Normalize()
	snapshot.GeminiProfile = snapshot.GeminiProfile.Normalize()
	return snapshot
}

func validateRunnableSettings(settings configsyncdomain.SyncSettings) error {
	if err := validateConnectionSettings(settings); err != nil {
		return err
	}
	if strings.TrimSpace(settings.SyncPassphrase) == "" {
		return fmt.Errorf("请先保存同步口令")
	}
	return nil
}

func validateConnectionSettings(settings configsyncdomain.SyncSettings) error {
	endpoint := strings.TrimSpace(settings.Endpoint)
	if endpoint == "" {
		return fmt.Errorf("请先填写 WebDAV 服务器地址")
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return fmt.Errorf("WebDAV 服务器地址必须以 http:// 或 https:// 开头")
	}
	if strings.TrimSpace(settings.Username) == "" {
		return fmt.Errorf("请先填写 WebDAV 用户名")
	}
	if strings.TrimSpace(settings.AppPassword) == "" {
		return fmt.Errorf("请先填写 WebDAV 密码")
	}
	return nil
}

func validateSnapshot(snapshot configsyncdomain.ConfigSnapshot) (configsyncdomain.ConfigSnapshot, error) {
	snapshot.UI = normalizeUI(snapshot.UI)
	snapshot.Backend = normalizeBackendSnapshot(snapshot.Backend)
	if err := validateBackendSnapshot(snapshot.Backend); err != nil {
		return configsyncdomain.ConfigSnapshot{}, err
	}
	return snapshot, nil
}

func validateBackendSnapshot(snapshot configsyncdomain.BackendSnapshot) error {
	expected := map[kernel.Platform]routingdomain.RouteProfile{
		kernel.PlatformClaude: snapshot.ClaudeProfile,
		kernel.PlatformCodex:  snapshot.CodexProfile,
		kernel.PlatformGemini: snapshot.GeminiProfile,
	}
	if err := routingdomain.ValidateProxyURL(snapshot.AppPreferences.ProxyURL); err != nil {
		return ErrInvalid
	}
	ids := map[kernel.ProviderID]bool{}
	for platform, profile := range expected {
		if profile.Platform != platform {
			return ErrInvalid
		}
		if err := profile.Validate(); err != nil {
			return ErrInvalid
		}
		for _, p := range profile.Providers {
			if ids[p.ID] {
				return ErrInvalid
			}
			ids[p.ID] = true
		}
	}
	return nil
}

func (s *Service) deviceName() string {
	name, err := s.hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return "unknown-device"
	}
	return strings.TrimSpace(name)
}
