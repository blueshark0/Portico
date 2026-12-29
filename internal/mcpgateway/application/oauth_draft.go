package application

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"portico/internal/mcpgateway/domain"
)

// 临时 ID 只存在于本进程，不进入服务表和凭据库。
const draftStart int64 = -1 << 60

type draftGrant struct {
	cfg        domain.McpServer
	credential *domain.OAuthCredential
}
type Authorization struct {
	Ref string `json:"ref"`
	URL string `json:"url"`
}

func (m *OAuthManager) BeginDraft(ctx context.Context, cfg domain.McpServer) (Authorization, error) {
	cfg.Normalize()
	if cfg.Validate() != nil {
		return Authorization{}, errors.New("invalid_server")
	}
	ref := uuid.NewString()
	m.mu.Lock()
	m.draftSequence++
	cfg.ID = draftStart - m.draftSequence
	m.drafts[ref] = &draftGrant{cfg: cfg}
	m.mu.Unlock()
	url, err := m.Begin(ctx, cfg)
	if err != nil {
		m.CancelDraft(ref)
		return Authorization{}, err
	}
	time.AfterFunc(2*oauthFlowTimeout, func() { m.CancelDraft(ref) })
	return Authorization{Ref: ref, URL: url}, nil
}
func (m *OAuthManager) CancelDraft(ref string) {
	m.mu.Lock()
	g := m.drafts[ref]
	delete(m.drafts, ref)
	m.mu.Unlock()
	if g != nil {
		m.Forget(g.cfg.ID)
	}
}
func (m *OAuthManager) DraftState(ref string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g := m.drafts[ref]; g != nil {
		if m.active[g.cfg.ID] != nil {
			return "pending"
		}
		if g.credential != nil {
			return "authorized"
		}
	}
	return "failed"
}

func (m *OAuthManager) draftCredential(ref string, cfg domain.McpServer) (domain.OAuthCredential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.drafts[ref]
	if g == nil || g.credential == nil || m.active[g.cfg.ID] != nil || !cfg.OAuthIdentityEquals(g.cfg) || cfg.ID == 0 || cfg.ID <= draftStart {
		return domain.OAuthCredential{}, errors.New("needs_auth")
	}
	cred := *g.credential
	cred.ServerID = cfg.ID
	return cred, nil
}

// ValidateDraft 在修改旧服务和清除其凭证之前核对授权归属，不写入或消费草稿。
func (m *OAuthManager) ValidateDraft(ref string, cfg domain.McpServer) error {
	_, err := m.draftCredential(ref, cfg)
	return err
}

func (m *OAuthManager) CommitDraft(ref string, cfg domain.McpServer) error {
	cred, err := m.draftCredential(ref, cfg)
	if err != nil {
		return err
	}
	return m.store.SaveOAuthCredential(context.Background(), cred)
}
func (m *OAuthManager) captureDraft(cred domain.OAuthCredential) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.drafts {
		if g.cfg.ID == cred.ServerID {
			g.credential = &cred
			return nil
		}
	}
	return context.Canceled
}

func (m *OAuthManager) HasCredential(id int64) bool {
	cred, err := m.store.GetOAuthCredential(context.Background(), id)
	return err == nil && cred != nil
}
