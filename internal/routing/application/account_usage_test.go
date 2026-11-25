package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

type accountUsageProfileSourceStub struct {
	profile     domain.RouteProfile
	preferences domain.AppPreferences
	profileErr  error
	prefsErr    error
}

func (s *accountUsageProfileSourceStub) GetProfile(context.Context, string) (domain.RouteProfile, error) {
	return s.profile, s.profileErr
}

func (s *accountUsageProfileSourceStub) GetAppPreferences(context.Context) (domain.AppPreferences, error) {
	return s.preferences, s.prefsErr
}

type accountUsageAdapterStub struct {
	supports bool
	snapshot domain.AccountUsageSnapshot
	err      error
	calls    int
	request  domain.AccountUsageRequest
}

func (a *accountUsageAdapterStub) Supports(string) bool { return a.supports }

func (a *accountUsageAdapterStub) Query(
	_ context.Context,
	request domain.AccountUsageRequest,
) (domain.AccountUsageSnapshot, error) {
	a.calls++
	a.request = request
	return a.snapshot, a.err
}

func TestAccountUsageServiceQueryUsesCurrentProviderIdentity(t *testing.T) {
	adapter := &accountUsageAdapterStub{
		supports: true,
		snapshot: domain.AccountUsageSnapshot{SummaryMetricID: "window_5h"},
	}
	source := &accountUsageProfileSourceStub{
		profile: domain.RouteProfile{
			Platform: kernel.PlatformClaude,
			Providers: []domain.Provider{{
				ID:                 "p7",
				APIURL:             "https://api.kimi.com/coding",
				APIKey:             "stale-fallback",
				APIKeys:            []domain.ProviderAPIKey{{ID: "one", Value: "first"}, {ID: "two", Value: " current-secret "}},
				ActiveAPIKeyID:     "two",
				ProxyMode:          domain.ProxyModeCustom,
				ProxyURL:           "http://127.0.0.1:7890",
				InsecureSkipVerify: true,
			}},
		},
		preferences: domain.AppPreferences{ProxyEnabled: true, ProxyURL: "http://global-proxy:8080"},
	}
	service := NewAccountUsageService(source, adapter)
	service.now = func() time.Time { return time.Date(2026, 11, 23, 14, 32, 0, 0, time.FixedZone("test", 8*3600)) }

	result, err := service.Query(context.Background(), "claude", "p7")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if result.ErrorCode != "" || result.Snapshot == nil {
		t.Fatalf("unexpected result: %+v", result)
	}
	if adapter.calls != 1 {
		t.Fatalf("adapter calls = %d, want 1", adapter.calls)
	}
	if adapter.request.APIKey != "current-secret" {
		t.Fatalf("API key = %q, want current active key", adapter.request.APIKey)
	}
	if adapter.request.ProxyURL != "http://127.0.0.1:7890" || !adapter.request.InsecureSkipVerify {
		t.Fatalf("connection options not preserved: %+v", adapter.request)
	}
	if result.Snapshot.FetchedAt != "2026-11-23T06:32:00Z" {
		t.Fatalf("fetchedAt = %q", result.Snapshot.FetchedAt)
	}
	if result.Snapshot.Ratios == nil || result.Snapshot.Counters == nil {
		t.Fatal("empty metric collections must encode as arrays")
	}
}

func TestAccountUsageServiceRejectsBeforeAdapterQuery(t *testing.T) {
	tests := []struct {
		name       string
		providerID kernel.ProviderID
		provider   domain.Provider
		supports   bool
		wantCode   string
	}{
		{name: "missing provider", providerID: "p99", provider: domain.Provider{ID: "p1"}, supports: true, wantCode: domain.AccountUsageErrorProviderNotFound},
		{name: "archived", providerID: "p1", provider: domain.Provider{ID: "p1", Archived: true}, supports: true, wantCode: domain.AccountUsageErrorUnsupportedProvider},
		{name: "unsupported host", providerID: "p1", provider: domain.Provider{ID: "p1", APIKey: "secret"}, supports: false, wantCode: domain.AccountUsageErrorUnsupportedProvider},
		{name: "empty key collection does not resurrect legacy key", providerID: "p1", provider: domain.Provider{ID: "p1", APIKey: "stale", APIKeys: []domain.ProviderAPIKey{}}, supports: true, wantCode: domain.AccountUsageErrorNoAPIKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &accountUsageAdapterStub{supports: tt.supports}
			source := &accountUsageProfileSourceStub{profile: domain.RouteProfile{
				Platform:  kernel.PlatformClaude,
				Providers: []domain.Provider{tt.provider},
			}}
			service := NewAccountUsageService(source, adapter)
			result, err := service.Query(context.Background(), "claude", tt.providerID)
			if err != nil {
				t.Fatalf("Query: %v", err)
			}
			if result.ErrorCode != tt.wantCode || result.Snapshot != nil {
				t.Fatalf("result = %+v, want code %q", result, tt.wantCode)
			}
			if adapter.calls != 0 {
				t.Fatalf("adapter called %d times", adapter.calls)
			}
		})
	}
}

func TestAccountUsageServiceMapsAdapterErrorsWithoutDetails(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
	}{
		{name: "safe adapter error", err: domain.NewAccountUsageError(domain.AccountUsageErrorTimeout), wantCode: domain.AccountUsageErrorTimeout},
		{name: "unknown error", err: errors.New("secret upstream response"), wantCode: domain.AccountUsageErrorQueryFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &accountUsageAdapterStub{supports: true, err: tt.err}
			source := &accountUsageProfileSourceStub{profile: domain.RouteProfile{
				Platform:  kernel.PlatformClaude,
				Providers: []domain.Provider{{ID: "p1", APIKey: "secret"}},
			}}
			result, err := NewAccountUsageService(source, adapter).Query(context.Background(), "claude", "p1")
			if err != nil {
				t.Fatalf("Query: %v", err)
			}
			if result.ErrorCode != tt.wantCode {
				t.Fatalf("errorCode = %q, want %q", result.ErrorCode, tt.wantCode)
			}
		})
	}
}

func TestAccountUsageServiceRejectsInvalidPlatform(t *testing.T) {
	service := NewAccountUsageService(&accountUsageProfileSourceStub{})
	if _, err := service.Query(context.Background(), "unknown", "p1"); err == nil {
		t.Fatal("expected invalid platform error")
	}
}
