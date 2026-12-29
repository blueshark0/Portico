package relay

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// 仅在代理和 TLS 设置都相同时复用连接池，避免不同供应商的安全设置互相影响。
type upstreamClientOptions struct {
	proxyURL           string
	insecureSkipVerify bool
}

func (s *Server) upstreamClientFor(opts upstreamClientOptions) (*http.Client, error) {
	s.upstreamMu.Lock()
	defer s.upstreamMu.Unlock()
	if client, ok := s.upstreamClients[opts]; ok {
		return client, nil
	}
	transport := newUpstreamTransport()
	if opts.proxyURL != "" {
		proxyURL, err := url.Parse(opts.proxyURL)
		if err != nil {
			return nil, err
		}
		transport.Proxy = relayProxyWithNoProxy(proxyURL)
	}
	if opts.insecureSkipVerify {
		// 配置代理本身不能关闭证书校验。
		// #nosec G402 -- provider 级显式开关。
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	// 整体超时会中断长时间运行的 SSE 流，只限制拨号、TLS 握手和等待响应头的时间。
	client := &http.Client{Transport: transport}
	if s.upstreamClients == nil {
		s.upstreamClients = make(map[upstreamClientOptions]*http.Client)
	}
	s.upstreamClients[opts] = client
	return client, nil
}

// ResetUpstreamConnections 在切换网络或更改代理后丢弃所有上游连接池。
// 只关闭空闲连接，正在进行的请求继续使用原连接。
func (s *Server) ResetUpstreamConnections() {
	s.upstreamMu.Lock()
	clients := s.upstreamClients
	s.upstreamClients = nil
	s.upstreamMu.Unlock()
	for _, client := range clients {
		if transport, ok := client.Transport.(*http.Transport); ok {
			transport.CloseIdleConnections()
		}
	}
}

func newUpstreamTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 300 * time.Second,
	}
}

func relayProxyWithNoProxy(proxyURL *url.URL) func(*http.Request) (*url.URL, error) {
	noProxy := relayNoProxyList()
	return func(req *http.Request) (*url.URL, error) {
		if relayShouldBypassProxy(req.URL.Hostname(), noProxy) {
			return nil, nil
		}
		return proxyURL, nil
	}
}

func relayNoProxyList() []string {
	merged := os.Getenv("NO_PROXY")
	if lower := os.Getenv("no_proxy"); lower != "" {
		if merged == "" {
			merged = lower
		} else {
			merged += "," + lower
		}
	}
	if merged == "" {
		return nil
	}
	parts := strings.Split(merged, ",")
	list := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			list = append(list, part)
		}
	}
	return list
}

func relayShouldBypassProxy(host string, noProxyList []string) bool {
	if host == "" || len(noProxyList) == 0 {
		return false
	}
	for _, rule := range noProxyList {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		if rule == "*" {
			return true
		}
		if idx := strings.IndexByte(rule, ':'); idx >= 0 {
			rule = rule[:idx]
		}
		rule = strings.TrimPrefix(rule, ".")
		if strings.EqualFold(host, rule) {
			return true
		}
		if len(host) > len(rule) && strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(rule)) {
			return true
		}
	}
	return false
}
