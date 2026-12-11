package wails

import (
	"log"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	sessionapp "portico/internal/sessions/application"
	sessiondomain "portico/internal/sessions/domain"
	"portico/internal/shared/kernel"
)

// SessionUsageQuerier 返回指定平台有效会话的 request_log 聚合，见
// observability/infrastructure.SessionUsageForSessions。
type SessionUsageQuerier interface {
	SessionUsageForSessions(platform string, sessionIDs []string) (map[string]observabilitydomain.SessionUsage, error)
}

// SessionMetadataReader 读取本地 CLI 的展示信息；失败时列表仍返回绑定与用量。
type SessionMetadataReader interface {
	ReadClaudeSessionMetadataBatch(sessionIDs []string) (map[string]sessiondomain.SessionMetadata, error)
}

// sessionProvider 是会话绑定供应商的展示字段。removed 只在确认当前配置里
// 没有这个标识时为 true；读取配置失败时名称为空、removed 为 false。
type sessionProvider struct {
	id      kernel.ProviderID
	name    string
	removed bool
}

// SessionSummary 是会话绑定 + 用量聚合的视图模型：前端用它把不可读的
// 原始 session_id 换成请求数/tokens/费用/模型等可读字段。
// ProviderName 是供应商的当前名称；ProviderRemoved 表示绑定的供应商已被删除。
type SessionSummary struct {
	Platform        string            `json:"platform"`
	SessionID       string            `json:"session_id"`
	ProviderID      kernel.ProviderID `json:"provider_id"`
	ProviderName    string            `json:"provider_name"`
	ProviderRemoved bool              `json:"provider_removed"`
	LastSuccessAt   time.Time         `json:"last_success_at"`
	CreatedAt       time.Time         `json:"created_at"`
	Requests        int               `json:"requests"`
	InputTokens     int               `json:"input_tokens"`
	OutputTokens    int               `json:"output_tokens"`
	TotalCost       float64           `json:"total_cost"`
	// PricedRequests 为 0 时会话内没有已定价请求，金额显示为「—」；
	// UnpricedRequests 是未计入 TotalCost 的未定价请求数（只计有 token 的请求）。
	PricedRequests   int      `json:"priced_requests"`
	UnpricedRequests int      `json:"unpriced_requests"`
	Models           []string `json:"models"`
	Title            string   `json:"title"`
	ProjectName      string   `json:"project_name"`
	GitBranch        string   `json:"git_branch"`
}

// RecentSession 是首页最近会话的视图模型。
type RecentSession struct {
	Platform        string            `json:"platform"`
	SessionID       string            `json:"session_id"`
	ProviderID      kernel.ProviderID `json:"provider_id"`
	ProviderName    string            `json:"provider_name"`
	ProviderRemoved bool              `json:"provider_removed"`
	LastSuccessAt   time.Time         `json:"last_success_at"`
	CreatedAt       time.Time         `json:"created_at"`
}

type SessionFacade struct {
	service   *sessionapp.Service
	usage     SessionUsageQuerier
	metadata  SessionMetadataReader
	providers ProviderDirectory
}

func NewSessionFacade(
	service *sessionapp.Service,
	usage SessionUsageQuerier,
	metadata SessionMetadataReader,
	providers ProviderDirectory,
) *SessionFacade {
	return &SessionFacade{service: service, usage: usage, metadata: metadata, providers: providers}
}

func (f *SessionFacade) ListRecent(limit int) ([]RecentSession, error) {
	bindings, err := f.service.ListRecent(limit)
	if err != nil {
		return nil, err
	}
	catalog := loadProviderCatalog(f.providers)
	items := make([]RecentSession, 0, len(bindings))
	for _, binding := range bindings {
		provider := sessionProviderFrom(catalog, binding.Platform, binding.ProviderID)
		items = append(items, RecentSession{
			Platform:        binding.Platform,
			SessionID:       binding.SessionID,
			ProviderID:      provider.id,
			ProviderName:    provider.name,
			ProviderRemoved: provider.removed,
			LastSuccessAt:   binding.LastSuccessAt,
			CreatedAt:       binding.CreatedAt,
		})
	}
	return items, nil
}

func sessionProviderFrom(catalog providerCatalog, platform string, id kernel.ProviderID) sessionProvider {
	name, _, removed := catalog.resolve(platform, id)
	return sessionProvider{id: id, name: name, removed: removed}
}

func (f *SessionFacade) ListByPlatform(platform string) ([]SessionSummary, error) {
	bindings, err := f.service.ListByPlatform(platform)
	if err != nil {
		return nil, err
	}
	readMetadata := f.metadata != nil && platform == kernel.PlatformClaude.String()
	var sessionIDs []string
	if len(bindings) > 0 && (f.usage != nil || readMetadata) {
		sessionIDs = make([]string, 0, len(bindings))
		for _, binding := range bindings {
			sessionIDs = append(sessionIDs, binding.SessionID)
		}
	}
	// 用量与展示信息读取失败时，仍返回会话绑定与已成功读取的信息。
	var usageBySession map[string]observabilitydomain.SessionUsage
	if f.usage != nil && len(sessionIDs) > 0 {
		usage, usageErr := f.usage.SessionUsageForSessions(platform, sessionIDs)
		if usageErr != nil {
			log.Printf("查询会话用量聚合失败: platform=%s err=%v", platform, usageErr)
		} else {
			usageBySession = usage
		}
	}
	var metadataBySession map[string]sessiondomain.SessionMetadata
	if readMetadata && len(sessionIDs) > 0 {
		metadata, metadataErr := f.metadata.ReadClaudeSessionMetadataBatch(sessionIDs)
		if metadataErr != nil {
			log.Printf("读取 Claude 会话展示信息失败: %v", metadataErr)
		}
		metadataBySession = metadata
	}
	catalog := loadProviderCatalog(f.providers, platform)
	summaries := make([]SessionSummary, 0, len(bindings))
	for _, binding := range bindings {
		usage := usageBySession[binding.SessionID]
		models := usage.Models
		if models == nil {
			models = []string{}
		}
		metadata := metadataBySession[binding.SessionID]
		provider := sessionProviderFrom(catalog, binding.Platform, binding.ProviderID)
		summaries = append(summaries, SessionSummary{
			Platform:         binding.Platform,
			SessionID:        binding.SessionID,
			ProviderID:       provider.id,
			ProviderName:     provider.name,
			ProviderRemoved:  provider.removed,
			LastSuccessAt:    binding.LastSuccessAt,
			CreatedAt:        binding.CreatedAt,
			Requests:         usage.Requests,
			InputTokens:      usage.InputTokens,
			OutputTokens:     usage.OutputTokens,
			TotalCost:        usage.TotalCost,
			PricedRequests:   usage.PricedRequests,
			UnpricedRequests: usage.UnpricedRequests,
			Models:           models,
			Title:            metadata.Title,
			ProjectName:      metadata.ProjectName,
			GitBranch:        metadata.GitBranch,
		})
	}
	return summaries, nil
}

func (f *SessionFacade) Unbind(platform, sessionID string) error {
	return f.service.Unbind(platform, sessionID)
}
