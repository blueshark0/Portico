package plugins

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/http/httpguts"
	m "portico/internal/mcpgateway/domain"
)

type SettingEntry struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Remove bool   `json:"remove"`
	Keep   bool   `json:"keep"`
}

type ServerOverride struct {
	Target   string         `json:"target"`
	Auth     string         `json:"auth"`
	ArgsMode string         `json:"argsMode"`
	Args     []string       `json:"args"`
	Entries  []SettingEntry `json:"entries"`
	Timeout  int            `json:"timeout"`
}

type ServerSettings struct {
	Revision      string         `json:"revision"`
	HTTP          bool           `json:"http"`
	Target        string         `json:"target"`
	Args          []string       `json:"args"`
	Auth          string         `json:"auth"`
	Keys          []string       `json:"keys"`
	Timeout       int            `json:"timeout"`
	Local         ServerOverride `json:"local"`
	HasClient     bool           `json:"hasClient"`
	ConfirmTarget bool           `json:"confirmTarget"`
	ResetClient   bool           `json:"resetClient"`
}

func targetOf(s *m.McpServer) string {
	if s.Type == m.ServerTypeHTTP {
		return s.URL
	}
	return s.Command
}

func settingsMap(s *m.McpServer) map[string]string {
	if s.Type == m.ServerTypeHTTP {
		return s.Headers
	}
	return s.Env
}

func settingKey(k string, http bool) string {
	if http {
		return strings.ToLower(k)
	}
	return k
}

func (o ServerOverride) empty() bool {
	return o.Target == "" && o.Auth == "" && o.ArgsMode == "" && len(o.Args) == 0 && len(o.Entries) == 0 && o.Timeout == 0
}

func (o ServerOverride) apply(s *m.McpServer) {
	if o.Timeout != 0 {
		s.TimeoutSec = o.Timeout
	}
	http := s.Type == m.ServerTypeHTTP
	fields := maps.Clone(settingsMap(s))
	if fields == nil && len(o.Entries) > 0 {
		fields = map[string]string{}
	}
	for _, e := range o.Entries {
		if http {
			for key := range fields {
				if strings.EqualFold(e.Key, key) {
					delete(fields, key)
				}
			}
		} else {
			delete(fields, e.Key)
		}
		if !e.Remove {
			fields[e.Key] = e.Value
		}
	}
	if http {
		s.Headers = fields
		if o.Target != "" && o.Target != s.URL {
			s.URL = o.Target
			s.OAuthClientName, s.OAuthClientID, s.OAuthClientSecret = "", "", ""
		}
		if o.Auth == "none" {
			s.AuthType = m.AuthTypeNone
		} else if o.Auth != "" {
			s.AuthType = m.AuthType(o.Auth)
		}
	} else {
		s.Env = fields
		if o.Target != "" {
			s.Command = o.Target
		}
		switch o.ArgsMode {
		case "append":
			s.Args = append(slices.Clone(s.Args), o.Args...)
		case "replace":
			s.Args = slices.Clone(o.Args)
		}
	}
	s.Normalize()
}

func (v payload) effectiveServer() *m.McpServer {
	if v.Server == nil || v.OAuthOverride == nil && v.Override == nil {
		return v.Server
	}
	srv := *v.Server
	if v.Override != nil {
		v.Override.apply(&srv)
	}
	if v.OAuthOverride == nil {
		return &srv
	}
	cfg := v.OAuthOverride
	srv.OAuthClientName, srv.OAuthClientID, srv.OAuthClientSecret = cfg.Name, cfg.ClientID, cfg.Secret
	return &srv
}

func (v *payload) inheritSettings(old payload) {
	v.Override = old.Override
	base := old
	base.OAuthOverride = nil
	if old.Server != nil && base.effectiveServer().OAuthIdentityEquals(*v.effectiveServer()) {
		v.OAuthOverride = old.OAuthOverride
	}
}

