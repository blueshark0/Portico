package wails

import (
	"context"
	"portico/internal/shared/kernel"

	routingapp "portico/internal/routing/application"
	routingdomain "portico/internal/routing/domain"
)

type RoutingFacade struct {
	service                  *routingapp.Service
	resetUpstreamConnections func()
}

func NewRoutingFacade(service *routingapp.Service, resetUpstreamConnections func()) *RoutingFacade {
	return &RoutingFacade{service: service, resetUpstreamConnections: resetUpstreamConnections}
}

func (f *RoutingFacade) GetProfile(platform string) (routingdomain.RouteProfile, error) {
	return f.service.GetProfile(context.Background(), platform)
}

func (f *RoutingFacade) SaveProfile(profile routingdomain.RouteProfile) (routingdomain.RouteProfile, error) {
	return f.service.SaveProfile(context.Background(), profile)
}

func (f *RoutingFacade) SaveModelMappingScheme(
	platform string,
	providerID kernel.ProviderID,
	originalName string,
	scheme routingdomain.ModelMappingScheme,
	activate bool,
) (routingdomain.RouteProfile, error) {
	return f.service.SaveModelMappingScheme(context.Background(), platform, providerID, originalName, scheme, activate)
}

func (f *RoutingFacade) CopyModelMappingScheme(
	platform string,
	sourceProviderID kernel.ProviderID,
	sourceSchemeName string,
	targetProviderID kernel.ProviderID,
	targetSchemeName string,
) (routingdomain.RouteProfile, error) {
	return f.service.CopyModelMappingScheme(
		context.Background(), platform, sourceProviderID, sourceSchemeName, targetProviderID, targetSchemeName,
	)
}

func (f *RoutingFacade) DeleteModelMappingScheme(platform string, providerID kernel.ProviderID, name string) (routingdomain.RouteProfile, error) {
	return f.service.DeleteModelMappingScheme(context.Background(), platform, providerID, name)
}

func (f *RoutingFacade) SetActiveModelMappingScheme(platform string, providerID kernel.ProviderID, name string) (routingdomain.RouteProfile, error) {
	return f.service.SetActiveModelMappingScheme(context.Background(), platform, providerID, name)
}

func (f *RoutingFacade) GetAppPreferences() (routingdomain.AppPreferences, error) {
	return f.service.GetAppPreferences(context.Background())
}

func (f *RoutingFacade) SaveAppPreferences(preferences routingdomain.AppPreferences) (routingdomain.AppPreferences, error) {
	return f.service.SaveAppPreferences(context.Background(), preferences)
}

func (f *RoutingFacade) ResetUpstreamConnections() {
	f.resetUpstreamConnections()
}
