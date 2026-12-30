package plugins

import (
	"context"
	"errors"
	"strings"

	m "portico/internal/mcpgateway/domain"
)

type OAuthClient struct {
	ServerID  int64  `json:"serverId"`
	Name      string `json:"name"`
	ClientID  string `json:"clientId"`
	HasSecret bool   `json:"hasSecret"`
}

type oauthIdentity struct {
	Name, ClientID, Secret string
}

func identity(srv *m.McpServer) oauthIdentity {
	return oauthIdentity{srv.OAuthClientName, srv.OAuthClientID, srv.OAuthClientSecret}
}

func clientInfo(srv *m.McpServer) *OAuthClient {
	if srv == nil || srv.Type != m.ServerTypeHTTP || (srv.AuthType != m.AuthTypeAuto && srv.AuthType != m.AuthTypeOAuth) {
		return nil
	}
	return &OAuthClient{srv.ID, srv.OAuthClientName, srv.OAuthClientID, srv.OAuthClientSecret != ""}
}

func (v payload) effectiveServer() *m.McpServer {
	if v.OAuthOverride == nil || v.Server == nil {
		return v.Server
	}
	srv := *v.Server
	cfg := v.OAuthOverride
	srv.OAuthClientName, srv.OAuthClientID, srv.OAuthClientSecret = cfg.Name, cfg.ClientID, cfg.Secret
	return &srv
}

func (v *payload) setClient(srv *m.McpServer) {
	v.OAuthOverride = nil
	if cfg := identity(srv); cfg != identity(v.Server) {
		v.OAuthOverride = &cfg
	}
}

func (v *payload) inheritClient(old payload) {
	if old.Server != nil && old.Server.OAuthIdentityEquals(*v.Server) {
		v.OAuthOverride = old.OAuthOverride
	}
}

func (c OAuthClient) apply(old *m.McpServer, secret string, clear bool) (*m.McpServer, error) {
	if clientInfo(old) == nil || old.ID != c.ServerID {
		return nil, errors.New("invalid_target")
	}
	next := *old
	next.OAuthClientName = strings.TrimSpace(c.Name)
	next.OAuthClientID = strings.TrimSpace(c.ClientID)
	next.OAuthClientSecret = strings.TrimSpace(secret)
	if clear {
		next.OAuthClientSecret = ""
	} else if next.OAuthClientSecret == "" && next.OAuthClientID == old.OAuthClientID {
		next.OAuthClientSecret = old.OAuthClientSecret
	}
	if next.Validate() != nil {
		return nil, errors.New("oauthInvalidClient")
	}
	return &next, nil
}

func (s *Service) SetPreviewOAuthClient(token, rid string, client OAuthClient, secret string, clear bool) (*OAuthClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if token == "" || s.pending == nil || s.pending.preview.Token != token {
		return nil, errors.New("stale")
	}
	draft := s.pending.oauth[rid]
	next, err := client.apply(draft.Server, secret, clear)
	if err != nil {
		return nil, err
	}
	if !next.OAuthIdentityEquals(*draft.Server) {
		if draft.AuthRef != "" {
			s.OAuth.CancelDraft(draft.AuthRef)
		}
		s.pending.oauth[rid] = Draft{Server: next}
	}
	return clientInfo(next), nil
}

func (s *Service) SaveOAuthClient(id, rid string, client OAuthClient, secret string, clear bool) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	p := st.find(id)
	r := p.item(rid)
	if r == nil || r.Origin != "source" || p.Removing != nil || p.Pending != nil || r.Pending != nil {
		return Catalog{}, errors.New("invalid_target")
	}
	data := st.Data[rid]
	old := data.effectiveServer()
	next, err := client.apply(old, secret, clear)
	if err != nil {
		return Catalog{}, err
	}
	if old.OAuthIdentityEquals(*next) {
		return s.view(st, id, nil), nil
	}
	retired := old.ID
	if state, _ := s.oauthState(data); state != "" && old.AuthType == m.AuthTypeAuto {
		data.OAuthDetected = true
	}
	data.setClient(next)
	st.Next--
	data.Server.ID = st.Next
	st.Data[rid] = data
	if err := s.persist(st); err != nil {
		return Catalog{}, err
	}
	s.bind(st)
	var notes []string
	if s.OAuth != nil && s.OAuth.Clear(context.Background(), retired) != nil {
		notes = append(notes, "OAuth · failed")
	}
	return s.view(st, id, notes), nil
}