func (v payload) reviewOverride(old payload, r *Resource) {
	before, after := old.effectiveServer(), v.effectiveServer()
	if before.Type != after.Type || !v.validOverride() {
		r.Change = "skip"
		r.OverrideNotice = "overrideBlocked"
		return
	}
	r.OverrideNotice = "overrideKept"
	argsChanged := !slices.Equal(before.Args, after.Args)
	sensitiveArgs := !slices.Equal(after.Args, displayArgs(after.Args))
	if targetOf(before) != targetOf(after) || argsChanged && (len(after.Env) > 0 || sensitiveArgs) {
		r.OverrideNotice = "overrideConfirm"
		if after.Type == m.ServerTypeHTTP {
			r.Endpoint = displayTarget(after.URL)
		} else {
			r.Endpoint = strings.Join(append([]string{after.Command}, displayArgs(after.Args)...), " ")
		}
		return
	}
	o := v.Override
	if o.Target != "" && targetOf(old.Server) != targetOf(v.Server) ||
		o.ArgsMode == "replace" && !slices.Equal(old.Server.Args, v.Server.Args) ||
		o.Auth != "" && old.Server.AuthType != v.Server.AuthType ||
		o.Timeout != 0 && old.Server.TimeoutSec != v.Server.TimeoutSec {
		r.OverrideNotice = "overrideConflict"
		return
	}
	for _, entry := range o.Entries {
		get := func(s *m.McpServer) (string, bool) {
			for k, value := range settingsMap(s) {
				if k == entry.Key || s.Type == m.ServerTypeHTTP && strings.EqualFold(k, entry.Key) {
					return value, true
				}
			}
			return "", false
		}
		a, had := get(old.Server)
		b, has := get(v.Server)
		if had != has || a != b {
			r.OverrideNotice = "overrideConflict"
			return
		}
	}
}

func (v payload) validOverride() bool {
	o := v.Override
	if o == nil {
		return true
	}
	http := v.Server.Type == m.ServerTypeHTTP
	if o.Timeout < 0 || o.Timeout > m.MaxTimeoutSec || strings.ContainsRune(o.Target, 0) || strings.TrimSpace(o.Target) != o.Target {
		return false
	}
	if http {
		if o.ArgsMode != "" || len(o.Args) != 0 || !slices.Contains([]string{"", "auto", "none", "oauth"}, o.Auth) {
			return false
		}
	} else if o.Auth != "" || !slices.Contains([]string{"", "append", "replace"}, o.ArgsMode) || o.ArgsMode == "" && len(o.Args) > 0 {
		return false
	}
	for _, a := range o.Args {
		if strings.ContainsRune(a, 0) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, e := range o.Entries {
		key := settingKey(e.Key, http)
		if e.Keep || seen[key] || key == "" || strings.TrimSpace(key) != key || strings.ContainsAny(key, "=\x00\r\n") || strings.ContainsRune(e.Value, 0) {
			return false
		}
		if http && (!httpguts.ValidHeaderFieldName(e.Key) || !httpguts.ValidHeaderFieldValue(e.Value)) {
			return false
		}
		seen[key] = true
	}
	srv := v.effectiveServer()
	if srv.AuthType != m.AuthTypeNone {
		for k := range srv.Headers {
			if strings.EqualFold(k, "Authorization") {
				return false
			}
		}
	}
	return srv.Validate() == nil
}

const maskedValue = "••••••"

var sensitiveFlag = regexp.MustCompile(`(?i)(token|secret|pass(word|wd)?|api[-_]?key|authorization|credential|cookie|bearer|private[-_]?key|headers?)`)

func displayTarget(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" && (u.User != nil || u.RawQuery != "" || u.Fragment != "") {
		return u.Scheme + "://" + u.Host + "/" + maskedValue
	}
	return raw
}

func displayArgs(args []string) []string {
	out := slices.Clone(args)
	hide := false
	for i, arg := range args {
		key, value, inline := strings.Cut(arg, "=")
		if hide {
			out[i] = maskedValue
			hide = false
			continue
		}
		if masked := displayTarget(arg); masked != arg {
			out[i] = masked
		} else if sensitiveFlag.MatchString(key) && (strings.HasPrefix(key, "-") || inline) {
			if inline {
				out[i] = key + "=" + maskedValue
			} else {
				hide = true
			}
		} else if inline {
			out[i] = key + "=" + displayTarget(value)
		}
	}
	return out
}

func (st *library) sourceServer(id, rid string) (payload, error) {
	p := st.find(id)
	r := p.item(rid)
	v := st.Data[rid]
	if r == nil || r.Kind != "mcp" || r.Origin != "source" || r.LegacyID != 0 || v.Server == nil || p.Removing != nil || p.Pending != nil || r.Pending != nil {
		return payload{}, errors.New("protected")
	}
	return v, nil
}

