package plugins

import (
	"maps"
	"slices"
	"strings"

	proxy "portico/internal/platformproxy/infrastructure"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

func fingerprints(b d.Bundle) map[string]string {
	if b == nil {
		return nil
	}
	result := map[string]string{}
	for path, file := range b {
		result[path] = hash(file)
	}
	return result
}

// 源端删除不代表允许清理本地。没有历史摘要的同名项也按外部文件保留。
func mergeFiles(local, incoming d.Bundle, base map[string]string) (d.Bundle, []string) {
	out := maps.Clone(local)
	var skipped []string
	for _, path := range slices.Sorted(maps.Keys(incoming)) {
		file := incoming[path]
		prev, exists := local[path]
		if exists && hash(prev) == hash(file) {
			continue
		}
		if exists && hash(prev) != base[path] || !exists && base[path] != "" {
			skipped = append(skipped, path)
			continue
		}
		out[path] = file
	}
	return out, skipped
}

func (s *Service) snapshot(p Plugin) string {
	states := map[string]string{}
	for _, r := range p.Resources {
		for _, c := range clients {
			digest, e := s.inspect(r, c)
			if e != nil {
				digest = "unreadable"
			}
			states[key(r.ID, c)] = digest
		}
	}
	return hash(states)
}

// 预览和确认共用比较规则。只带回路径，不向 UI 返回源文件或凭据。
func (s *Service) compareSkill(st *library, p *Plugin, r *Resource, in payload) payload {
	old := st.Data[r.ID]
	base := old.Files
	if base == nil {
		if old.digest() != old.Baseline {
			r.Change = "skip"
			return old
		}
		base = fingerprints(old.Bundle)
	}
	merged, skip := mergeFiles(old.Bundle, in.Bundle, base)
	r.Diff = fileDiff(old.Bundle, merged)
	for _, path := range skip {
		r.Diff = append(r.Diff, "! "+path)
	}
	for _, path := range slices.Sorted(maps.Keys(old.Bundle)) {
		if _, ok := in.Bundle[path]; !ok {
			r.Diff = append(r.Diff, "= "+path)
		}
	}
	if merged.Digest() != old.digest() {
		r.Change = "update"
	} else if len(skip) > 0 {
		r.Change = "skip"
	} else {
		r.Change = "same"
	}
	in.Files = maps.Clone(base)
	for path, f := range merged {
		if !slices.Contains(skip, path) && in.Bundle[path].Data != nil {
			in.Files[path] = hash(f)
		}
	}
	in.Bundle = merged
	r.Files = slices.Sorted(maps.Keys(merged))
	for _, c := range clients {
		if !p.Enabled.Has(c) || !r.Selected.Has(c) {
			continue
		}
		prev, ok := st.Written[key(r.ID, c)]
		if !ok {
			continue
		}
		current, e := (skills.Store{Home: s.home}).InstalledBundle(prev.Key)
		if e != nil || current.Digest() == prev.Digest {
			continue
		}
		marks := prev.Files
		if marks == nil && prev.Digest == old.digest() {
			marks = fingerprints(old.Bundle)
		}
		_, paths := mergeFiles(current, merged, marks)
		for _, path := range paths {
			r.Diff = append(r.Diff, "! "+c+"/"+path)
		}
	}
	return in
}

// 仅在已确认的更新中对有本地修改的副本逐文件合并。回执仍记录期望内容，
// 不能将用户修改冒认为 Portico 写入，否则卸载会误删用户文件。
func (s *Service) partial(st *library, r Resource, c string, rec receipt, expected string) error {
	store := skills.Store{Home: s.home}
	local, e := store.InstalledBundle(rec.Key)
	if e != nil || local.Digest() != expected || rec.Files == nil {
		return proxy.ErrEntryConflict
	}
	next := st.Data[r.ID].Bundle
	merged, skips := mergeFiles(local, next, rec.Files)
	if merged.Digest() == expected {
		return proxy.ErrEntryConflict
	}
	desired := map[string]string{rec.Key: merged.Digest()}
	state := d.State{Installed: map[string]string{rec.Key: expected}, Bundles: map[string]d.Bundle{merged.Digest(): merged}}
	return store.CommitFiles(&state, d.Instructions{}, desired, func() error {
		actual, e := store.SkillDigest(rec.Key)
		if e != nil || actual != merged.Digest() {
			return proxy.ErrEntryConflict
		}
		rec.Files = maps.Clone(rec.Files)
		for path, file := range next {
			if !slices.Contains(skips, path) {
				rec.Files[path] = hash(file)
			}
		}
		rec.Digest = next.Digest()
		k := key(r.ID, c)
		previous := st.Written[k]
		st.Written[k] = rec
		if e = s.persist(st); e != nil {
			st.Written[k] = previous
			return e
		}
		return nil
	})
}

func hasSkipped(diff []string) bool {
	for _, line := range diff {
		if strings.HasPrefix(line, "! ") {
			return true
		}
	}
	return false
}
