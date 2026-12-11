package domain

// CustomPrice 是用户为某个模型设置的价格，单位为美元 / 百万 token。
// 缓存价为 nil 时按输入价推算（读取 × 0.1、写入 × 1.25）；显式的 0 按 0 计。
// 只影响设置之后写入的请求。
type CustomPrice struct {
	Model             string   `json:"model"`
	InputPerMTok      float64  `json:"input_per_mtok"`
	OutputPerMTok     float64  `json:"output_per_mtok"`
	CacheReadPerMTok  *float64 `json:"cache_read_per_mtok"`
	CacheWritePerMTok *float64 `json:"cache_write_per_mtok"`
	UpdatedAt         string   `json:"updated_at"`
}

// PricingAttentionModel 是近一段时间里写入时未定价或按估算计价的模型，供设置页提示补价。
type PricingAttentionModel struct {
	Model string `json:"model"`
	// Kind 是这些记录写入时的计价种类：none（未定价）或 estimated（估算）。
	Kind string `json:"kind"`
	// PricingKey 是估算所依据的价格表条目；未定价时为空。
	PricingKey string `json:"pricing_key"`
	// Requests 只计 token 数大于 0 的请求。
	Requests int64 `json:"requests"`
	// LastSeen 与 RequestLog.CreatedAt 一样是 UTC 时间字符串，由前端转成本地时间。
	LastSeen string `json:"last_seen"`
	// CurrentKind / CurrentKey 是现在的新请求会用的计价种类与条目：
	// 设过自定义价后为 custom，界面据此显示「已设价 · 对新请求生效」。
	CurrentKind string `json:"current_kind"`
	CurrentKey  string `json:"current_key"`
}

// PricingCandidate 是价格表里可供参照的条目，单位为美元 / 百万 token。
type PricingCandidate struct {
	Key               string  `json:"key"`
	Provider          string  `json:"provider"`
	InputPerMTok      float64 `json:"input_per_mtok"`
	OutputPerMTok     float64 `json:"output_per_mtok"`
	CacheReadPerMTok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMTok float64 `json:"cache_write_per_mtok"`
}

// PricingTableInfo 描述当前生效的价格来源与条目数。
// 优先级：内置表 < 下载表 < 覆盖文件 < 自定义价格。
type PricingTableInfo struct {
	BuiltinEntries  int `json:"builtin_entries"`
	OverrideEntries int `json:"override_entries"`
	CustomPrices    int `json:"custom_prices"`
	// Downloaded 为 nil 表示从未手动更新过价格表。
	Downloaded *DownloadedPricingTable `json:"downloaded"`
}

// DownloadedPricingTable 是手动更新得到的 LiteLLM 价格表。
type DownloadedPricingTable struct {
	Entries int `json:"entries"`
	// FetchedAt 与 RequestLog.CreatedAt 一样是 UTC 时间字符串。
	FetchedAt string `json:"fetched_at"`
	SourceURL string `json:"source_url"`
	// Stale 表示它是在内置表不同的旧版本应用里下载的：已停用，需要重新更新。
	Stale bool `json:"stale"`
}

// 价格表更新失败的原因，界面据此给出对应提示。
const (
	PricingRefreshInProgress  = "in_progress"
	PricingRefreshNetwork     = "network"
	PricingRefreshTimeout     = "timeout"
	PricingRefreshHTTPStatus  = "http_status"
	PricingRefreshTooLarge    = "too_large"
	PricingRefreshInvalid     = "invalid"
	PricingRefreshProxy       = "proxy"
	PricingRefreshWriteFailed = "write_failed"
)

// PricingRefreshError 带上失败原因代码，Detail 是便于排查的技术细节。
type PricingRefreshError struct {
	Code   string
	Detail string
}

func (e *PricingRefreshError) Error() string {
	if e.Detail == "" {
		return "更新价格表失败: " + e.Code
	}
	return "更新价格表失败: " + e.Code + ": " + e.Detail
}

// PricingRefreshResult 是「更新价格表」的结果。失败时保留原价格表，Info 仍是当前状态。
type PricingRefreshResult struct {
	OK      bool             `json:"ok"`
	Code    string           `json:"code"`
	Message string           `json:"message"`
	Info    PricingTableInfo `json:"info"`
}