func (s *Service) ServerSettings(id, rid string) (ServerSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return ServerSettings{}, err
	}
	v, err := st.sourceServer(id, rid)
	if err != nil {
		return ServerSettings{}, err
	}
	a := v.Server
	out := ServerSettings{
		Revision: hash(v), HTTP: a.Type == m.ServerTypeHTTP,
		Target: displayTarget(targetOf(a)), Args: displayArgs(a.Args), Auth: string(a.AuthType),
		Keys: slices.Sorted(maps.Keys(settingsMap(a))), Timeout: a.TimeoutSec, HasClient: v.OAuthOverride != nil,
	}
	if o := v.Override; o != nil {
		out.Local = *o
		out.Local.Target = displayTarget(o.Target)
		out.Local.Args = displayArgs(o.Args)
		out.Local.Entries = slices.Clone(o.Entries)
		for i := range out.Local.Entries {
			e := &out.Local.Entries[i]
			e.Value = ""
			e.Keep = !e.Remove
		}
	}
	return out, nil
}

func (st *library) prepareSettings(id, rid string, in ServerSettings) (payload, error) {
	v, err := st.sourceServer(id, rid)
	if err != nil {
		return payload{}, err
	}
	if hash(v) != in.Revision {
		return payload{}, errors.New("stale")
	}
	old := v.effectiveServer()
	o := in.Local
	o.Args = slices.Clone(o.Args)
	o.Entries = slices.Clone(o.Entries)
	invalid := errors.New("invalid_server")
	if strings.Contains(o.Target, maskedValue) {
		if v.Override == nil || displayTarget(v.Override.Target) != o.Target {
			return payload{}, invalid
		}
		o.Target = v.Override.Target
	}
	var shown []string
	if v.Override != nil {
		shown = displayArgs(v.Override.Args)
	}
	for i, arg := range o.Args {
		if strings.Contains(arg, maskedValue) {
			if i >= len(shown) || shown[i] != arg {
				return payload{}, invalid
			}
			o.Args[i] = v.Override.Args[i]
		}
	}
	for i := range o.Entries {
		e := &o.Entries[i]
		if e.Remove {
			e.Value = ""
			e.Keep = false
			continue
		}
		if e.Keep {
			if v.Override == nil || e.Value != "" {
				return payload{}, invalid
			}
			for _, prev := range v.Override.Entries {
				if !prev.Remove && prev.Key == e.Key {
					e.Value = prev.Value
					e.Keep = false
					break
				}
			}
			if e.Keep {
				return payload{}, invalid
			}
		}
	}
	v.Override = nil
	if !o.empty() {
		v.Override = &o
	}
	next := v.effectiveServer()
	if in.ResetClient || old.URL != next.URL || next.AuthType == m.AuthTypeNone {
		v.OAuthOverride = nil
		next = v.effectiveServer()
	}
	if !v.validOverride() {
		return payload{}, invalid
	}
	if targetOf(old) != targetOf(next) && len(settingsMap(next)) > 0 && !in.ConfirmTarget {
		return payload{}, errors.New("confirmTarget")
	}
	if !old.OAuthIdentityEquals(*next) {
		srv := *v.Server
		srv.ID = 0
		v.Server = &srv
		v.OAuthDetected = false
	}
	return v, nil
}

func (s *Service) TestSettings(ctx context.Context, id, rid string, in ServerSettings) (m.TestResult, error) {
	s.mu.Lock()
	st, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return m.TestResult{}, err
	}
	v, err := st.prepareSettings(id, rid, in)
	if err != nil {
		return m.TestResult{}, err
	}
	if s.agg == nil {
		return m.TestResult{}, errors.New("invalid_target")
	}
	result, err := s.agg.TestConnection(ctx, *v.effectiveServer())
	result.Error = ""
	return result, err
}

func (s *Service) SaveSettings(id, rid string, in ServerSettings) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	v, err := st.prepareSettings(id, rid, in)
	if err != nil {
		return Catalog{}, err
	}
	var retired int64
	if v.Server.ID == 0 {
		retired = st.Data[rid].Server.ID
	}
	return s.storeSettings(st, id, rid, v, retired)
}

func (s *Service) storeSettings(st *library, id, rid string, v payload, retired int64) (Catalog, error) {
	if retired != 0 {
		st.Next--
		v.Server.ID = st.Next
	}
	st.Data[rid] = v
	if err := s.persist(st); err != nil {
		return Catalog{}, err
	}
	s.bind(st)
	var notes []string
	if retired != 0 && s.OAuth != nil && s.OAuth.Clear(context.Background(), retired) != nil {
		notes = append(notes, "OAuth · failed")
	}
	return s.view(st, id, notes), nil
}
