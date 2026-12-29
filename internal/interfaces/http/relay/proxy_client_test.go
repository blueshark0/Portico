package relay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUpstreamClientKeepsTLSVerificationByDefault(t *testing.T) {
	server := &Server{}
	client, err := server.upstreamClientFor(upstreamClientOptions{proxyURL: "http://127.0.0.1:7890"})
	if err != nil {
		t.Fatalf("upstream client: %v", err)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.Transport)
	}
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected TLS verification to stay enabled unless provider explicitly opts out")
	}
}

func TestUpstreamClientHonorsExplicitInsecureSkipVerify(t *testing.T) {
	server := &Server{}
	client, err := server.upstreamClientFor(upstreamClientOptions{
		proxyURL:           "http://127.0.0.1:7890",
		insecureSkipVerify: true,
	})
	if err != nil {
		t.Fatalf("upstream client: %v", err)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.Transport)
	}
	if transport.TLSClientConfig == nil || !transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected TLS verification to be disabled when provider explicitly opts in")
	}
}

func TestUpstreamClientIsReusedForSameOptions(t *testing.T) {
	server := &Server{}
	first, err := server.upstreamClientFor(upstreamClientOptions{proxyURL: ""})
	if err != nil {
		t.Fatalf("first upstream client: %v", err)
	}
	second, err := server.upstreamClientFor(upstreamClientOptions{proxyURL: ""})
	if err != nil {
		t.Fatalf("second upstream client: %v", err)
	}
	if first != second {
		t.Fatal("expected the same client instance to be reused for identical options")
	}
	other, err := server.upstreamClientFor(upstreamClientOptions{proxyURL: "http://127.0.0.1:7890"})
	if err != nil {
		t.Fatalf("proxied upstream client: %v", err)
	}
	if other == first {
		t.Fatal("expected a distinct client for different proxy options")
	}
}

func TestResetUpstreamConnectionsReplacesAllPools(t *testing.T) {
	server := &Server{}
	clientFor := func(opts upstreamClientOptions) *http.Client {
		t.Helper()
		client, err := server.upstreamClientFor(opts)
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	direct := upstreamClientOptions{}
	proxied := upstreamClientOptions{proxyURL: "socks5://127.0.0.1:7890"}
	before := map[upstreamClientOptions]*http.Client{
		direct:  clientFor(direct),
		proxied: clientFor(proxied),
	}

	server.ResetUpstreamConnections()

	for opts, old := range before {
		fresh := clientFor(opts)
		if fresh.Transport == old.Transport {
			t.Fatalf("still using the old connection pool for %+v", opts)
		}
		if clientFor(opts) != fresh {
			t.Fatalf("replacement client not reused for %+v", opts)
		}
	}
}

func TestResetUpstreamConnectionsPreservesActiveHTTP2Stream(t *testing.T) {
	resume := make(chan struct{})
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Client-Addr", r.RemoteAddr)
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			select {
			case <-resume:
				_, _ = io.WriteString(w, "data: done\n\n")
			case <-r.Context().Done():
			}
		}
	}))
	upstream.EnableHTTP2 = true
	upstream.StartTLS()
	defer upstream.Close()

	server := &Server{}
	defer server.ResetUpstreamConnections()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	get := func(path string) *http.Response {
		t.Helper()
		client, err := server.upstreamClientFor(upstreamClientOptions{insecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	stream := get("/stream")
	defer stream.Body.Close()
	server.ResetUpstreamConnections()
	next := get("/next")
	defer next.Body.Close()
	if stream.ProtoMajor != 2 || next.ProtoMajor != 2 {
		t.Fatal("expected HTTP/2 for both requests")
	}
	if stream.Header.Get("X-Client-Addr") == next.Header.Get("X-Client-Addr") {
		t.Fatal("new request multiplexed on the old connection")
	}

	close(resume)
	body, err := io.ReadAll(stream.Body)
	if err != nil || string(body) != "data: done\n\n" {
		t.Fatalf("active stream interrupted: body=%q err=%v", body, err)
	}
}

func TestUpstreamClientRejectsInvalidProxyURL(t *testing.T) {
	server := &Server{}
	if _, err := server.upstreamClientFor(upstreamClientOptions{proxyURL: "://bad-url"}); err == nil {
		t.Fatal("expected invalid proxy URL to be rejected")
	}
}

func TestRelayShouldBypassProxy(t *testing.T) {
	tests := []struct {
		name  string
		host  string
		rules []string
		want  bool
	}{
		{name: "wildcard", host: "api.example.com", rules: []string{"*"}, want: true},
		{name: "exact", host: "localhost", rules: []string{"localhost"}, want: true},
		{name: "suffix", host: "api.example.com", rules: []string{".example.com"}, want: true},
		{name: "port stripped", host: "127.0.0.1", rules: []string{"127.0.0.1:8080"}, want: true},
		{name: "miss", host: "api.example.com", rules: []string{"internal.local"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := relayShouldBypassProxy(tt.host, tt.rules); got != tt.want {
				t.Fatalf("relayShouldBypassProxy() = %v, want %v", got, tt.want)
			}
		})
	}
}
