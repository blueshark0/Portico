package application

import (
	"context"
	"errors"
	"slices"

	d "portico/internal/configsync/domain"
	routing "portico/internal/routing/domain"
)

func (s *Service) capture(ctx context.Context, ui d.UIPreferences) (d.ConfigSnapshot, []string, error) {
	var snap d.ConfigSnapshot
	if s.plugins == nil || s.pricing == nil || s.clients == nil {
		return snap, nil, ErrInvalid
	}
	backend, err := s.buildBackend(ctx)
	if err != nil {
		return snap, nil, err
	}
	plugins, err := s.plugins.ExportSync()
	if err != nil {
		return snap, nil, err
	}
	prices, err := s.pricing.ListCustomPrices(ctx)
	if err != nil {
		return snap, nil, err
	}
	access, issues := s.clientAccess()
	snap = d.ConfigSnapshot{Backend: backend, UI: ui, Workspace: &d.Workspace{Plugins: plugins, Prices: prices, Overrides: s.pricing.Overrides(), Access: access}}
	snap, err = validateSnapshot(snap)
	return snap, issues, err
}

func (s *Service) clientAccess() (d.ClientAccess, []string) {
	access := d.ClientAccess{Relay: []string{}, Gateway: []string{}}
	var issues []string
	for _, client := range []string{"claude", "codex", "gemini"} {
		status, err := s.clients.GetStatus(client)
		if err != nil {
			issues = append(issues, "relay/"+client)
		} else if status.Enabled {
			access.Relay = append(access.Relay, client)
		}
		if client == "gemini" {
			continue
		}
		enabled, err := s.plugins.GatewayStatus(client)
		if err != nil {
			issues = append(issues, "gateway/"+client)
		} else if enabled {
			access.Gateway = append(access.Gateway, client)
		}
	}
	return access, issues
}

func (s *Service) ConfirmSync(ctx context.Context, confirmation d.SyncConfirmation) (d.SyncResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.pending
	s.pending = nil
	var result d.SyncResult
	if pending == nil || pending.token != confirmation.Token || !s.now().Before(pending.expires) {
		return result, ErrStale
	}
	req := confirmation.Request
	op, err := s.prepare(ctx, req)
	if err != nil {
		if errors.Is(err, ErrRemoteSnapshotNotFound) {
			return result, ErrStale
		}
		return result, err
	}
	if op.fingerprint != pending.fingerprint {
		return result, ErrStale
	}
	if op.preview.Conflict && !confirmation.AcceptConflict {
		return result, ErrConflict
	}
	if req.Action == uploadAction {
		result.Version, err = s.upload(ctx, op.settings, op.local, op.preview.Remote)
		if err != nil {
			return result, err
		}
		result.UI = op.local.UI
	} else {
		if confirmation.RestorePlugins && len(op.preview.PluginConflicts) > 0 {
			return result, ErrConflict
		}
		result.Version = op.preview.Remote
		result.UI = op.remote.UI
		result.Rollback, err = s.saveRollback(op.local, op.settings.SyncPassphrase)
		if err != nil {
			return result, err
		}
		if err = s.restore(ctx, op, confirmation.RestorePlugins); err != nil {
			return result, err
		}
		if confirmation.RestoreClients && op.remote.Workspace != nil {
			result.Warnings = s.restoreClients(op)
		}
	}
	if req.Action != rollbackAction {
		if err = s.repo.RememberVersion(ctx, result.Version.ID); err != nil {
			result.Warnings = append(result.Warnings, "checkpoint")
		}
	}
	return result, nil
}

func (s *Service) restore(ctx context.Context, op operation, plugins bool) error {
	target := op.remote.Backend
	w := op.remote.Workspace
	profiles := []routing.RouteProfile{target.ClaudeProfile, target.CodexProfile, target.GeminiProfile}
	return s.routing.ReplaceAllUsing(ctx, target.AppPreferences, profiles, func(ctx context.Context, prefs routing.AppPreferences, profiles []routing.RouteProfile) error {
		current, err := s.buildBackend(ctx)
		if err != nil {
			return err
		}
		if digest(normalizeBackendSnapshot(current)) != digest(op.local.Backend) {
			return ErrStale
		}
		write := func() error { return s.repo.ReplaceWorkspace(ctx, prefs, profiles, w) }
		if w == nil {
			return write()
		}
		return s.pricing.RestorePrices(w.Prices, w.Overrides, func() error {
			prices, err := s.pricing.ListCustomPrices(ctx)
			if err != nil {
				return err
			}
			if digest(prices) != digest(op.local.Workspace.Prices) || digest(s.pricing.Overrides()) != digest(op.local.Workspace.Overrides) {
				return ErrStale
			}
			if !plugins {
				return write()
			}
			return s.plugins.RestoreSync(w.Plugins, op.local.Workspace.Plugins, write)
		})
	})
}

func (s *Service) restoreClients(op operation) []string {
	current, want := op.local.Workspace.Access, op.remote.Workspace.Access
	var warnings []string
	for _, client := range want.Relay {
		expected, ok := op.relayRevisions[client]
		if !ok {
			continue
		}
		revision, err := s.clients.ConfigRevision(client)
		if err != nil || revision != expected || s.clients.Enable(client) != nil {
			warnings = append(warnings, "relay."+client)
		}
	}
	for _, client := range want.Gateway {
		if slices.Contains(current.Gateway, client) || slices.Contains(op.preview.ClientIssues, "gateway/"+client) {
			continue
		}
		if err := s.plugins.IndependentGateway(client, true); err != nil {
			warnings = append(warnings, "gateway."+client)
		}
	}
	return warnings
}
