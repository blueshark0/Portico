package plugins

import (
	"os"
	"path/filepath"
	"strings"
)

// 只列出本地已有的键与目录名，不返回外部配置内容。
func (s *Service) existing(st *library) []Existing {
	owned := map[string]bool{}
	for _, rec := range st.Written {
		kind := "skill"
		if rec.Binding != "" {
			kind = "mcp"
		}
		owned[kind+"/"+rec.Key] = true
	}
	var out []Existing
	for id, srv := range st.legacy {
		if st.Unmanaged[id] || srv.Validate() != nil {
			out = append(out, Existing{srv.Name, "mcp", "unknown"})
		}
	}
	for _, c := range clients {
		names, err := s.entry(Resource{}, c, "").Names()
		if err == nil {
			for _, name := range names {
				if !owned["mcp/"+c+"/"+name] && name != "portico" {
					out = append(out, Existing{name, "mcp", c})
				}
			}
		}
		root := filepath.Join(s.home, "."+c, "skills")
		if info, e := os.Lstat(filepath.Dir(root)); e != nil || !info.IsDir() {
			continue
		}
		if info, e := os.Lstat(root); e != nil || !info.IsDir() {
			continue
		}
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || owned["skill/"+c+"/"+entry.Name()] {
				continue
			}
			if fi, e := os.Lstat(filepath.Join(root, entry.Name(), "SKILL.md")); e == nil && fi.Mode().IsRegular() {
				out = append(out, Existing{entry.Name(), "skill", c})
			}
		}
	}
	return out
}
