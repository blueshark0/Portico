package wails

import (
	"context"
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
func (f *PluginsFacade) Switch(id, rid, client string, on bool) (p.Catalog, error) {
	return f.service.Switch(id, rid, client, on)
}
func (f *PluginsFacade) Retry(id, rid, client string) (p.Catalog, error) {
	return f.service.Retry(id, rid, client)
}
func (f *PluginsFacade) Remove(id, rid, localName string) (p.Catalog, error) {
	return f.service.Remove(id, rid, localName)
}
func (f *PluginsFacade) Preview(ctx context.Context, in p.Import) (p.Preview, error) {
	return f.service.Preview(ctx, in)
}
func (f *PluginsFacade) Apply(ctx context.Context, token, name string, choices map[string]d.Clients) (p.Catalog, error) {
	return f.service.Apply(ctx, token, name, choices)
}
func (f *PluginsFacade) Instructions(v d.Instructions) error { return f.service.Instructions(v) }
