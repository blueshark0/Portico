package wails

import (
	"log"
	platformproxyapp "portico/internal/platformproxy/application"
	platformproxydomain "portico/internal/platformproxy/domain"
)

type PlatformProxyFacade struct {
	service    *platformproxyapp.Service
	syncSkills func() error
}

func NewPlatformProxyFacade(service *platformproxyapp.Service, syncSkills func() error) *PlatformProxyFacade {
	return &PlatformProxyFacade{service: service, syncSkills: syncSkills}
}

func (f *PlatformProxyFacade) GetStatus(platform string) (platformproxydomain.Status, error) {
	return f.service.GetStatus(platform)
}

func (f *PlatformProxyFacade) Enable(platform string) error {
	return f.afterChange(f.service.Enable(platform))
}

func (f *PlatformProxyFacade) Disable(platform string) error {
	return f.afterChange(f.service.Disable(platform))
}

func (f *PlatformProxyFacade) afterChange(err error) error {
	if err == nil && f.syncSkills != nil {
		if syncErr := f.syncSkills(); syncErr != nil {
			log.Printf("Skills sync: %v", syncErr)
		}
	}
	return err
}
