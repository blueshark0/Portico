package plugins

// 仅用于按旧回执撤回分端连接。
func (r Resource) target(c string) string {
	if r.Kind == "mcp" && r.Aliases[c] != "" {
		return r.Aliases[c]
	}
	return r.Name
}
