package application

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	d "portico/internal/configsync/domain"
	obs "portico/internal/observability/application"
	routing "portico/internal/routing/domain"
)

const (
	uploadAction   = "upload"
	restoreAction  = "restore"
	rollbackAction = "rollback"
)

type review struct {
	token       string
	fingerprint string
	expires     time.Time
}

type operation struct {
	settings       d.SyncSettings
	local, remote  d.ConfigSnapshot
	preview        d.SyncPreview
	head           string
	fingerprint    string
	relayRevisions map[string]string
}

func digest(value any) string {
	data, _ := json.Marshal(value)
	return checksum(data)
}

func (s *Service) PreviewSync(ctx context.Context, req d.SyncRequest) (d.SyncPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = nil
	op, err := s.prepare(ctx, req)
	if err != nil {
		return d.SyncPreview{}, err
	}
	op.preview.Token = uuid.NewString()
	s.pending = &review{op.preview.Token, op.fingerprint, s.now().Add(10 * time.Minute)}
	return op.preview, nil
}

func (s *Service) prepare(ctx context.Context, req d.SyncRequest) (operation, error) {
	var op operation
	upload, rollback := req.Action == uploadAction, req.Action == rollbackAction
	if !upload && !rollback && req.Action != restoreAction {
		return op, ErrInvalid
	}
	if upload && (req.Version != "" || req.Passphrase != "") {
		return op, ErrInvalid
	}
	settings, err := s.GetSyncSettings(ctx)
	if err != nil {
		return op, err
	}
	if req.Passphrase != "" {
		settings.SyncPassphrase = req.Passphrase
	}
	if rollback {
		if strings.TrimSpace(settings.SyncPassphrase) == "" {
			return op, ErrPassphrase
		}
	} else if err = validateRunnableSettings(settings); err != nil {
		return op, err
	}
	op.settings = settings
	if err = s.loadPreviewVersion(ctx, req, &op); err != nil {
		return op, err
	}
	op.local, op.preview.ClientIssues, err = s.capture(ctx, req.UI)
	if err != nil {
		return op, err
	}
	source, destination := op.remote, op.local
	if upload {
		source, destination = op.local, op.remote
	}
	before, _, err := s.inventory(destination, false)
	if err != nil {
		return op, err
	}
	after, details, err := s.inventory(source, !upload)
	if err != nil {
		return op, err
	}
	if upload && (!hasWork(after) || hasProviders(before) && !hasProviders(after)) {
		return op, ErrEmpty
	}
	op.preview.Workspace = source.Workspace != nil
	if source.Workspace != nil {
		op.preview.Access = source.Workspace.Access
		op.preview.Commands = details.Commands
		op.preview.OAuth = details.OAuth
		op.preview.LocalSources = details.LocalSources
		op.preview.PluginConflicts = details.Conflicts
		if !upload {
			s.planWorkspaceRestore(&op, before, after)
		}
	}
	op.preview.Changes = changes(before, after, op.preview.Workspace)
	for _, change := range op.preview.Changes {
		overwritesLocalConfig := !upload && len(change.Changed) > 0 && change.Group != "preferences"
		if len(change.Removed) > 0 || overwritesLocalConfig {
			op.preview.Conflict = true
		}
	}
	if upload && op.head != "" {
		last, err := s.repo.LastVersion(ctx)
		if err != nil {
			return op, err
		}
		if last != op.head {
			op.preview.Conflict = true
		}
	}
	op.fingerprint = digest([]any{req, settings, op.head, op.preview, op.local, op.relayRevisions})
	return op, nil
}

func (s *Service) loadPreviewVersion(ctx context.Context, req d.SyncRequest, op *operation) error {
	rollback := req.Action == rollbackAction
	var versions []d.RemoteSnapshotMeta
	var err error
	if rollback {
		versions, err = s.localVersions()
	} else {
		versions, err = s.remoteVersions(ctx, op.settings)
	}
	if err != nil {
		return err
	}
	if len(versions) == 0 && req.Action == uploadAction {
		return nil
	}
	op.head = headID(versions)
	version, err := selectVersion(versions, req.Version)
	if err != nil {
		return err
	}
	data, meta, err := s.readVersion(ctx, op.settings, version, rollback)
	if err != nil {
		return err
	}
	snapshot, _, err := DecryptSnapshot(data, op.settings.SyncPassphrase)
	if err != nil {
		return err
	}
	if meta.SchemaVersion == d.SchemaVersion && snapshot.Workspace == nil {
		return ErrInvalid
	}
	op.remote, err = validateSnapshot(snapshot)
	if err != nil {
		return err
	}
	op.preview.Remote = meta
	return nil
}

func (s *Service) planWorkspaceRestore(op *operation, before, after inventory) {
	op.relayRevisions = make(map[string]string)
	for _, client := range op.preview.Access.Relay {
		key := "relay/" + client
		if _, enabled := before[key]; enabled || slices.Contains(op.preview.ClientIssues, key) {
			continue
		}
		revision, err := s.clients.ConfigRevision(client)
		if err != nil {
			op.preview.ClientIssues = append(op.preview.ClientIssues, key)
		} else {
			op.relayRevisions[client] = revision
		}
	}
	for _, key := range op.preview.ClientIssues {
		delete(after, key)
	}
	for _, item := range before {
		localOverride := item.Group == "overrides" && s.pricing.IsLocalOverride(item.ID)
		if item.Group == "relay" || item.Group == "gateway" || localOverride {
			after.keep(item)
		}
	}
}

