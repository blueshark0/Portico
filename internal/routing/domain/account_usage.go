package domain

import "context"

const (
	AccountUsageErrorUnsupportedProvider     = "unsupported_provider"
	AccountUsageErrorProviderNotFound        = "provider_not_found"
	AccountUsageErrorNoAPIKey                = "no_api_key"
	AccountUsageErrorSubscriptionUnavailable = "subscription_unavailable"
	AccountUsageErrorRateLimited             = "rate_limited"
	AccountUsageErrorTimeout                 = "timeout"
	AccountUsageErrorNetwork                 = "network"
	AccountUsageErrorUpstream                = "upstream"
	AccountUsageErrorInvalidResponse         = "invalid_response"
	AccountUsageErrorQueryFailed             = "query_failed"
)

// AccountUsageRatioMetric 表示一个有明确已用比例的配额窗口。
// ID 是稳定的展示语义，不携带任何上游响应字段名。
type AccountUsageRatioMetric struct {
	ID        string  `json:"id"`
	UsedRatio float64 `json:"usedRatio"`
	ResetAt   string  `json:"resetAt,omitempty"`
}

// AccountUsageCounterMetric 表示绝对计数配额。指针用于区分缺失值和真实的 0。
type AccountUsageCounterMetric struct {
	ID             string   `json:"id"`
	Used           *float64 `json:"used,omitempty"`
	Remaining      *float64 `json:"remaining,omitempty"`
	Limit          *float64 `json:"limit,omitempty"`
	Unit           string   `json:"unit"`
	WindowDuration float64  `json:"windowDuration,omitempty"`
	WindowTimeUnit string   `json:"windowTimeUnit,omitempty"`
	ResetAt        string   `json:"resetAt,omitempty"`
}

// AccountUsageSnapshot 只保留当前页面需要的统一数据，不包含凭证。
type AccountUsageSnapshot struct {
	FetchedAt       string                      `json:"fetchedAt"`
	SummaryMetricID string                      `json:"summaryMetricId,omitempty"`
	Ratios          []AccountUsageRatioMetric   `json:"ratios"`
	Counters        []AccountUsageCounterMetric `json:"counters"`
}

// AccountUsageResult 将可预期的查询失败作为安全错误码返回，避免 UI 解析错误字符串。
type AccountUsageResult struct {
	Snapshot  *AccountUsageSnapshot `json:"snapshot,omitempty"`
	ErrorCode string                `json:"errorCode,omitempty"`
}

// AccountUsageRequest 只向 adapter 暴露当前凭证和连接配置，不暴露其他 Key。
type AccountUsageRequest struct {
	BaseURL            string
	APIKey             string
	ProxyURL           string
	InsecureSkipVerify bool
}

// AccountUsageError 是 adapter 可安全映射到 UI 的错误；其文本不包含上游响应。
type AccountUsageError struct {
	Code string
}

func (e *AccountUsageError) Error() string {
	return "account usage: " + e.Code
}

func NewAccountUsageError(code string) error {
	return &AccountUsageError{Code: code}
}

// AccountUsageAdapter 将某个提供商的连接与响应差异隔离在统一 UI 模型之外。
type AccountUsageAdapter interface {
	Supports(baseURL string) bool
	Query(ctx context.Context, request AccountUsageRequest) (AccountUsageSnapshot, error)
}
