package domain

import "time"

// SessionBinding stores the active provider selected for a platform session.
type SessionBinding struct {
	Platform      string    `json:"platform"`
	SessionID     string    `json:"session_id"`
	ProviderName  string    `json:"provider_name"`
	LastSuccessAt time.Time `json:"last_success_at"`
	CreatedAt     time.Time `json:"created_at"`
}

// SessionMetadata 是只用于展示的本地 CLI 会话信息，不参与绑定和路由。
type SessionMetadata struct {
	Title       string `json:"title"`
	ProjectName string `json:"project_name"`
	GitBranch   string `json:"git_branch"`
}