type inventory map[string]d.InventoryItem

func (list inventory) put(item d.InventoryItem) {
	list[item.Group+"/"+item.ID] = item
}

func (list inventory) keep(item d.InventoryItem) {
	key := item.Group + "/" + item.ID
	if list[key].Digest != item.Digest {
		item.Kept = true
	}
	list[key] = item
}

func hasProviders(items inventory) bool {
	for _, item := range items {
		if item.Group == "claude" || item.Group == "gemini" || item.Group == "codex" {
			return true
		}
	}
	return false
}

func hasWork(items inventory) bool {
	for _, item := range items {
		switch item.Group {
		case "claude", "gemini", "codex", "skill", "mcp", "instructions", "prices", "overrides":
			return true
		}
	}
	return false
}

func (s *Service) inventory(snapshot d.ConfigSnapshot, restore bool) (inventory, d.PluginDetails, error) {
	items := inventory{}
	var details d.PluginDetails
	backend := snapshot.Backend
	if backend.ClaudeProfile.Platform == "" {
		return items, details, nil
	}
	add := func(group, id, label string, data any) {
		items.put(d.InventoryItem{Group: group, ID: id, Name: label, Digest: digest(data)})
	}
	for _, profile := range []routing.RouteProfile{backend.ClaudeProfile, backend.CodexProfile, backend.GeminiProfile} {
		for _, provider := range profile.Providers {
			active := profile.DefaultProviderID != nil && *profile.DefaultProviderID == provider.ID
			add(profile.Platform.String(), string(provider.ID), provider.Name, []any{provider, active})
		}
	}
	add("preferences", "theme", "theme", snapshot.UI.Theme)
	add("preferences", "locale", "locale", snapshot.UI.Locale)
	add("preferences", "heatmap", "heatmap", backend.AppPreferences.ShowHeatmap)
	add("preferences", "homeTitle", "homeTitle", backend.AppPreferences.ShowHomeTitle)
	add("preferences", "proxy", "proxy", []any{backend.AppPreferences.ProxyEnabled, backend.AppPreferences.ProxyURL})
	workspace := snapshot.Workspace
	if workspace == nil {
		return items, details, nil
	}
	if obs.ValidatePrices(workspace.Prices) != nil || workspace.Prices == nil || workspace.Overrides == nil {
		return nil, details, ErrInvalid
	}
	for _, price := range workspace.Prices {
		price.UpdatedAt = ""
		add("prices", strings.ToLower(price.Model), price.Model, price)
	}
	for key, price := range workspace.Overrides {
		if strings.TrimSpace(key) == "" {
			return nil, details, ErrInvalid
		}
		add("overrides", key, key, price)
	}
	for group, clients := range map[string][]string{"relay": workspace.Access.Relay, "gateway": workspace.Access.Gateway} {
		for _, client := range clients {
			supported := client == "claude" || client == "codex" || (group == "relay" && client == "gemini")
			if !supported || items[group+"/"+client].ID != "" {
				return nil, details, ErrInvalid
			}
			add(group, client, client, true)
		}
	}
	details, err := s.plugins.InspectSync(workspace.Plugins, restore)
	if err != nil {
		return nil, details, err
	}
	for _, item := range details.Items {
		items.put(item)
	}
	return items, details, nil
}

func changes(before, after inventory, workspace bool) []d.SyncChanges {
	order := []string{"claude", "codex", "gemini", "preferences"}
	if workspace {
		order = append(order, "prices", "overrides", "plugins", "skill", "mcp", "instructions", "relay", "gateway")
	}
	groups := map[string]*d.SyncChanges{}
	for _, name := range order {
		groups[name] = &d.SyncChanges{Group: name}
	}
	for key, item := range before {
		g := groups[item.Group]
		if g == nil {
			continue
		}
		g.Before++
		if _, ok := after[key]; !ok {
			g.Removed = append(g.Removed, item.Name)
		}
	}
	for key, item := range after {
		g := groups[item.Group]
		if g == nil {
			continue
		}
		g.After++
		prev, ok := before[key]
		switch {
		case item.Kept:
			g.Kept = append(g.Kept, item.Name)
		case !ok:
			g.Added = append(g.Added, item.Name)
		case prev.Digest != item.Digest:
			label := item.Name
			if prev.Name != label {
				label = prev.Name + " → " + label
			}
			g.Changed = append(g.Changed, label)
		}
	}
	out := []d.SyncChanges{}
	for _, key := range order {
		g := groups[key]
		if g.Before+g.After == 0 {
			continue
		}
		for _, names := range [][]string{g.Added, g.Removed, g.Changed, g.Kept} {
			slices.Sort(names)
		}
		out = append(out, *g)
	}
	return out
}
