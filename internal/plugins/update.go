package plugins

import (
	"bytes"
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

// 上游删除文件或同名文件缺少历史摘要时，保留本地副本。
func mergeFiles(local, incoming d.Bundle, base map[string]string) (d.Bundle, []string) {
	out := maps.Clone(local)
	if out == nil {
		out = d.Bundle{}
	}
	var skipped []string
	for _, path := range slices.Sorted(maps.Keys(incoming)) {
		file := incoming[path]
		prev, exists := local[path]
		if exists && hash(prev) != base[path] || !exists && base[path] != "" {
			skipped = append(skipped, path)
			continue
		}
		if exists && hash(prev) == hash(file) {
			continue
		}
		out[path] = file
	}
	return out, skipped
}

// 只向客户端传递本轮确实接受的变更，避免把库中标为保留或跳过的内容同步到两端。
func changedFiles(before, after d.Bundle) d.Bundle {
	files := d.Bundle{}
	for path, file := range after {
		if old, ok := before[path]; !ok || old.Executable != file.Executable || !bytes.Equal(old.Data, file.Data) {
			files[path] = file
		}
	}
	return files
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

// 预览与确认共用合并规则，差异列表只展示路径和变更标记。
func (s *Service) compareSkill(st *library, p *Plugin, r *Resource, in payload) (payload, d.Bundle) {
	old := st.Data[r.ID]
	base := old.Files
	if base == nil {
		if old.digest() != old.Baseline {
			r.Change = "skip"
			return old, nil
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
		if _, exists := in.Bundle[path]; exists && !slices.Contains(skip, path) {
			in.Files[path] = hash(f)
		}
	}
	in.Bundle = merged
	r.Files = slices.Sorted(maps.Keys(merged))
	changes := changedFiles(old.Bundle, merged)
	for _, c := range clients {
		if !p.enabledFor(*r, c) || p.Pending != nil || r.Pending != nil {
			continue
		}
		prev, ok := st.Written[key(r.ID, c)]
		if !ok || prev.ID != r.ID || prev.Key != c+"/"+r.Name {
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
		_, paths := mergeFiles(current, changes, marks)
		for _, path := range paths {
			r.Diff = append(r.Diff, "! "+c+"/"+path)
		}
	}
	return in, changes
}

func (s *Service) partial(st *library, r Resource, c string, rec receipt, expected string, changes d.Bundle) error {
	if rec.ID != r.ID || rec.Key != c+"/"+r.Name || rec.Files == nil {
		return proxy.ErrEntryConflict
	}
	store := skills.Store{Home: s.home}
	local, e := store.InstalledBundle(rec.Key)
	if e != nil || local.Digest() != expected {
		return proxy.ErrEntryConflict
	}
	merged, skips := mergeFiles(local, changes, rec.Files)
	if merged.Digest() == expected {
		return nil
	}
	desired := map[string]string{rec.Key: merged.Digest()}
	state := d.State{Installed: map[string]string{rec.Key: expected}, Bundles: map[string]d.Bundle{merged.Digest(): merged}}
	return store.CommitFiles(&state, d.Instructions{}, desired, func() error {
		actual, e := store.SkillDigest(rec.Key)
		if e != nil || actual != merged.Digest() {
			return proxy.ErrEntryConflict
		}
		rec.Files = maps.Clone(rec.Files)
		for path, file := range changes {
			if !slices.Contains(skips, path) {
				rec.Files[path] = hash(file)
			}
		}
		// 仅对原件未变的目录认领新摘要，外部修改继续按预期版本保护。
		if expected == rec.Digest {
			rec.Digest = actual
		} else if desired := st.Data[r.ID].digest(); desired != actual {
			// 外部文件即使恰好与新版相同，也不能借本次更新取得其所有权。
			rec.Digest = desired
		}
		k := key(r.ID, c)
		previous := st.Written[k]
		st.Written[k] = rec
		failure := st.Failures[k]
		delete(st.Failures, k)
		if e = s.persist(st); e != nil {
			st.Written[k] = previous
			if failure != "" {
				st.Failures[k] = failure
			}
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
