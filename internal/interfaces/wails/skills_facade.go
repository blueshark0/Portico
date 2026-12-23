package wails

import (
	"context"
	"github.com/wailsapp/wails/v3/pkg/application"
	skills "portico/internal/skills/application"
	d "portico/internal/skills/domain"
)

type SkillsFacade struct{ service *skills.Service }

func NewSkillsFacade(service *skills.Service) *SkillsFacade { return &SkillsFacade{service} }

func (f *SkillsFacade) List() (d.Catalog, error) { return f.service.List() }

func (f *SkillsFacade) Preview(ctx context.Context, in d.Input, id string, restore bool) (d.Preview, error) {
	return f.service.Preview(ctx, in, id, restore)
}

func (f *SkillsFacade) Apply(ctx context.Context, token string, clients map[string]d.Clients) error {
	return f.service.Apply(ctx, token, clients)
}

func (f *SkillsFacade) Configure(id string, clients map[string]d.Clients, follow map[string]bool, daily bool) error {
	return f.service.Configure(id, clients, follow, daily)
}

func (f *SkillsFacade) Remove(id string) error { return f.service.Remove(id) }

func (f *SkillsFacade) SaveDraft(v d.Draft) error { return f.service.SaveDraft(v) }

func (f *SkillsFacade) SaveInstructions(v d.Instructions) error { return f.service.SetInstructions(v) }

func (f *SkillsFacade) File(id, name, path string) (string, error) {
	return f.service.File(id, name, path)
}

func (f *SkillsFacade) Sync() error { return f.service.Sync() }

func (f *SkillsFacade) ChooseDirectory() (string, error) {
	return application.Get().Dialog.OpenFile().CanChooseFiles(false).CanChooseDirectories(true).PromptForSingleSelection()
}
