package infrastructure

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"portico/internal/routing/domain"
)

func TestKimiAccountUsageQuerySendsBearerKeyToFixedPath(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/coding/v1/usages" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer current-secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usages":{"limit_5h":{"used_ratio":0.25}}}`))
	}))
	defer server.Close()

	adapter := &KimiAccountUsageAdapter{endpoint: server.URL + "/coding/v1/usages", client: server.Client()}
	snapshot, err := adapter.Query(context.Background(), domain.AccountUsageRequest{APIKey: "current-secret"})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if calls.Load() != 1 || len(snapshot.Ratios) != 1 || snapshot.Ratios[0].UsedRatio != 0.25 {
		t.Fatalf("calls = %d, snapshot = %+v", calls.Load(), snapshot)
	}
}

func TestKimiAccountUsageQueryMapsHTTPStatuses(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, domain.AccountUsageErrorSubscriptionUnavailable},
		{http.StatusForbidden, domain.AccountUsageErrorSubscriptionUnavailable},
		{http.StatusTooManyRequests, domain.AccountUsageErrorRateLimited},
		{http.StatusInternalServerError, domain.AccountUsageErrorUpstream},
		{http.StatusBadRequest, domain.AccountUsageErrorInvalidResponse},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"error":"sensitive upstream detail"}`))
			}))
			defer server.Close()
			adapter := &KimiAccountUsageAdapter{endpoint: server.URL, client: server.Client()}
			_, err := adapter.Query(context.Background(), domain.AccountUsageRequest{APIKey: "secret"})
			assertKimiUsageErrorCode(t, err, tt.want)
			if strings.Contains(err.Error(), "sensitive") {
				t.Fatalf("error leaked response body: %v", err)
			}
		})
	}
}

func TestKimiAccountUsageQueryRejectsRedirect(t *testing.T) {
	var redirectedCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/redirected", http.StatusFound)
			return
		}
		redirectedCalls.Add(1)
		_, _ = w.Write([]byte(`{"usages":{}}`))
	}))
	defer server.Close()

	adapter := &KimiAccountUsageAdapter{endpoint: server.URL + "/start"}
	_, err := adapter.Query(context.Background(), domain.AccountUsageRequest{APIKey: "secret"})
	assertKimiUsageErrorCode(t, err, domain.AccountUsageErrorInvalidResponse)
	if redirectedCalls.Load() != 0 {
		t.Fatal("redirect target must not be requested")
	}
}

func TestKimiAccountUsageQueryEnforcesBodyLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := make([]byte, kimiAccountUsageMaxBody+1)
		for index := range body {
			body[index] = 'a'
		}
		_, _ = w.Write(body)
	}))
	defer server.Close()
	adapter := &KimiAccountUsageAdapter{endpoint: server.URL, client: server.Client()}
	_, err := adapter.Query(context.Background(), domain.AccountUsageRequest{})
	assertKimiUsageErrorCode(t, err, domain.AccountUsageErrorInvalidResponse)
}

func TestKimiAccountUsageQueryHonorsContextTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	adapter := &KimiAccountUsageAdapter{endpoint: server.URL, client: server.Client()}
	_, err := adapter.Query(ctx, domain.AccountUsageRequest{})
	assertKimiUsageErrorCode(t, err, domain.AccountUsageErrorTimeout)
}

func TestKimiAccountUsageHTTPClientTLSDefaults(t *testing.T) {
	client, err := newKimiAccountUsageHTTPClient(domain.AccountUsageRequest{})
	if err != nil {
		t.Fatalf("default client: %v", err)
	}
	transport := client.Transport.(*http.Transport)
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLS verification must remain enabled by default")
	}
	if client.Timeout != kimiAccountUsageTimeout || client.CheckRedirect == nil {
		t.Fatal("client timeout/redirect policy not configured")
	}

	insecureClient, err := newKimiAccountUsageHTTPClient(domain.AccountUsageRequest{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("insecure client: %v", err)
	}
	insecureTransport := insecureClient.Transport.(*http.Transport)
	if insecureTransport.TLSClientConfig == nil || !insecureTransport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("explicit provider TLS option was not preserved")
	}
}

func TestKimiAccountUsageHTTPClientRejectsInvalidProxy(t *testing.T) {
	if _, err := newKimiAccountUsageHTTPClient(domain.AccountUsageRequest{ProxyURL: "file:///tmp/proxy"}); err == nil {
		t.Fatal("expected invalid proxy error")
	}
}

func assertKimiUsageErrorCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q", want)
	}
	usageErr, ok := err.(*domain.AccountUsageError)
	if !ok || usageErr.Code != want {
		t.Fatalf("error = %T %v, want code %q", err, err, want)
	}
}
