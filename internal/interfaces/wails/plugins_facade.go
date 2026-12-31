package wails

import (
	"context"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	p "portico/internal/plugins"
	d "portico/internal/skills/domain"
)

type PluginsFacade struct{ service *p.Service }

func NewPluginsFacade(service *p.Service) *PluginsFacade { return &PluginsFacade{service} }
func (f *PluginsFacade) List() (p.Catalog, error)        { return f.service.List() }
func (f *PluginsFacade) Save(id, name string, v p.Draft) (p.Catalog, error) {
	return f.service.Save(id, name, v)
}
func (f *PluginsFacade) Draft(id, rid string) (p.Draft, error) { return f.service.Draft(id, rid) }
func (f *PluginsFacade) Convert(v p.Document, fromRaw bool) (p.Document, error) {
	return p.Convert(v, fromRaw)
}
func (f *PluginsFacade) Rename(id, name string) (p.Catalog, error) { return f.service.Rename(id, name) }
func (f *PluginsFacade) SetArchived(id string, archived bool) (p.Catalog, error) {
	return f.service.SetArchived(id, archived)
}
func (f *PluginsFacade) Switch(id, rid string, on bool) (p.Catalog, error) {
	return f.service.Switch(id, rid, on)
}
func (f *PluginsFacade) SwitchPlugins(changes map[string]bool) (p.Catalog, error) {
	return f.service.SwitchPlugins(changes)
}
func (f *PluginsFacade) Retry(id, rid, client string) (p.Catalog, error) {
	return f.service.Retry(id, rid, client)
}
func (f *PluginsFacade) ScanLocalSkills(id string) (p.LocalScan, error) {
	return f.service.ScanLocalSkills(id)
}
func (f *PluginsFacade) RegisterLocalSkills(id, token string) (p.Catalog, error) {
	return f.service.RegisterLocalSkills(id, token)
}
func (f *PluginsFacade) ReviewRemoval(id string) (p.RemovalReview, error) {
	return f.service.ReviewRemoval(id)
}
func (f *PluginsFacade) Remove(id, rid, token string) (p.Catalog, error) {
	return f.service.Remove(id, rid, token)
}
func (f *PluginsFacade) Preview(ctx context.Context, in p.Import) (p.Preview, error) {
	return f.service.Preview(ctx, in)
}
func (f *PluginsFacade) ResolveServers(token string, selected map[string]string) (p.Preview, error) {
	return f.service.ResolveServers(token, selected)
}
func (f *PluginsFacade) Apply(ctx context.Context, token, name string, choices map[string]bool) (p.Catalog, error) {
	return f.service.Apply(ctx, token, name, choices)
}
func (f *PluginsFacade) Instructions(v d.Instructions) error    { return f.service.Instructions(v) }
func (f *PluginsFacade) Inspect(id, rid string) (string, error) { return f.service.Inspect(id, rid) }
func (f *PluginsFacade) Servers() ([]m.McpServer, error)        { return f.service.Servers() }
func (f *PluginsFacade) Probe(ctx context.Context, id int64) (m.TestResult, error) {
	return f.service.Probe(ctx, id)
}
func (f *PluginsFacade) Authorize(ctx context.Context, srv m.McpServer) (gateway.Authorization, error) {
	auth, err := f.service.OAuth.BeginDraft(ctx, srv)
	return auth, gateway.OAuthErrorCode(err)
}
func (f *PluginsFacade) SetPreviewOAuthClient(token, rid string, client p.OAuthClient, secret string, clear bool) (*p.OAuthClient, error) {
	return f.service.SetPreviewOAuthClient(token, rid, client, secret, clear)
}
func (f *PluginsFacade) SaveOAuthClient(id, rid string, client p.OAuthClient, secret string, clear bool) (p.Catalog, error) {
	return f.service.SaveOAuthClient(id, rid, client, secret, clear)
}
func (f *PluginsFacade) DetectPreviewOAuth(ctx context.Context, token, rid string) (bool, error) {
	return f.service.DetectPreviewOAuth(ctx, token, rid)
}
func (f *PluginsFacade) AuthorizePreview(ctx context.Context, token, rid string) (gateway.Authorization, error) {
	return f.service.AuthorizePreview(ctx, token, rid)
}
func (f *PluginsFacade) AuthorizationState(ref string) string { return f.service.OAuth.DraftState(ref) }
func (f *PluginsFacade) CancelAuthorization(ref string)       { f.service.CancelAuthorization(ref) }
func (f *PluginsFacade) CheckDraft(id string, v p.Draft) (map[string]string, error) {
	return f.service.CheckDraft(id, v)
}
func (f *PluginsFacade) ConfirmScope(id, rid string, on bool) (p.Catalog, error) {
	return f.service.ConfirmScope(id, rid, on)
}
func (f *PluginsFacade) AuthorizeSaved(ctx context.Context, id, rid string) (string, error) {
	return f.service.AuthorizeSaved(ctx, id, rid)
}

func (f *PluginsFacade) ServerSettings(id, rid string) (p.ServerSettings, error) {
	return f.service.ServerSettings(id, rid)
}
func (f *PluginsFacade) TestSettings(ctx context.Context, id, rid string, in p.ServerSettings) (m.TestResult, error) {
	return f.service.TestSettings(ctx, id, rid, in)
}
func (f *PluginsFacade) SaveSettings(id, rid string, in p.ServerSettings) (p.Catalog, error) {
	return f.service.SaveSettings(id, rid, in)
}
