package domain

import (
	"time"

	"portico/internal/shared/kernel"
)

// SessionBinding stores the active provider selected for a platform session.
// 只记供应商的稳定标识：名称可以修改，同名供应商也可能被删除后重建，
// 拿名称做关联会让改名后的会话失去绑定、让旧会话走到新上游。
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
