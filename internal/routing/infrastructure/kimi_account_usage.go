package infrastructure

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"portico/internal/routing/domain"
)

const (
	kimiAccountUsageEndpoint = "https://api.kimi.com/coding/v1/usages"
	kimiAccountUsageTimeout  = 15 * time.Second
	kimiAccountUsageMaxBody  = 1 << 20
)

// KimiAccountUsageAdapter 只允许访问官方固定 endpoint。
// client/endpoint 的非 nil 覆盖仅供同包测试，生产装配不会暴露这些参数。
type KimiAccountUsageAdapter struct {
	client   *http.Client
	endpoint string
}

func NewKimiAccountUsageAdapter() *KimiAccountUsageAdapter {
	return &KimiAccountUsageAdapter{endpoint: kimiAccountUsageEndpoint}
}

func (a *KimiAccountUsageAdapter) Supports(baseURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return false
	}
	if !strings.EqualFold(parsed.Hostname(), "api.kimi.com") {
		return false
	}
	port := parsed.Port()
	return port == "" || port == "443"
}

func (a *KimiAccountUsageAdapter) Query(
	ctx context.Context,
	request domain.AccountUsageRequest,
) (domain.AccountUsageSnapshot, error) {
	client := a.client
	if client == nil {
		var err error
		client, err = newKimiAccountUsageHTTPClient(request)
		if err != nil {
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorNetwork)
		}
	}
	endpoint := a.endpoint
	if endpoint == "" {
		endpoint = kimiAccountUsageEndpoint
	}

	requestCtx, cancel := context.WithTimeout(ctx, kimiAccountUsageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorQueryFailed)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+request.APIKey)

	response, err := client.Do(req)
	if err != nil {
		var networkErr net.Error
		switch {
		case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkErr) && networkErr.Timeout():
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorTimeout)
		case errors.Is(err, context.Canceled):
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorQueryFailed)
		default:
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorNetwork)
		}
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		switch {
		case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorSubscriptionUnavailable)
		case response.StatusCode == http.StatusTooManyRequests:
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorRateLimited)
		case response.StatusCode >= http.StatusInternalServerError:
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorUpstream)
		default:
			return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorInvalidResponse)
		}
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, kimiAccountUsageMaxBody+1))
	if err != nil {
		return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorNetwork)
	}
	if len(body) == 0 || len(body) > kimiAccountUsageMaxBody {
		return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorInvalidResponse)
	}
	return parseKimiAccountUsage(body)
}

func newKimiAccountUsageHTTPClient(request domain.AccountUsageRequest) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = kimiAccountUsageTimeout
	if request.ProxyURL != "" {
		if err := domain.ValidateProxyURL(request.ProxyURL); err != nil {
			return nil, err
		}
		proxyURL, err := url.Parse(request.ProxyURL)
		if err != nil {
			return nil, err
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	if request.InsecureSkipVerify {
		// 仅继承 Provider 上用户显式配置的调试行为，默认始终校验证书。
		// #nosec G402 -- provider 级显式开关，与 relay 行为一致。
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Client{
		Transport: transport,
		Timeout:   kimiAccountUsageTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}
