package domain

import (
	"time"

	"portico/internal/shared/kernel"
)

// SessionBinding 只按稳定标识关联供应商，改名后绑定仍有效，同名重建也不会继承旧会话。
type SessionBinding struct {
	Platform      string            `json:"platform"`
	SessionID     string            `json:"session_id"`
	ProviderID    kernel.ProviderID `json:"provider_id"`
	LastSuccessAt time.Time         `json:"last_success_at"`
	CreatedAt     time.Time         `json:"created_at"`
}

// SessionMetadata 是只用于展示的本地 CLI 会话信息，不参与绑定和路由。
type SessionMetadata struct {
	Title       string `json:"title"`
	ProjectName string `json:"project_name"`
	GitBranch   string `json:"git_branch"`
}
