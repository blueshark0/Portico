package plugins

import (
	"context"
	"errors"
	"log"

	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
)

// 诊断列表不携带实际凭据和参数。主动探测时重新从库中读取对应服务。
func (s *Service) Servers() ([]m.McpServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	var list []m.McpServer
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			v := st.Data[r.ID]
			if a := v.Server; a != nil {
				rec := m.McpServer{ID: a.ID, Name: a.Name, Type: a.Type, AuthType: a.AuthType}
				if a.Type == m.ServerTypeHTTP {
					rec.URL = endpointHint(v)
				} else {
					rec.Command = endpointHint(v)
				}
				rec.Enabled = p.Enabled && r.Selected && !st.collides(r)
				list = append(list, rec)
			}
		}
	}
	return list, nil
}
func (s *Service) Probe(ctx context.Context, id int64) (m.TestResult, error) {
	s.mu.Lock()
	st, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return m.TestResult{}, err
	}
	for _, data := range st.Data {
		if a := data.Server; a != nil && a.ID == id && s.agg != nil {
			return s.agg.TestConnection(ctx, *data.effectiveServer())
		}
	}
	return m.TestResult{}, errors.New("invalid_target")
}

// 来源连接的配置只读，授权仍由用户显式启动。
func (s *Service) AuthorizeSaved(ctx context.Context, id, rid string) (string, error) {
	s.mu.Lock()
	st, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	p := st.find(id)
	if r := p.item(rid); r != nil && r.LegacyID != 0 && p.Removing == nil && s.OAuth != nil {
		if srv, ok := st.legacyServer(*r); ok {
			link, err := s.OAuth.Begin(ctx, srv)
			return link, pluginAuthError(srv.Name, err)
		}
	}
	if p.item(rid) == nil || p.Removing != nil || st.Data[rid].Server == nil || s.OAuth == nil {
		return "", errors.New("invalid_target")
	}
	srv := st.Data[rid].effectiveServer()
	link, err := s.OAuth.Begin(ctx, *srv)
	return link, pluginAuthError(srv.Name, err)
}

func pluginAuthError(name string, err error) error {
	if err == nil {
		return nil
	}
	safe := gateway.OAuthErrorCode(err)
	log.Printf("plugins: MCP %q OAuth 授权失败: %v", name, safe)
	return safe
}
