package plugins

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	proxy "portico/internal/platformproxy/infrastructure"
)

// Remove 在资源 ID 为空时卸载插件并迁出个人扩展。撤回时跳过冲突项，其他失败可重试。
func (s *Service) Remove(id, rid, localName string) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	p := st.find(id)
	if p == nil {
		return Catalog{}, errors.New("invalid_target")
	}
	if pending := p.Removing; pending != nil && pending.ResourceID != rid {
		return Catalog{}, errors.New("unfinished")
	}
	if rid != "" {
		r := p.item(rid)
		if r == nil || r.Origin == "source" {
			return Catalog{}, errors.New("protected")
		}
	}
	local := Plugin{ID: uuid.NewString(), Kind: "custom", Enabled: p.Enabled, Pending: p.Pending}
	if rid == "" {
		for _, r := range p.Resources {
			if r.Origin == "personal" || r.Kind == "skill" && r.Origin == "source" && s.modified(st, r) {
				p.item(r.ID).Origin = "personal"
				r.Origin = "custom"
				local.Resources = append(local.Resources, r)
			}
		}
		if len(local.Resources) > 0 {
			if localName == "" {
				localName = p.Name + "（本地）"
			}
			if err = st.rename(&local, localName); err != nil {
				return Catalog{}, err
			}
		}
	}
	if p.Removing == nil {
		p.Removing = &Removal{ResourceID: rid}
	}
	p.Removing.LocalName = localName
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	var failed []string
	var retired []int64
	for _, r := range p.Resources {
		if rid != "" && rid != r.ID || rid == "" && r.Origin == "personal" {
			continue
		}
		// 上次卸载已经删除或跳过的旧服务，不因其他资源失败而重复处理。
		if _, exists := st.legacy[r.LegacyID]; r.LegacyID != 0 && exists && !st.Unmanaged[r.LegacyID] {
			if _, ok := st.legacyServer(r); !ok {
				if st.Unmanaged == nil {
					st.Unmanaged = map[int64]bool{}
				}
				st.Unmanaged[r.LegacyID] = true
				p.Removing.Skipped = append(p.Removing.Skipped, r.Name+" · conflict")
			} else if err = s.Legacy.Delete(context.Background(), r.LegacyID); err != nil {
				failed = append(failed, r.Name+" · ioError")
				continue
			} else {
				delete(st.legacy, r.LegacyID)
			}
		}
		if srv := st.Data[r.ID].Server; srv != nil {
			retired = append(retired, srv.ID)
		}
		for _, c := range clients {
			k := key(r.ID, c)
			delete(st.Failures, k)
			if _, ok := st.Written[k]; !ok {
				continue
			}
			err = s.attempt(st, r, c, false)
			if err == nil {
				continue
			}
			if errors.Is(err, proxy.ErrEntryConflict) {
				p.Removing.Skipped = append(p.Removing.Skipped, c+"/"+r.target(c)+" · conflict")
				delete(st.Written, k)
				delete(st.Failures, k)
				continue
			}
			failed = append(failed, c+"/"+r.target(c)+" · "+st.Failures[k])
		}
	}
	notes := p.Removing.Skipped
	if len(failed) > 0 {
		if err = s.persist(st); err != nil {
			return Catalog{}, err
		}
		s.bind(st)
		return s.view(st, id, append(notes, failed...)), nil
	}
	p.Removing = nil
	p.Resources = slices.DeleteFunc(p.Resources, func(r Resource) bool {
		if rid != "" && r.ID != rid {
			return false
		}
		if rid != "" || r.Origin != "personal" {
			if r.Kind == "skill" {
				if !s.modified(st, r) {
					if st.removed == nil {
						st.removed = map[string]string{}
					}
					st.removed[r.ID] = st.Data[r.ID].BundleDigest
				} else {
					notes = append(notes, r.Name+" · keptModified")
				}
			}
			delete(st.Data, r.ID)
			delete(st.Failures, r.ID)
		}
		return true
	})
	focus := id
	if len(p.Resources) == 0 {
		st.Plugins = slices.DeleteFunc(st.Plugins, func(q Plugin) bool { return q.ID == id })
		focus = ""
	}
	if len(local.Resources) > 0 {
		st.Plugins = append(st.Plugins, local)
		focus = local.ID
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	if s.OAuth != nil {
		for _, sid := range retired {
			if err = s.OAuth.Clear(context.Background(), sid); err != nil {
				notes = append(notes, "OAuth · failed")
			}
		}
	}
	s.bind(st)
	return s.view(st, focus, notes), nil
}

func (s *Service) modified(st *library, r Resource) bool {
	v := st.Data[r.ID]
	b, e := s.shared().Load(r.ID)
	return e != nil || b.Digest() != v.BundleDigest || r.Origin == "source" && v.BundleDigest != v.Baseline
}
