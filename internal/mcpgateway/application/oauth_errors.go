package application

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type setupTransport struct {
	base http.RoundTripper
	flow *oauthFlow
}

func (tr setupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := tr.base.RoundTrip(req)
	tr.flow.setupHTTP = 0
	if resp != nil && resp.StatusCode >= 400 {
		tr.flow.setupHTTP = resp.StatusCode
	}
	return resp, err
}

type setupError struct {
	code    string
	status  int
	message string
}

func (e *setupError) Error() string {
	if e.status == 0 {
		return e.message
	}
	return fmt.Sprintf("%s (HTTP %d)", e.message, e.status)
}

func setupFailure(err error, status int) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &setupError{"oauthTimeout", 0, "OAuth 请求超时"}
	case strings.Contains(err.Error(), "failed to register client"):
		return &setupError{"oauthRegistration", status, "OAuth 客户端注册失败，请核对客户端白名单或预注册的 Client ID"}
	case strings.Contains(err.Error(), "no configured client registration methods"):
		return &setupError{"oauthPrerequisite", 0, "授权服务器不支持动态注册，请填写预注册的 Client ID"}
	default:
		return &setupError{"oauthDiscovery", status, "获取 OAuth 授权信息失败"}
	}
}

func OAuthErrorCode(err error) error {
	if err == nil {
		return nil
	}
	var e *setupError
	if errors.As(err, &e) {
		if e.status > 0 {
			return fmt.Errorf("%s · HTTP %d", e.code, e.status)
		}
		return errors.New(e.code)
	}
	if errors.Is(err, errNoChallenge) {
		return errors.New("oauthNotRequired")
	}
	return errors.New("authFailed")
}
